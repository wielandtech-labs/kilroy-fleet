// SPDX-License-Identifier: AGPL-3.0-or-later

package schedules

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ListHolidays returns up to limit holidays of an org whose ID comes after the given one, of
// one site or of all.
func (s Store) ListHolidays(ctx context.Context, orgID uuid.UUID, siteID *uuid.UUID, after uuid.UUID, limit int32) ([]Holiday, error) {
	rows, err := db.New(s.Pool).ListSiteHolidays(ctx, db.ListSiteHolidaysParams{OrgID: orgID, AfterID: after, SiteID: siteID, MaxRows: limit})
	found := make([]Holiday, len(rows))
	for i, row := range rows {
		found[i] = Holiday(row)
	}
	return found, err
}

// AddHoliday adds a holiday to a site in the actor's org.
func (s Store) AddHoliday(ctx context.Context, actor access.Actor, h Holiday) (Holiday, error) {
	var err error
	if h.Name, err = users.CleanName("name", h.Name); err != nil {
		return Holiday{}, err
	}
	if h.Day.IsZero() {
		return Holiday{}, users.InvalidError("choose a day")
	}
	if h.ID, err = uuid.NewV7(); err != nil {
		return Holiday{}, err
	}
	return h, s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries, now time.Time) (*uuid.UUID, error) {
		if err := dayAhead(ctx, q, actor.OrgID, h.SiteID, nil, h.Day, now); err != nil {
			return nil, err
		}
		err := q.InsertSiteHoliday(ctx, db.InsertSiteHolidayParams{ID: h.ID, OrgID: actor.OrgID, SiteID: h.SiteID, Day: h.Day, Name: h.Name})
		if err != nil {
			return nil, dayTaken(err)
		}
		return nil, s.log(ctx, tx, actor, "site_holiday", "created", h.ID, nil, h.audited())
	})
}

// DeleteHoliday removes a holiday from a site in the actor's org.
func (s Store) DeleteHoliday(ctx context.Context, actor access.Actor, id uuid.UUID) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries, now time.Time) (*uuid.UUID, error) {
		row, err := q.GetSiteHoliday(ctx, db.GetSiteHolidayParams{OrgID: actor.OrgID, ID: id})
		if err != nil {
			return nil, notFound(err)
		}
		if err := dayAhead(ctx, q, actor.OrgID, row.SiteID, nil, row.Day, now); err != nil {
			return nil, err
		}
		if err := q.DeleteSiteHoliday(ctx, db.DeleteSiteHolidayParams{OrgID: actor.OrgID, ID: id}); err != nil {
			return nil, err
		}
		return nil, s.log(ctx, tx, actor, "site_holiday", "deleted", id, Holiday(row).audited(), nil)
	})
}

// ListUnusedDays returns up to limit unused days of an org whose ID comes after the given one,
// of one vehicle or of all.
func (s Store) ListUnusedDays(ctx context.Context, orgID uuid.UUID, vehicleID *uuid.UUID, after uuid.UUID, limit int32) ([]UnusedDay, error) {
	rows, err := db.New(s.Pool).ListUnusedDays(ctx, db.ListUnusedDaysParams{OrgID: orgID, AfterID: after, VehicleID: vehicleID, MaxRows: limit})
	found := make([]UnusedDay, len(rows))
	for i, row := range rows {
		found[i] = UnusedDay(row)
	}
	return found, err
}

// AddUnusedDay marks a vehicle in the actor's org as not used on a day.
func (s Store) AddUnusedDay(ctx context.Context, actor access.Actor, u UnusedDay) (UnusedDay, error) {
	var err error
	if u.Reason, err = users.CleanName("reason", u.Reason); err != nil {
		return UnusedDay{}, err
	}
	if u.Day.IsZero() {
		return UnusedDay{}, users.InvalidError("choose a day")
	}
	if u.ID, err = uuid.NewV7(); err != nil {
		return UnusedDay{}, err
	}
	return u, s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries, now time.Time) (*uuid.UUID, error) {
		if err := vehicleDayAhead(ctx, q, actor.OrgID, u.VehicleID, u.Day, now); err != nil {
			return nil, err
		}
		err := q.InsertUnusedDay(ctx, db.InsertUnusedDayParams{ID: u.ID, OrgID: actor.OrgID, VehicleID: u.VehicleID, Day: u.Day, Reason: u.Reason})
		if err != nil {
			return nil, dayTaken(err)
		}
		return &u.VehicleID, s.log(ctx, tx, actor, "unused_day", "created", u.ID, nil, u.audited())
	})
}

// DeleteUnusedDay takes back that a vehicle in the actor's org is not used on a day.
func (s Store) DeleteUnusedDay(ctx context.Context, actor access.Actor, id uuid.UUID) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries, now time.Time) (*uuid.UUID, error) {
		row, err := q.GetUnusedDay(ctx, db.GetUnusedDayParams{OrgID: actor.OrgID, ID: id})
		if err != nil {
			return nil, notFound(err)
		}
		if err := vehicleDayAhead(ctx, q, actor.OrgID, row.VehicleID, row.Day, now); err != nil {
			return nil, err
		}
		if err := q.DeleteUnusedDay(ctx, db.DeleteUnusedDayParams{OrgID: actor.OrgID, ID: id}); err != nil {
			return nil, err
		}
		return &row.VehicleID, s.log(ctx, tx, actor, "unused_day", "deleted", id, UnusedDay(row).audited(), nil)
	})
}

// dayAhead checks that a day has not started yet, for a whole site or one vehicle there. Rows
// from before a change of time zone have their own, and Refresh leaves those alone once their
// day has started. An entry for such a day would contradict them.
func dayAhead(ctx context.Context, q *db.Queries, orgID, siteID uuid.UUID, vehicleID *uuid.UUID, day, now time.Time) error {
	site, err := q.GetSite(ctx, db.GetSiteParams{OrgID: orgID, ID: siteID})
	if err != nil {
		return notFound(err)
	}
	names, err := q.ListExpectedTimeZones(ctx, db.ListExpectedTimeZonesParams{OrgID: orgID, Day: day, SiteID: siteID, VehicleID: vehicleID})
	if err != nil {
		return err
	}
	for _, name := range append(names, site.TimeZone) {
		zone, err := time.LoadLocation(name)
		if err != nil {
			return err
		}
		if !day.After(dayAt(now, zone)) {
			return ErrDayStarted
		}
	}
	return nil
}

func vehicleDayAhead(ctx context.Context, q *db.Queries, orgID, vehicleID uuid.UUID, day, now time.Time) error {
	vehicle, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: orgID, ID: vehicleID})
	if err != nil {
		return notFound(err)
	}
	return dayAhead(ctx, q, orgID, vehicle.SiteID, &vehicleID, day, now)
}

// audited returns what the audit log keeps of a holiday.
func (h Holiday) audited() any {
	return struct {
		SiteID uuid.UUID `json:"site_id"`
		Day    string    `json:"day"`
		Name   string    `json:"name"`
	}{h.SiteID, h.Day.Format(time.DateOnly), h.Name}
}

// audited returns what the audit log keeps of an unused day.
func (u UnusedDay) audited() any {
	return struct {
		VehicleID uuid.UUID `json:"vehicle_id"`
		Day       string    `json:"day"`
		Reason    string    `json:"reason"`
	}{u.VehicleID, u.Day.Format(time.DateOnly), u.Reason}
}
