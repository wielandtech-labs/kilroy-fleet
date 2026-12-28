// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import (
	"context"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // for servers whose system has no time zone files

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// Site is a place that vehicles belong to.
type Site struct {
	ID                     uuid.UUID
	Name, TimeZone, Status string
}

// SiteChanges holds the details to change. Nil means no change.
type SiteChanges struct {
	Name, TimeZone *string
	Status         *api.SiteLifecycle
}

// SiteInUseError says how many active vehicles keep a site from being retired.
type SiteInUseError int64

func (e SiteInUseError) Error() string {
	return fmt.Sprintf("the site has %d active vehicles; move or retire them first", int64(e))
}

// ListSites returns up to limit sites of an org whose ID comes after the given one.
func (s Store) ListSites(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]Site, error) {
	return listSites(ctx, db.New(s.Pool), orgID, after, limit)
}

func listSites(ctx context.Context, q *db.Queries, orgID, after uuid.UUID, limit int32) ([]Site, error) {
	rows, err := q.ListSites(ctx, db.ListSitesParams{OrgID: orgID, AfterID: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	found := make([]Site, len(rows))
	for i, row := range rows {
		found[i] = Site(row)
	}
	return found, nil
}

// CreateSite adds an active site to the actor's org.
func (s Store) CreateSite(ctx context.Context, actor access.Actor, name, timeZone string) (Site, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Site{}, err
	}
	site, err := Site{ID: id, Status: active}.with(SiteChanges{Name: &name, TimeZone: &timeZone})
	if err != nil {
		return Site{}, err
	}
	return site, s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		err := q.InsertSite(ctx, db.InsertSiteParams{
			ID: id, OrgID: actor.OrgID, Name: site.Name, TimeZone: site.TimeZone, CreatedAt: s.Clock.Now(),
		})
		if err != nil {
			return refused(err)
		}
		return s.log(ctx, tx, actor, "site", "created", id, nil, site.audited())
	})
}

// UpdateSite changes a site in the actor's org and returns the result.
func (s Store) UpdateSite(ctx context.Context, actor access.Actor, id uuid.UUID, c SiteChanges) (Site, error) {
	var after Site
	err := s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.GetSite(ctx, db.GetSiteParams{OrgID: actor.OrgID, ID: id})
		if err != nil {
			return notFound(err)
		}
		before := Site(row)
		if after, err = before.with(c); err != nil || after == before {
			return err
		}
		verb := "updated"
		if before.Status != after.Status {
			verb = "reactivated"
			if after.Status == retired {
				verb = "retired"
				count, err := q.CountActiveVehiclesAtSite(ctx, db.CountActiveVehiclesAtSiteParams{OrgID: actor.OrgID, SiteID: id})
				if err != nil {
					return err
				}
				if count > 0 {
					return SiteInUseError(count)
				}
			}
		}
		err = q.UpdateSite(ctx, db.UpdateSiteParams{
			Name: after.Name, TimeZone: after.TimeZone, Status: after.Status, OrgID: actor.OrgID, ID: id,
		})
		if err != nil {
			return refused(err)
		}
		if before.TimeZone != after.TimeZone {
			if err := schedules.Refresh(ctx, tx, actor.OrgID, nil, s.Clock.Now()); err != nil {
				return err
			}
		}
		return s.log(ctx, tx, actor, "site", verb, id, before.audited(), after.audited())
	})
	return after, err
}

// with returns the site after valid changes.
func (s Site) with(c SiteChanges) (Site, error) {
	var err error
	if c.Name != nil {
		if s.Name, err = users.CleanName("name", *c.Name); err != nil {
			return Site{}, err
		}
	}
	if c.TimeZone != nil {
		if !validTimeZone(*c.TimeZone) {
			return Site{}, users.InvalidError("the time zone must be an IANA name, such as America/Chicago")
		}
		s.TimeZone = *c.TimeZone
	}
	if c.Status != nil {
		if !c.Status.Valid() {
			return Site{}, users.InvalidError(fmt.Sprintf("%q is not a status; use active or retired", *c.Status))
		}
		s.Status = string(*c.Status)
	}
	return s, nil
}

// validTimeZone reports whether name is one that every system knows. LoadLocation also
// accepts files that only some systems have, such as localtime and posix/America/Chicago.
func validTimeZone(name string) bool {
	if name == "UTC" {
		return true
	}
	area, _, ok := strings.Cut(name, "/")
	if !ok || area == "posix" || area == "right" {
		return false
	}
	_, err := time.LoadLocation(name)
	return err == nil
}

// audited returns what the audit log keeps of a site.
func (s Site) audited() any {
	return struct {
		Name     string `json:"name"`
		TimeZone string `json:"time_zone"`
		Status   string `json:"status"`
	}{s.Name, s.TimeZone, s.Status}
}
