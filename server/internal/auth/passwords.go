// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

const resetAge = 24 * time.Hour

// ResetLink lets its holder choose a user's password, once.
type ResetLink struct {
	URL       string
	ExpiresAt time.Time
}

// IssueReset makes a reset link for a user in an org and replaces any earlier one.
func (s Store) IssueReset(ctx context.Context, by audit.Actor, orgID, userID uuid.UUID, publicURL string) (ResetLink, error) {
	if _, err := s.users().Get(ctx, orgID, userID); err != nil {
		return ResetLink{}, err
	}
	token, now := rand.Text(), s.Clock.Now()
	link := ResetLink{
		// Browsers do not send the part after #, so it stays out of logs on the way.
		URL:       publicURL + "/reset-password#token=" + token,
		ExpiresAt: now.Add(resetAge),
	}
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		saved, err := db.New(tx).SavePasswordReset(ctx, db.SavePasswordResetParams{
			OrgID: orgID, UserID: userID, TokenHash: digest(token), ExpiresAt: link.ExpiresAt,
		})
		if err != nil {
			return err
		}
		if saved == 0 {
			return ErrUserInactive
		}
		return auditPassword(ctx, tx, by, orgID, userID, "user.password_reset_issued", now)
	})
	if err != nil {
		return ResetLink{}, err
	}
	return link, nil
}

// IssueResetByEmail is IssueReset for someone who runs commands on the server itself.
func (s Store) IssueResetByEmail(ctx context.Context, email, publicURL string) (ResetLink, error) {
	row, err := db.New(s.Pool).GetSignIn(ctx, strings.ToLower(strings.TrimSpace(email)))
	if errors.Is(err, pgx.ErrNoRows) {
		return ResetLink{}, ErrUserNotFound
	}
	if err != nil {
		return ResetLink{}, err
	}
	return s.IssueReset(ctx, audit.CommandLine, row.OrgID, row.ID, publicURL)
}

// Reset sets the password of the user whom a reset link is for, and ends their sessions.
func (s Store) Reset(ctx context.Context, token, password string) error {
	if err := checkNewPassword(password); err != nil {
		return err
	}
	var email string
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q, now := db.New(tx), s.Clock.Now()
		reset, err := q.UsePasswordReset(ctx, digest(token))
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !now.Before(reset.ExpiresAt) {
			return ErrResetLink
		}
		if err != nil {
			return err
		}
		// Only now, so that nobody without a link can make the server hash passwords.
		hash, err := hashPassword(ctx, password)
		if err != nil {
			return err
		}
		email, err = q.SetPassword(ctx, db.SetPasswordParams{OrgID: reset.OrgID, ID: reset.UserID, PasswordHash: hash})
		if errors.Is(err, pgx.ErrNoRows) { // deactivated a moment ago
			return ErrResetLink
		}
		if err != nil {
			return err
		}
		if err := q.DeleteSessions(ctx, db.DeleteSessionsParams{OrgID: reset.OrgID, UserID: reset.UserID}); err != nil {
			return err
		}
		return auditPassword(ctx, tx, audit.User(reset.UserID), reset.OrgID, reset.UserID, "user.password_reset", now)
	})
	if err != nil {
		return err
	}
	s.Limits.forget(accountKey(email))
	return nil
}

// ChangePassword sets the actor's own password and ends their other sessions.
func (s Store) ChangePassword(ctx context.Context, actor access.Actor, current, next string) error {
	if err := checkNewPassword(next); err != nil {
		return err
	}
	row, account, err := s.checkOwnPassword(ctx, actor, current)
	if err != nil {
		return err
	}
	hash, err := hashPassword(ctx, next)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		changed, err := q.ReplacePassword(ctx, db.ReplacePasswordParams{
			OrgID: actor.OrgID, ID: actor.UserID, OldHash: *row.PasswordHash, PasswordHash: hash,
		})
		if err != nil {
			return err
		}
		if changed == 0 {
			return ErrCredentials
		}
		err = q.DeleteOtherSessions(ctx, db.DeleteOtherSessionsParams{OrgID: actor.OrgID, UserID: actor.UserID, KeepID: actor.SessionID})
		if err != nil {
			return err
		}
		// Whoever holds an unused reset link must not be able to undo this.
		if err := q.DeletePasswordReset(ctx, db.DeletePasswordResetParams{OrgID: actor.OrgID, UserID: actor.UserID}); err != nil {
			return err
		}
		return auditPassword(ctx, tx, audit.User(actor.UserID), actor.OrgID, actor.UserID, "user.password_changed", s.Clock.Now())
	})
	if err != nil {
		return err
	}
	s.Limits.forget(account)
	return nil
}

// Confirm notes that the actor entered their password again on the device they use. It works only
// if they signed in with it: a work account is confirmed at the provider.
func (s Store) Confirm(ctx context.Context, actor access.Actor, password string) error {
	row, account, err := s.checkOwnPassword(ctx, actor, password)
	if err != nil {
		return err
	}
	confirmed, err := db.New(s.Pool).ConfirmSession(ctx, db.ConfirmSessionParams{
		Now: s.Clock.Now(), OrgID: actor.OrgID, ID: actor.SessionID, PasswordHash: *row.PasswordHash,
	})
	if err != nil {
		return err
	}
	if confirmed == 0 {
		return ErrCredentials
	}
	s.Limits.forget(account)
	return nil
}

// checkOwnPassword counts as a failed attempt until the caller forgets the returned key.
func (s Store) checkOwnPassword(ctx context.Context, actor access.Actor, password string) (db.GetPasswordRow, string, error) {
	row, err := db.New(s.Pool).GetPassword(ctx, db.GetPasswordParams{OrgID: actor.OrgID, ID: actor.UserID})
	if err != nil {
		return row, "", err
	}
	account := accountKey(row.Email)
	if err := s.Limits.take(account, accountLimit, s.Clock.Now()); err != nil {
		return row, "", err
	}
	ok, err := checkPassword(ctx, password, row.PasswordHash)
	if err == nil && !ok {
		err = ErrCredentials
	}
	return row, account, err
}

func auditPassword(ctx context.Context, tx pgx.Tx, by audit.Actor, orgID, userID uuid.UUID, action string, at time.Time) error {
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: orgID, Actor: by, Action: action, Target: audit.Target{Kind: "user", ID: userID}, At: at,
	})
}
