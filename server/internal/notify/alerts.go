// SPDX-License-Identifier: AGPL-3.0-or-later

package notify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// Store reads and changes which emails people get.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// Get returns what a user of the actor's org gets, by site.
func (s Store) Get(ctx context.Context, actor access.Actor, userID uuid.UUID) ([]api.SiteAlerts, error) {
	q := db.New(s.Pool)
	if _, err := user(ctx, q, actor, userID); err != nil {
		return nil, err
	}
	return get(ctx, q, actor.OrgID, userID)
}

// Set replaces what a user of the actor's org gets.
func (s Store) Set(ctx context.Context, actor access.Actor, userID uuid.UUID, wanted []api.SiteAlerts) ([]api.SiteAlerts, error) {
	wanted, err := cleaned(wanted)
	if err != nil {
		return nil, err
	}
	return wanted, pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		u, err := user(ctx, q, actor, userID)
		if err != nil {
			return err
		}
		before, err := get(ctx, q, actor.OrgID, userID)
		if err != nil || reflect.DeepEqual(before, wanted) {
			return err
		}
		if err := q.DeleteUserAlerts(ctx, db.DeleteUserAlertsParams{OrgID: actor.OrgID, UserID: userID}); err != nil {
			return err
		}
		for _, site := range wanted {
			if _, err := q.GetSite(ctx, db.GetSiteParams{OrgID: actor.OrgID, ID: site.SiteId}); errors.Is(err, pgx.ErrNoRows) {
				return users.InvalidError("there is no site with this ID")
			} else if err != nil {
				return err
			}
			alerts := make([]string, len(site.Alerts))
			for i, alert := range site.Alerts {
				if !slices.ContainsFunc(u.Roles, func(role string) bool { return slices.Contains(roles[alert], role) }) {
					return users.InvalidError(fmt.Sprintf("this user has no role that can get %q", alert))
				}
				alerts[i] = string(alert)
			}
			err := q.InsertUserAlerts(ctx, db.InsertUserAlertsParams{OrgID: actor.OrgID, UserID: userID, SiteID: site.SiteId, Alerts: alerts})
			if err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "user.alerts_changed",
			Target: audit.Target{Kind: "user", ID: userID}, At: s.Clock.Now(), Before: audited{before}, After: audited{wanted},
		})
	})
}

// audited is what the audit log keeps of someone's choices.
type audited struct {
	Sites []api.SiteAlerts `json:"sites"`
}

// user finds a user whose choices the actor may see and change: their own, and for an admin
// everyone's.
func user(ctx context.Context, q *db.Queries, actor access.Actor, id uuid.UUID) (db.GetUserRow, error) {
	if id != actor.UserID && !actor.IsAdmin() {
		return db.GetUserRow{}, users.ErrNotFound
	}
	row, err := q.GetUser(ctx, db.GetUserParams{OrgID: actor.OrgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.GetUserRow{}, users.ErrNotFound
	}
	return row, err
}

func get(ctx context.Context, q *db.Queries, orgID, userID uuid.UUID) ([]api.SiteAlerts, error) {
	rows, err := q.ListUserAlerts(ctx, db.ListUserAlertsParams{OrgID: orgID, UserID: userID})
	found := []api.SiteAlerts{}
	for _, row := range rows {
		if len(found) == 0 || found[len(found)-1].SiteId != row.SiteID {
			found = append(found, api.SiteAlerts{SiteId: row.SiteID})
		}
		last := &found[len(found)-1]
		last.Alerts = append(last.Alerts, api.AlertKind(row.Alert))
	}
	return found, err
}

// cleaned returns valid choices as get returns them: sorted, without repeats, and without sites
// that have none.
func cleaned(wanted []api.SiteAlerts) ([]api.SiteAlerts, error) {
	if wanted == nil { // rather than taking everything away
		return nil, users.InvalidError("the list of sites is missing")
	}
	out := []api.SiteAlerts{}
	for _, site := range wanted {
		alerts, err := users.CleanSet("kind of email", site.Alerts)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out, func(other api.SiteAlerts) bool { return other.SiteId == site.SiteId }) {
			return nil, users.InvalidError("each site can be in the list only once")
		}
		if len(alerts) == 0 {
			continue
		}
		kinds := make([]api.AlertKind, len(alerts))
		for i, alert := range alerts {
			kinds[i] = api.AlertKind(alert)
		}
		out = append(out, api.SiteAlerts{SiteId: site.SiteId, Alerts: kinds})
	}
	slices.SortFunc(out, func(a, b api.SiteAlerts) int { return bytes.Compare(a.SiteId[:], b.SiteId[:]) })
	return out, nil
}
