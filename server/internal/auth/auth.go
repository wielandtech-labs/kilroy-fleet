// SPDX-License-Identifier: AGPL-3.0-or-later

// Package auth signs people in and out, and manages their passwords and devices.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors, TooManyError, users.ErrNotFound and users.InvalidError are the caller's
// doing. Every other error is a fault.
var (
	ErrCredentials     = errors.New("the email address or password is wrong")
	ErrUnauthenticated = errors.New("not signed in, or the session has ended")
	ErrDeviceNotFound  = errors.New("no such device in this organization")
	ErrForbidden       = errors.New("only an admin can do this for someone else")
	ErrUserNotFound    = errors.New("no such user")
	ErrUserInactive    = errors.New("the user is deactivated")
	ErrResetLink       = errors.New("this link was already used, was replaced by a newer one, or has expired")
)

const (
	// BrowserMaxAge is how long a dashboard session can last, however much it is used.
	BrowserMaxAge  = 30 * 24 * time.Hour
	browserMaxIdle = 24 * time.Hour

	accessTokenAge = time.Hour
	appMaxIdle     = 90 * 24 * time.Hour

	// lastSeenStep keeps a busy session from writing to the database on every request.
	lastSeenStep = time.Minute
)

// Store signs people in and reads and changes their sessions.
type Store struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Logger *slog.Logger
	Limits *Limits
}

// Attempt is someone trying to sign in.
type Attempt struct {
	Email, Password string
	Device          string     // what to call the browser or phone
	Address         netip.Addr // where the request came from
}

// AppTokens are what the driver app needs to stay signed in.
type AppTokens struct {
	Access, Refresh string
	AccessExpiresAt time.Time
}

// Device is a browser or phone that is signed in.
type Device struct {
	ID                    uuid.UUID
	Kind, Name            string
	CreatedAt, LastSeenAt time.Time
}

// SignInBrowser returns the token to keep in the browser's cookie.
func (s Store) SignInBrowser(ctx context.Context, a Attempt) (string, users.User, error) {
	token, now := rand.Text(), s.Clock.Now()
	user, err := s.signIn(ctx, a, db.InsertSessionParams{
		Kind: string(api.DeviceKindBrowser), Name: a.Device, Now: now, ExpiresAt: now.Add(browserMaxIdle),
		TokenHash: digest(token),
	})
	return token, user, err
}

// SignInApp signs a phone in.
func (s Store) SignInApp(ctx context.Context, a Attempt) (AppTokens, users.User, error) {
	name, err := users.CleanName("device name", a.Device)
	if err != nil {
		return AppTokens{}, users.User{}, err
	}
	now, family := s.Clock.Now(), rand.Text()
	tokens, refreshHash := newAppTokens(family, now)
	user, err := s.signIn(ctx, a, db.InsertSessionParams{
		Kind: string(api.DeviceKindApp), Name: name, Now: now, ExpiresAt: now.Add(appMaxIdle),
		TokenHash: digest(tokens.Access), AccessExpiresAt: pgtype.Timestamptz{Time: tokens.AccessExpiresAt, Valid: true},
		RefreshFamilyHash: digest(family), RefreshHash: refreshHash,
	})
	return tokens, user, err
}

// signIn checks the password, then adds the session.
func (s Store) signIn(ctx context.Context, a Attempt, session db.InsertSessionParams) (users.User, error) {
	email := strings.ToLower(strings.TrimSpace(a.Email))
	account, address := accountKey(email), addressKey(a.Address)
	if err := s.Limits.take(address, addressLimit, session.Now); err != nil {
		return users.User{}, err
	}
	if err := s.Limits.take(account, accountLimit, session.Now); err != nil {
		return users.User{}, err
	}

	q := db.New(s.Pool)
	var found db.GetSignInRow
	var err error
	if !strings.ContainsRune(email, 0) { // which Postgres cannot store
		found, err = q.GetSignIn(ctx, email)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return users.User{}, err
		}
	}
	if ok, err := checkPassword(ctx, a.Password, found.PasswordHash); err != nil {
		return users.User{}, err
	} else if !ok || !found.Active {
		return users.User{}, ErrCredentials
	}

	if session.ID, err = uuid.NewV7(); err != nil {
		return users.User{}, err
	}
	session.OrgID, session.UserID, session.PasswordHash = found.OrgID, found.ID, *found.PasswordHash
	if added, err := q.InsertSession(ctx, session); err != nil {
		return users.User{}, err
	} else if added == 0 {
		return users.User{}, ErrCredentials
	}
	s.Limits.forget(account)
	s.Limits.refund(address)

	err = q.DeleteExpiredSessions(ctx, db.DeleteExpiredSessionsParams{OrgID: found.OrgID, UserID: found.ID, Now: session.Now})
	if err != nil {
		return users.User{}, err
	}
	return s.users().Get(ctx, found.OrgID, found.ID)
}

// checkPassword takes as long without a hash as with one.
func checkPassword(ctx context.Context, password string, hash *string) (bool, error) {
	if hash != nil {
		return verifyPassword(ctx, password, *hash)
	}
	decoy, err := decoyHash()
	if err != nil {
		return false, err
	}
	_, err = verifyPassword(ctx, password, decoy)
	return false, err
}

// Authenticate returns whose token this is. It reads the user every time, so a change to
// their roles or a deactivation counts from the next request.
func (s Store) Authenticate(ctx context.Context, kind api.DeviceKind, token string) (access.Actor, error) {
	q, now := db.New(s.Pool), s.Clock.Now()
	row, err := q.GetSessionByToken(ctx, db.GetSessionByTokenParams{TokenHash: digest(token), Kind: string(kind), Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return access.Actor{}, ErrUnauthenticated
	}
	if err != nil {
		return access.Actor{}, err
	}
	if now.Sub(row.LastSeenAt) >= lastSeenStep {
		touch := db.TouchSessionParams{Now: now, OrgID: row.OrgID, ID: row.ID}
		if kind == api.DeviceKindBrowser {
			expires := now.Add(browserMaxIdle)
			if last := row.CreatedAt.Add(BrowserMaxAge); expires.After(last) {
				expires = last
			}
			touch.ExpiresAt = pgtype.Timestamptz{Time: expires, Valid: true}
		}
		if err := q.TouchSession(ctx, touch); err != nil {
			return access.Actor{}, err
		}
	}
	actor := access.Actor{OrgID: row.OrgID, UserID: row.UserID, SessionID: row.ID}
	for _, r := range row.Roles {
		actor.Roles = append(actor.Roles, api.Role(r))
	}
	for _, p := range row.Permissions {
		actor.Permissions = append(actor.Permissions, api.Permission(p))
	}
	return actor, nil
}

// Refresh trades a refresh token for new tokens. A token that was already traded ends
// the session, because either the app or a thief is using a copy.
func (s Store) Refresh(ctx context.Context, refresh string) (AppTokens, users.User, error) {
	family, _, ok := strings.Cut(refresh, ".")
	if !ok {
		return AppTokens{}, users.User{}, ErrUnauthenticated
	}
	now := s.Clock.Now()
	tokens, refreshHash := newAppTokens(family, now)
	var row db.LockSessionByRefreshFamilyRow
	reused := false
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		var err error
		row, err = q.LockSessionByRefreshFamily(ctx, db.LockSessionByRefreshFamilyParams{RefreshFamilyHash: digest(family), Now: now})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthenticated
		}
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(row.RefreshHash, digest(refresh)) == 0 {
			reused = true
			return q.DeleteSession(ctx, db.DeleteSessionParams{OrgID: row.OrgID, ID: row.ID})
		}
		return q.RotateSession(ctx, db.RotateSessionParams{
			OrgID: row.OrgID, ID: row.ID, Now: now, ExpiresAt: now.Add(appMaxIdle),
			TokenHash: digest(tokens.Access), AccessExpiresAt: tokens.AccessExpiresAt, RefreshHash: refreshHash,
		})
	})
	if err != nil {
		return AppTokens{}, users.User{}, err
	}
	if reused {
		s.Logger.WarnContext(ctx, "signed a device out because it sent an old refresh token",
			"org_id", row.OrgID, "user_id", row.UserID, "device_id", row.ID)
		return AppTokens{}, users.User{}, ErrUnauthenticated
	}
	user, err := s.users().Get(ctx, row.OrgID, row.UserID)
	return tokens, user, err
}

// SignOut ends the actor's own session.
func (s Store) SignOut(ctx context.Context, actor access.Actor) error {
	return db.New(s.Pool).DeleteSession(ctx, db.DeleteSessionParams{OrgID: actor.OrgID, ID: actor.SessionID})
}

// Devices returns up to limit devices of a user, whose ID comes after the given one.
func (s Store) Devices(ctx context.Context, actor access.Actor, userID, after uuid.UUID, limit int32) ([]Device, error) {
	if userID != actor.UserID {
		if !actor.IsAdmin() {
			return nil, ErrForbidden
		}
		if _, err := s.users().Get(ctx, actor.OrgID, userID); err != nil {
			return nil, err
		}
	}
	rows, err := db.New(s.Pool).ListSessions(ctx, db.ListSessionsParams{
		OrgID: actor.OrgID, UserID: userID, AfterID: after, Now: s.Clock.Now(), MaxRows: limit,
	})
	if err != nil {
		return nil, err
	}
	found := make([]Device, len(rows))
	for i, row := range rows {
		found[i] = Device(row)
	}
	return found, nil
}

// Revoke ends the session of the actor's own device or, for an admin, of any in the org.
func (s Store) Revoke(ctx context.Context, actor access.Actor, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		row, err := q.LockSession(ctx, db.LockSessionParams{OrgID: actor.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrDeviceNotFound
		}
		if err != nil {
			return err
		}
		if row.UserID != actor.UserID && !actor.IsAdmin() {
			return ErrForbidden
		}
		if err := q.DeleteSession(ctx, db.DeleteSessionParams{OrgID: actor.OrgID, ID: id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "device.revoked",
			Target: audit.Target{Kind: "device", ID: id}, At: s.Clock.Now(),
			Before: struct {
				UserID uuid.UUID `json:"user_id"`
				Kind   string    `json:"kind"`
				Name   string    `json:"name"`
			}{row.UserID, row.Kind, row.Name},
		})
	})
}

func (s Store) users() users.Store { return users.Store{Pool: s.Pool, Clock: s.Clock} }

// newAppTokens returns new tokens for a session, and what to store of the refresh token.
func newAppTokens(family string, now time.Time) (AppTokens, []byte) {
	t := AppTokens{Access: rand.Text(), Refresh: family + "." + rand.Text(), AccessExpiresAt: now.Add(accessTokenAge)}
	return t, digest(t.Refresh)
}

// digest is what the database stores of a token. Tokens are too random to guess, so
// unlike passwords they need no slow hash.
func digest(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
