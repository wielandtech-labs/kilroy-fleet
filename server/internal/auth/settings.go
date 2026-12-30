// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	defaultOfflineDays = 7
	maxOfflineDays     = 30
)

// Settings say how people in an org can sign in.
type Settings struct {
	Issuer, ClientID string // empty without a provider
	clientSecret     string
	WorkAccountRoles []string   // whoever holds one of these needs a work account
	EmergencyAdminID *uuid.UUID // the admin whose password works anyway
	PINOfflineDays   int
}

// NewSettings replace an org's settings. Without a client secret, the current one stays.
type NewSettings struct {
	Issuer, ClientID, ClientSecret string
	WorkAccountRoles               []api.Role
	EmergencyAdminID               *uuid.UUID
	PINOfflineDays                 int
}

// Settings returns the settings of the actor's org.
func (s Store) Settings(ctx context.Context, actor access.Actor) (Settings, error) {
	return s.settings(ctx, db.New(s.Pool), actor.OrgID)
}

func (s Store) settings(ctx context.Context, q *db.Queries, orgID uuid.UUID) (Settings, error) {
	row, err := q.GetSignInSettings(ctx, orgID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Settings{WorkAccountRoles: []string{}, PINOfflineDays: defaultOfflineDays}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	found := Settings{WorkAccountRoles: row.WorkAccountRoles, EmergencyAdminID: row.EmergencyAdminID, PINOfflineDays: int(row.PinOfflineDays)}
	if row.Issuer != nil {
		found.Issuer, found.ClientID, found.clientSecret = *row.Issuer, *row.ClientID, *row.ClientSecret
	}
	return found, nil
}

func (s Store) pinOfflineDays(ctx context.Context, orgID uuid.UUID) (*int, error) {
	found, err := s.settings(ctx, db.New(s.Pool), orgID)
	return &found.PINOfflineDays, err
}

// SaveSettings replaces the settings of the actor's org.
func (s Store) SaveSettings(ctx context.Context, actor access.Actor, n NewSettings) (Settings, error) {
	after := Settings{
		Issuer: strings.TrimSpace(n.Issuer), ClientID: strings.TrimSpace(n.ClientID), clientSecret: strings.TrimSpace(n.ClientSecret),
		PINOfflineDays: n.PINOfflineDays,
	}
	var err error
	if after.WorkAccountRoles, err = users.CleanSet("role", n.WorkAccountRoles); err != nil {
		return Settings{}, err
	}
	if n.PINOfflineDays < 0 || n.PINOfflineDays > maxOfflineDays {
		return Settings{}, users.InvalidError("the days for signing in without a connection must be from 0 to 30")
	}
	if len(after.WorkAccountRoles) > 0 {
		if after.EmergencyAdminID = n.EmergencyAdminID; after.EmergencyAdminID == nil {
			return Settings{}, ErrEmergencyAdmin
		}
		if after.Issuer == "" {
			return Settings{}, users.InvalidError("no role can require a work account without a provider")
		}
	}
	if after.Issuer != "" {
		if err := s.checkProvider(ctx, after); err != nil {
			return Settings{}, err
		}
	}

	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		// The emergency admin must not lose the role at the same moment.
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		before, err := s.settings(ctx, q, actor.OrgID)
		if err != nil {
			return err
		}
		newSecret := after.clientSecret != ""
		if after.Issuer != "" && !newSecret {
			// The secret must not go to another provider.
			if after.Issuer != before.Issuer {
				return users.InvalidError("a new provider needs its client secret")
			}
			after.clientSecret = before.clientSecret
		}
		if after.EmergencyAdminID != nil {
			ok, err := q.CanBeEmergencyAdmin(ctx, db.CanBeEmergencyAdminParams{OrgID: actor.OrgID, UserID: *after.EmergencyAdminID})
			if err != nil {
				return err
			}
			if !ok {
				return ErrEmergencyAdmin
			}
		}
		row := db.SaveSignInSettingsParams{
			OrgID: actor.OrgID, WorkAccountRoles: after.WorkAccountRoles, EmergencyAdminID: after.EmergencyAdminID,
			PinOfflineDays: int32(after.PINOfflineDays), //nolint:gosec // checked above
		}
		if after.Issuer != "" {
			row.Issuer, row.ClientID, row.ClientSecret = &after.Issuer, &after.ClientID, &after.clientSecret
		}
		if err := q.SaveSignInSettings(ctx, row); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "sign_in_settings.updated",
			Target: audit.Target{Kind: "org", ID: actor.OrgID}, At: s.Clock.Now(),
			Before: before.audited(false), After: after.audited(newSecret),
		})
	})
	return after, err
}

// checkProvider makes sure that the server can use a provider, before anyone depends on it.
func (s Store) checkProvider(ctx context.Context, n Settings) error {
	u, err := url.Parse(n.Issuer)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(n.Issuer) > 500 {
		return users.InvalidError("the issuer must be an address that starts with https://")
	}
	if n.ClientID == "" || len(n.ClientID) > 500 || len(n.clientSecret) > 1000 || strings.ContainsRune(n.ClientID+n.clientSecret, 0) {
		return users.InvalidError("the client ID or client secret is not valid")
	}
	if _, err := s.Providers.find(ctx, n.Issuer, s.Clock.Now()); err != nil {
		s.Logger.WarnContext(ctx, "the work account provider cannot be used", "error", err)
		return ErrProvider
	}
	return nil
}

// audited returns what the audit log keeps. The secret itself never goes there.
func (n Settings) audited(newSecret bool) any {
	return struct {
		Issuer           string     `json:"issuer"`
		ClientID         string     `json:"client_id"`
		NewSecret        bool       `json:"new_client_secret,omitempty"`
		WorkAccountRoles []string   `json:"work_account_roles"`
		EmergencyAdminID *uuid.UUID `json:"emergency_admin_id"`
		PINOfflineDays   int        `json:"pin_offline_days"`
	}{n.Issuer, n.ClientID, newSecret, n.WorkAccountRoles, n.EmergencyAdminID, n.PINOfflineDays}
}
