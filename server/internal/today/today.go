// SPDX-License-Identifier: AGPL-3.0-or-later

// Package today counts what a manager should look at now.
package today

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/devices"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/fleet"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
)

// Store reads the numbers.
type Store struct {
	Pool        *pgxpool.Pool
	Clock       clock.Clock
	Inspections inspections.Store
}

// Numbers says how many records the matching lists have.
type Numbers struct {
	AsOf time.Time
	// The days whose inspections count, as midnight UTC. They differ only while it is not the
	// same day at every site.
	FromDay, ToDay time.Time

	Missed, Late, Unverified, Rejected int   // inspections
	DoNotOperate, SafetyDefects        int64 // whatever the day
	Phones                             int64 // with a report that needs attention, whatever the day and site
}

// Count reads the numbers of an org, or of one of its sites. It returns
// fleet.ErrNotFound if the org has no such site.
func (s Store) Count(ctx context.Context, orgID uuid.UUID, siteID *uuid.UUID) (Numbers, error) {
	q := db.New(s.Pool)
	if siteID != nil {
		_, err := q.GetSite(ctx, db.GetSiteParams{OrgID: orgID, ID: *siteID})
		if errors.Is(err, pgx.ErrNoRows) {
			return Numbers{}, fleet.ErrNotFound
		}
		if err != nil {
			return Numbers{}, err
		}
	}
	n := Numbers{AsOf: s.Clock.Now()}
	days, err := q.TodayAtSites(ctx, db.TodayAtSitesParams{Now: n.AsOf, OrgID: orgID, SiteID: siteID})
	if err != nil {
		return Numbers{}, err
	}
	n.FromDay, n.ToDay = days.FromDay, days.ToDay

	// Counting the entries of the log itself keeps the numbers the same as the lists. A day has
	// only a few for each vehicle.
	filter := inspections.LogFilter{SiteID: siteID, FromDay: &n.FromDay, ToDay: &n.ToDay}
	entries, err := s.Inspections.Log(ctx, orgID, filter, uuid.Nil, math.MaxInt32)
	if err != nil {
		return Numbers{}, err
	}
	for _, e := range entries {
		if e.Result == api.InspectionResultMissed {
			n.Missed++
		}
		if e.Late {
			n.Late++
		}
		if e.Level != nil {
			switch *e.Level {
			case api.ScanVerdictUnverified:
				n.Unverified++
			case api.ScanVerdictRejected:
				n.Rejected++
			}
		}
	}

	if n.DoNotOperate, err = q.CountDoNotOperate(ctx, db.CountDoNotOperateParams{OrgID: orgID, SiteID: siteID}); err != nil {
		return Numbers{}, err
	}
	if n.SafetyDefects, err = q.CountPendingSafetyDefects(ctx, db.CountPendingSafetyDefectsParams{OrgID: orgID, SiteID: siteID}); err != nil {
		return Numbers{}, err
	}
	n.Phones, err = devices.CountNeedingAttention(ctx, q, orgID, n.AsOf)
	return n, err
}
