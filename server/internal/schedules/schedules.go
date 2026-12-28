// SPDX-License-Identifier: AGPL-3.0-or-later

// Package schedules manages when inspections are expected, and works out the expected
// inspections of the next days.
package schedules

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors and users.InvalidError are the caller's doing. Every other error is a fault.
var (
	ErrNotFound   = errors.New("no such record in this organization")
	ErrDayStarted = errors.New("only days after today can change, because this day has already started at the site")
	ErrDayTaken   = errors.New("there is already an entry for this day")
	ErrDone       = errors.New("this inspection was done on time, so there is nothing to excuse")
	ErrExcused    = errors.New("this inspection is already excused; undo that first to give another reason")
	ErrNotExcused = errors.New("this inspection is not excused")
)

const maxGrace = 24 * 60 // minutes

// weekdays has the order of time.Weekday, which starts on Sunday.
var weekdays = []api.Weekday{
	api.WeekdaySunday, api.WeekdayMonday, api.WeekdayTuesday, api.WeekdayWednesday, api.WeekdayThursday, api.WeekdayFriday, api.WeekdaySaturday,
}

var clockTime = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// Owner is what a schedule belongs to. Exactly one of the IDs is set.
type Owner struct{ SiteID, VehicleID *uuid.UUID }

// Schedule says which inspections to expect on which weekdays. The weekdays start on Monday,
// and the inspections are sorted by deadline.
type Schedule struct {
	ID uuid.UUID
	Owner
	Weekdays    []api.Weekday
	Inspections []api.ScheduledInspection
}

// Holiday is a day on which nothing is expected at a site. Days in this package are midnight
// UTC of the calendar day.
type Holiday struct {
	ID, SiteID uuid.UUID
	Day        time.Time
	Name       string
}

// UnusedDay is a day on which nothing is expected of a vehicle.
type UnusedDay struct {
	ID, VehicleID uuid.UUID
	Day           time.Time
	Reason        string
}

// Store reads and changes schedules.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// change runs a change to the actor's schedules, then updates the expected inspections of the
// vehicle that do returns, or of the whole org if that is nil. It holds the same lock as
// changes to the fleet.
func (s Store) change(ctx context.Context, actor access.Actor, do func(pgx.Tx, *db.Queries, time.Time) (*uuid.UUID, error)) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		now := s.Clock.Now() // the same for both, so that no day starts in between
		vehicleID, err := do(tx, q, now)
		if err != nil {
			return err
		}
		return Refresh(ctx, tx, actor.OrgID, vehicleID, now)
	})
}

func (s Store) log(ctx context.Context, tx pgx.Tx, actor access.Actor, kind, verb string, id uuid.UUID, before, after any) error {
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: kind + "." + verb,
		Target: audit.Target{Kind: kind, ID: id}, At: s.Clock.Now(), Before: before, After: after,
	})
}

// List returns up to limit schedules of an org whose ID comes after the given one. An ID in
// the owner limits the list to that site or vehicle.
func (s Store) List(ctx context.Context, orgID uuid.UUID, of Owner, after uuid.UUID, limit int32) ([]Schedule, error) {
	return list(ctx, db.New(s.Pool), orgID, of, after, limit)
}

func list(ctx context.Context, q *db.Queries, orgID uuid.UUID, of Owner, after uuid.UUID, limit int32) ([]Schedule, error) {
	rows, err := q.ListSchedules(ctx, db.ListSchedulesParams{
		OrgID: orgID, AfterID: after, SiteID: of.SiteID, VehicleID: of.VehicleID, MaxRows: limit,
	})
	if err != nil {
		return nil, err
	}
	found := make([]Schedule, len(rows))
	for i, row := range rows {
		found[i] = Schedule{ID: row.ID, Owner: Owner{row.SiteID, row.VehicleID}, Weekdays: make([]api.Weekday, len(row.Weekdays))}
		for j, day := range row.Weekdays {
			found[i].Weekdays[j] = api.Weekday(day)
		}
		if err := json.Unmarshal(row.Inspections, &found[i].Inspections); err != nil {
			return nil, fmt.Errorf("read schedule %s: %w", row.ID, err)
		}
	}
	return found, nil
}

// Set gives a site or vehicle of the actor's org a schedule, in place of any that it has.
func (s Store) Set(ctx context.Context, actor access.Actor, of Owner, content api.ScheduleContent) (Schedule, error) {
	after, err := clean(content)
	if err != nil {
		return Schedule{}, err
	}
	after.Owner = of
	return after, s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries, _ time.Time) (*uuid.UUID, error) {
		before, err := current(ctx, q, actor.OrgID, of)
		if err != nil {
			return nil, err
		}
		days := make([]string, len(after.Weekdays))
		for i, day := range after.Weekdays {
			days[i] = string(day)
		}
		inspections, err := json.Marshal(after.Inspections)
		if err != nil {
			return nil, err
		}
		if before != nil {
			after.ID = before.ID
			if reflect.DeepEqual(*before, after) {
				return of.VehicleID, nil
			}
			err = q.UpdateSchedule(ctx, db.UpdateScheduleParams{Weekdays: days, Inspections: inspections, OrgID: actor.OrgID, ID: after.ID})
			if err != nil {
				return nil, err
			}
			return of.VehicleID, s.log(ctx, tx, actor, "schedule", "updated", after.ID, before.audited(), after.audited())
		}
		if after.ID, err = uuid.NewV7(); err != nil {
			return nil, err
		}
		err = q.InsertSchedule(ctx, db.InsertScheduleParams{
			ID: after.ID, OrgID: actor.OrgID, SiteID: of.SiteID, VehicleID: of.VehicleID, Weekdays: days, Inspections: inspections,
		})
		if err != nil {
			return nil, err
		}
		return of.VehicleID, s.log(ctx, tx, actor, "schedule", "created", after.ID, nil, after.audited())
	})
}

// Delete removes the schedule of a site or vehicle in the actor's org.
func (s Store) Delete(ctx context.Context, actor access.Actor, of Owner) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries, _ time.Time) (*uuid.UUID, error) {
		before, err := current(ctx, q, actor.OrgID, of)
		if err != nil {
			return nil, err
		}
		if before == nil {
			return nil, ErrNotFound
		}
		if err := q.DeleteSchedule(ctx, db.DeleteScheduleParams{OrgID: actor.OrgID, ID: before.ID}); err != nil {
			return nil, err
		}
		return of.VehicleID, s.log(ctx, tx, actor, "schedule", "deleted", before.ID, before.audited(), nil)
	})
}

// current returns the schedule of a site or vehicle, or nil if it has none. It fails with
// ErrNotFound if the org has no such site or vehicle.
func current(ctx context.Context, q *db.Queries, orgID uuid.UUID, of Owner) (*Schedule, error) {
	var err error
	if of.SiteID != nil {
		_, err = q.GetSite(ctx, db.GetSiteParams{OrgID: orgID, ID: *of.SiteID})
	} else {
		_, err = q.GetVehicle(ctx, db.GetVehicleParams{OrgID: orgID, ID: *of.VehicleID})
	}
	if err != nil {
		return nil, notFound(err)
	}
	found, err := list(ctx, q, orgID, of, uuid.Nil, 1)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	return &found[0], nil
}

// clean returns the content in the form it is stored in.
func clean(content api.ScheduleContent) (Schedule, error) {
	if content.Weekdays == nil || content.Inspections == nil {
		return Schedule{}, users.InvalidError("a schedule needs weekdays and inspections, though both can be empty")
	}
	if (len(content.Weekdays) == 0) != (len(content.Inspections) == 0) {
		return Schedule{}, users.InvalidError("choose both weekdays and inspections, or neither if nothing is expected")
	}
	for _, day := range content.Weekdays {
		if !day.Valid() {
			return Schedule{}, users.InvalidError(fmt.Sprintf("%q is not a weekday", string(day)))
		}
	}
	out := Schedule{Weekdays: []api.Weekday{}, Inspections: slices.Clone(content.Inspections)}
	for i := range weekdays {
		if day := weekdays[(i+1)%len(weekdays)]; slices.Contains(content.Weekdays, day) {
			out.Weekdays = append(out.Weekdays, day)
		}
	}
	seen := map[api.InspectionType]bool{}
	for _, i := range out.Inspections {
		switch {
		case !i.InspectionType.Valid():
			return Schedule{}, users.InvalidError(fmt.Sprintf("%q is not an inspection type", string(i.InspectionType)))
		case seen[i.InspectionType]:
			return Schedule{}, users.InvalidError("a schedule can have each inspection type only once")
		case !clockTime.MatchString(i.Deadline):
			return Schedule{}, users.InvalidError("a deadline must be a time from 00:00 to 23:59, such as 08:00")
		case i.GraceMinutes == nil || *i.GraceMinutes < 0 || *i.GraceMinutes > maxGrace:
			return Schedule{}, users.InvalidError("the grace period must be from 0 to 1440 minutes")
		}
		seen[i.InspectionType] = true
	}
	slices.SortFunc(out.Inspections, func(a, b api.ScheduledInspection) int {
		return cmp.Or(cmp.Compare(a.Deadline, b.Deadline), cmp.Compare(a.InspectionType, b.InspectionType))
	})
	return out, nil
}

// audited returns what the audit log keeps of a schedule.
func (s Schedule) audited() any {
	return struct {
		SiteID      *uuid.UUID                `json:"site_id,omitempty"`
		VehicleID   *uuid.UUID                `json:"vehicle_id,omitempty"`
		Weekdays    []api.Weekday             `json:"weekdays"`
		Inspections []api.ScheduledInspection `json:"inspections"`
	}{s.SiteID, s.VehicleID, s.Weekdays, s.Inspections}
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// dayTaken turns the constraint against a second entry for one day into an error for the
// caller.
func dayTaken(err error) error {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		switch pgErr.ConstraintName {
		case "site_holidays_day_key", "unused_days_day_key":
			return ErrDayTaken
		}
	}
	return err
}
