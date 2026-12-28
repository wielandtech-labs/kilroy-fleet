// SPDX-License-Identifier: AGPL-3.0-or-later

package schedules

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"
	_ "time/tzdata" // for servers whose system has no time zone files

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// daysAhead is how many days after today have expected inspections. The daily job can miss
// all but one of them without leaving a gap.
const daysAhead = 7

const day = 24 * time.Hour

// Args are the arguments of the daily job, which has none.
type Args struct{}

// Kind names the job in the queue.
func (Args) Kind() string { return "expected_inspections" }

// Worker does the daily job.
type Worker struct {
	river.WorkerDefaults[Args]
	Store  Store
	Logger *slog.Logger
}

// Timeout allows for more than the usual minute, because the job goes through every vehicle.
func (Worker) Timeout(*river.Job[Args]) time.Duration { return 10 * time.Minute }

// Work creates the expected inspections of every org.
func (w Worker) Work(ctx context.Context, _ *river.Job[Args]) error {
	if err := w.Store.RefreshAll(ctx); err != nil {
		return err
	}
	w.Logger.InfoContext(ctx, "expected inspections are up to date")
	return nil
}

// RefreshAll updates the expected inspections of every org.
func (s Store) RefreshAll(ctx context.Context) error {
	return s.eachOrg(ctx, func(tx pgx.Tx, orgID uuid.UUID) error {
		return Refresh(ctx, tx, orgID, nil, s.Clock.Now())
	})
}

// eachOrg runs do for every org, in a transaction that holds the lock on it. A problem in one
// org does not keep do from the others.
func (s Store) eachOrg(ctx context.Context, do func(tx pgx.Tx, orgID uuid.UUID) error) error {
	orgIDs, err := db.New(s.Pool).ListOrgIDs(ctx)
	if err != nil {
		return err
	}
	var problems []error
	for _, orgID := range orgIDs {
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			if err := db.New(tx).LockOrg(ctx, orgID); err != nil {
				return err
			}
			return do(tx, orgID)
		})
		if err != nil {
			problems = append(problems, fmt.Errorf("expected inspections of org %s: %w", orgID, err))
		}
	}
	return errors.Join(problems...)
}

// key names an expected inspection. There is at most one for each key.
type key struct {
	vehicleID      uuid.UUID
	inspectionType string
	day            time.Time
}

// plan is the rest of an expected inspection.
type plan struct {
	siteID                uuid.UUID
	timeZone              string
	deadlineAt, graceEnds time.Time
}

type ownerDay struct {
	id  uuid.UUID // of a site or vehicle
	day time.Time
}

// Refresh makes the expected inspections of the days after today match the schedules, for one
// vehicle or, if that is nil, for the whole org. Days that have started stay as they are. The
// caller's transaction must hold the lock on the org. Call this after any change to a
// schedule, or to a vehicle's site, type or status.
func Refresh(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, vehicleID *uuid.UUID, now time.Time) error {
	q := db.New(tx)
	vehicles, err := q.ListVehiclesToSchedule(ctx, db.ListVehiclesToScheduleParams{OrgID: orgID, VehicleID: vehicleID})
	if err != nil {
		return err
	}
	zones, err := loadZones(vehicles)
	if err != nil {
		return err
	}
	// No time zone is a whole day behind UTC.
	from := dayAt(now, time.UTC).Add(-day)
	wanted, err := planned(ctx, q, orgID, vehicleID, now, from, vehicles, zones)
	if err != nil {
		return err
	}

	siteZone := map[uuid.UUID]*time.Location{} // by vehicle
	for _, v := range vehicles {
		siteZone[v.ID] = zones[v.TimeZone]
	}
	rows, err := q.ListExpectedInspectionsFrom(ctx, db.ListExpectedInspectionsFromParams{OrgID: orgID, FromDay: from, VehicleID: vehicleID})
	if err != nil {
		return err
	}
	var outdated []uuid.UUID
	for _, row := range rows {
		k := key{row.VehicleID, row.InspectionType, row.Day}
		zone, ok := zones[row.TimeZone] // which the site or vehicle may have had only before
		if !ok {
			if zone, err = time.LoadLocation(row.TimeZone); err != nil {
				return err
			}
			zones[row.TimeZone] = zone
		}
		started := !row.Day.After(dayAt(now, zone)) || !row.Day.After(dayAt(now, siteZone[row.VehicleID]))
		if started || row.Status != string(api.ExpectedStatusDue) {
			delete(wanted, k)
			continue
		}
		p, ok := wanted[k]
		if ok && p.siteID == row.SiteID && p.timeZone == row.TimeZone && p.deadlineAt.Equal(row.DeadlineAt) && p.graceEnds.Equal(row.GraceEndsAt) {
			delete(wanted, k)
			continue
		}
		outdated = append(outdated, row.ID)
	}
	if len(outdated) > 0 {
		if err := q.DeleteExpectedInspections(ctx, db.DeleteExpectedInspectionsParams{OrgID: orgID, Ids: outdated}); err != nil {
			return err
		}
	}
	return insert(ctx, q, orgID, wanted)
}

func insert(ctx context.Context, q *db.Queries, orgID uuid.UUID, wanted map[key]plan) error {
	if len(wanted) == 0 {
		return nil
	}
	added := make([]db.InsertExpectedInspectionParams, 0, len(wanted))
	for k, p := range wanted {
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		added = append(added, db.InsertExpectedInspectionParams{
			ID: id, OrgID: orgID, VehicleID: k.vehicleID, InspectionType: k.inspectionType, Day: k.day,
			SiteID: p.siteID, TimeZone: p.timeZone, DeadlineAt: p.deadlineAt, GraceEndsAt: p.graceEnds,
		})
	}
	var failed error
	q.InsertExpectedInspection(ctx, added).Exec(func(_ int, err error) {
		if failed == nil {
			failed = err
		}
	})
	return failed
}

// planned returns what the schedules ask for on the days after today.
func planned(ctx context.Context, q *db.Queries, orgID uuid.UUID, vehicleID *uuid.UUID, now, from time.Time,
	vehicles []db.ListVehiclesToScheduleRow, zones map[string]*time.Location,
) (map[key]plan, error) {
	all, err := list(ctx, q, orgID, Owner{}, uuid.Nil, math.MaxInt32)
	if err != nil {
		return nil, err
	}
	schedules := map[uuid.UUID]Schedule{} // by site or vehicle
	for _, s := range all {
		if s.VehicleID != nil {
			schedules[*s.VehicleID] = s
		} else {
			schedules[*s.SiteID] = s
		}
	}
	free := map[ownerDay]bool{}
	holidays, err := q.ListHolidaysFrom(ctx, db.ListHolidaysFromParams{OrgID: orgID, FromDay: from})
	if err != nil {
		return nil, err
	}
	for _, h := range holidays {
		free[ownerDay{h.SiteID, h.Day}] = true
	}
	unused, err := q.ListUnusedDaysFrom(ctx, db.ListUnusedDaysFromParams{OrgID: orgID, FromDay: from, VehicleID: vehicleID})
	if err != nil {
		return nil, err
	}
	for _, u := range unused {
		free[ownerDay{u.VehicleID, u.Day}] = true
	}

	wanted := map[key]plan{}
	for _, v := range vehicles {
		schedule, ok := schedules[v.ID]
		if !ok {
			schedule, ok = schedules[v.SiteID]
		}
		if !ok || !v.Active {
			continue
		}
		zone := zones[v.TimeZone]
		today := dayAt(now, zone)
		for n := range daysAhead {
			date := today.AddDate(0, 0, n+1)
			if !slices.Contains(schedule.Weekdays, weekdays[date.Weekday()]) || free[ownerDay{v.SiteID, date}] || free[ownerDay{v.ID, date}] {
				continue
			}
			for _, i := range schedule.Inspections {
				if !slices.Contains(v.InspectionTypes, string(i.InspectionType)) {
					continue
				}
				deadline, err := localTime(date, i.Deadline, zone)
				if err != nil {
					return nil, err
				}
				wanted[key{v.ID, string(i.InspectionType), date}] = plan{
					siteID: v.SiteID, timeZone: v.TimeZone,
					deadlineAt: deadline, graceEnds: deadline.Add(time.Duration(*i.GraceMinutes) * time.Minute),
				}
			}
		}
	}
	return wanted, nil
}

func loadZones(vehicles []db.ListVehiclesToScheduleRow) (map[string]*time.Location, error) {
	zones := map[string]*time.Location{}
	for _, v := range vehicles {
		if zones[v.TimeZone] != nil {
			continue
		}
		zone, err := time.LoadLocation(v.TimeZone)
		if err != nil {
			return nil, err
		}
		zones[v.TimeZone] = zone
	}
	return zones, nil
}

// dayAt returns the calendar day in a time zone, as midnight UTC of that day.
func dayAt(t time.Time, zone *time.Location) time.Time {
	year, month, date := t.In(zone).Date()
	return time.Date(year, month, date, 0, 0, 0, 0, time.UTC)
}

// localTime returns when clocks in a time zone show a time, such as "08:00", on a day. If they
// show it twice, because they are set back, the second one counts. If they skip it, it is as
// long after the change as it would have been, so 02:30 becomes 03:30. time.Date does not
// promise any choice.
func localTime(date time.Time, hhmm string, zone *time.Location) (time.Time, error) {
	of, err := time.Parse("15:04", hhmm)
	if err != nil {
		return time.Time{}, err
	}
	shown := date.Add(time.Duration(of.Hour())*time.Hour + time.Duration(of.Minute())*time.Minute)
	// The time under the offsets in use a day earlier and a day later.
	_, before := shown.Add(-day).In(zone).Zone()
	_, after := shown.Add(day).In(zone).Zone()
	early := shown.Add(-time.Duration(before) * time.Second)
	late := shown.Add(-time.Duration(after) * time.Second)
	if _, offset := late.In(zone).Zone(); offset == after {
		if _, offset := early.In(zone).Zone(); offset != before || late.After(early) {
			return late, nil
		}
	}
	return early, nil
}
