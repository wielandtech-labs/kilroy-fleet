// SPDX-License-Identifier: AGPL-3.0-or-later

package schedules

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// Expected is an inspection that a schedule asks for.
type Expected struct {
	ID, VehicleID, SiteID uuid.UUID
	InspectionType        string
	Day                   time.Time
	TimeZone              string
	DeadlineAt            time.Time
	GraceEndsAt           time.Time
	Status                string

	// The matching inspection that was completed first, or nil.
	InspectionID            *uuid.UUID
	CompletedAt, ReceivedAt *time.Time
}

// Change is one change of status, with its cause.
type Change struct {
	Number                int32 // from 1
	FromStatus, ToStatus  string
	Cause                 string
	InspectionID, ActorID *uuid.UUID
	Reason                *string
	ChangedAt             time.Time
}

// ExpectedFilter limits a list. Nil lets everything through.
type ExpectedFilter struct {
	Day               *time.Time
	SiteID, VehicleID *uuid.UUID
	Status            *api.ExpectedStatus
}

// Completed is a submitted inspection.
type Completed struct {
	InspectionID, VehicleID uuid.UUID
	InspectionType          string
	At                      time.Time // when it was completed, not when it arrived
}

// Match gives a new inspection to the row that expects it, if there is one. Of several
// inspections, the one completed first counts, in whatever order they arrive. The others are
// extra, and change nothing. The caller's transaction must hold the lock on the org.
func Match(ctx context.Context, q *db.Queries, orgID uuid.UUID, c Completed, now time.Time) error {
	// Each row has its own time zone, and none is a whole day from UTC.
	utcDay := dayAt(c.At, time.UTC)
	rows, err := q.ListExpectedToMatch(ctx, db.ListExpectedToMatchParams{
		OrgID: orgID, VehicleID: c.VehicleID, InspectionType: c.InspectionType, FromDay: utcDay.Add(-day), ToDay: utcDay.Add(day),
	})
	if err != nil {
		return err
	}
	for _, row := range rows {
		zone, err := time.LoadLocation(row.TimeZone)
		if err != nil {
			return err
		}
		if !row.Day.Equal(dayAt(c.At, zone)) {
			continue
		}
		// The days of two rows can overlap after a change of time zone. An inspection still
		// counts only once, for the earlier day.
		if row.CompletedAt != nil && !c.At.Before(*row.CompletedAt) {
			return nil
		}
		status := row.Status
		if status != string(api.ExpectedStatusExcused) { // which only a manager undoes
			status = statusAt(row.DeadlineAt, time.Time{}, &c.At, now)
		}
		err = q.MatchExpectedInspection(ctx, db.MatchExpectedInspectionParams{Status: status, InspectionID: c.InspectionID, OrgID: orgID, ID: row.ID})
		if err != nil {
			return err
		}
		if status == row.Status {
			return nil
		}
		return q.InsertExpectedInspectionChange(ctx, db.InsertExpectedInspectionChangeParams{
			OrgID: orgID, ExpectedInspectionID: row.ID, FromStatus: row.Status, ToStatus: status,
			Cause: string(api.ExpectedChangeCauseInspection), InspectionID: &c.InspectionID, ChangedAt: now,
		})
	}
	return nil
}

// statusAt returns the status of a row that is not excused. The end of the grace period only
// matters without an inspection.
func statusAt(deadline, graceEnds time.Time, completedAt *time.Time, now time.Time) string {
	status := api.ExpectedStatusDue
	switch {
	case completedAt != nil && !completedAt.After(deadline):
		status = api.ExpectedStatusDone
	case completedAt != nil:
		status = api.ExpectedStatusLate
	case !now.Before(graceEnds):
		status = api.ExpectedStatusMissed
	}
	return string(status)
}

// MissedArgs are the arguments of the job that finds missed inspections, which has none.
type MissedArgs struct{}

// Kind names the job in the queue.
func (MissedArgs) Kind() string { return "missed_inspections" }

// InsertOpts turns retries off, because the next run does the same work.
func (MissedArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 1} }

// MissedWorker does the job that finds missed inspections.
type MissedWorker struct {
	river.WorkerDefaults[MissedArgs]
	Store  Store
	Logger *slog.Logger
}

// Work marks the missed inspections of every org.
func (w MissedWorker) Work(ctx context.Context, _ *river.Job[MissedArgs]) error {
	count, err := w.Store.MarkMissed(ctx)
	if count > 0 {
		w.Logger.InfoContext(ctx, "inspections were missed", "count", count)
	}
	return err
}

// MarkMissed marks each row that is still due at the end of its grace period as missed, and
// returns how many there were. It skips an org that is busy, because the next run comes soon and
// the other orgs should not wait.
func (s Store) MarkMissed(ctx context.Context) (int64, error) {
	var total int64
	err := s.eachOrg(ctx, func(tx pgx.Tx, orgID uuid.UUID) error {
		q := db.New(tx)
		if locked, err := q.TryLockOrg(ctx, orgID); err != nil || locked == 0 {
			return err
		}
		now := s.Clock.Now()
		count, err := q.MarkMissedInspections(ctx, db.MarkMissedInspectionsParams{OrgID: orgID, Now: now})
		if err != nil {
			return err
		}
		total += count
		return announceMissed(ctx, tx, q, orgID, now)
	})
	return total, err
}

// announceMissed writes one event for each site and deadline at which inspections were missed,
// once the site has no more to wait for. If all of them arrived in the meantime, there is
// nothing to tell.
func announceMissed(ctx context.Context, tx pgx.Tx, q *db.Queries, orgID uuid.UUID, now time.Time) error {
	deadlines, err := q.ListDeadlinesToAnnounce(ctx, orgID)
	if err != nil {
		return err
	}
	for _, d := range deadlines {
		rows, err := q.ListMissedAtDeadline(ctx, db.ListMissedAtDeadlineParams{OrgID: orgID, SiteID: d.SiteID, DeadlineAt: d.DeadlineAt})
		if err != nil {
			return err
		}
		if len(rows) > 0 {
			missed := events.MissedInspection{DeadlineAt: d.DeadlineAt.UTC(), Inspections: make([]events.Missed, len(rows))}
			for i, row := range rows {
				missed.Inspections[i] = events.Missed{
					ExpectedInspectionID: row.ID, Vehicle: events.Vehicle{ID: row.VehicleID, UnitNumber: row.UnitNumber},
					InspectionType: api.InspectionType(row.InspectionType), Day: row.Day.Format(time.DateOnly),
				}
			}
			if err := events.WriteMissed(ctx, tx, orgID, events.Site{ID: d.SiteID, Name: d.SiteName, TimeZone: d.TimeZone}, now, missed); err != nil {
				return err
			}
		}
		if err := q.MarkDeadlineAnnounced(ctx, db.MarkDeadlineAnnouncedParams{OrgID: orgID, SiteID: d.SiteID, DeadlineAt: d.DeadlineAt}); err != nil {
			return err
		}
	}
	return nil
}

// ListExpected returns up to limit expected inspections of an org whose ID comes after the
// given one.
func (s Store) ListExpected(ctx context.Context, orgID uuid.UUID, f ExpectedFilter, after uuid.UUID, limit int32) ([]Expected, error) {
	rows, err := db.New(s.Pool).ListExpectedInspections(ctx, db.ListExpectedInspectionsParams{
		OrgID: orgID, AfterID: after, Day: f.Day, SiteID: f.SiteID, VehicleID: f.VehicleID, Status: (*string)(f.Status), MaxRows: limit,
	})
	found := make([]Expected, len(rows))
	for i, row := range rows {
		found[i] = Expected(row)
	}
	return found, err
}

// GetExpected returns one expected inspection of an org, and every change of its status.
func (s Store) GetExpected(ctx context.Context, orgID, id uuid.UUID) (Expected, []Change, error) {
	var found Expected
	var changes []Change
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		found, changes, err = getExpected(ctx, db.New(tx), orgID, id)
		return err
	})
	return found, changes, err
}

func getExpected(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Expected, []Change, error) {
	row, err := q.GetExpectedInspection(ctx, db.GetExpectedInspectionParams{OrgID: orgID, ID: id})
	if err != nil {
		return Expected{}, nil, notFound(err)
	}
	rows, err := q.ListExpectedInspectionChanges(ctx, db.ListExpectedInspectionChangesParams{OrgID: orgID, ExpectedInspectionID: id})
	changes := make([]Change, len(rows))
	for i, change := range rows {
		changes[i] = Change(change)
	}
	return Expected(row), changes, err
}

// Excuse lets a vehicle in the actor's org off an inspection, whether its day is over or still
// ahead. The row stays excused even if an inspection arrives later.
func (s Store) Excuse(ctx context.Context, actor access.Actor, id uuid.UUID, reason string) (Expected, []Change, error) {
	reason, err := users.CleanName("reason", reason)
	if err != nil {
		return Expected{}, nil, err
	}
	var after Expected
	var changes []Change
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries, now time.Time) (*uuid.UUID, error) {
		before, _, err := getExpected(ctx, q, actor.OrgID, id)
		if err != nil {
			return nil, err
		}
		switch api.ExpectedStatus(before.Status) {
		case api.ExpectedStatusDone:
			return nil, ErrDone
		case api.ExpectedStatusExcused:
			return nil, ErrExcused
		}
		err = s.setStatus(ctx, tx, actor, before, db.InsertExpectedInspectionChangeParams{
			ToStatus: string(api.ExpectedStatusExcused), Cause: string(api.ExpectedChangeCauseExcused), Reason: &reason, ChangedAt: now,
		})
		if err != nil {
			return nil, err
		}
		after, changes, err = getExpected(ctx, q, actor.OrgID, id)
		return &before.VehicleID, err
	})
	return after, changes, err
}

// UndoExcuse gives an excused row of the actor's org the status that it would have without the
// excuse. One of a day ahead follows the schedule again, which may no longer ask for it. That is
// not known once the day has started, so an excuse given ahead of the day then stays.
func (s Store) UndoExcuse(ctx context.Context, actor access.Actor, id uuid.UUID) error {
	return s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries, now time.Time) (*uuid.UUID, error) {
		before, changes, err := getExpected(ctx, q, actor.OrgID, id)
		if err != nil {
			return nil, err
		}
		if before.Status != string(api.ExpectedStatusExcused) || len(changes) == 0 {
			return nil, ErrNotExcused
		}
		excusedAt := changes[len(changes)-1].ChangedAt
		err = vehicleDayAhead(ctx, q, actor.OrgID, before.VehicleID, before.Day, excusedAt)
		if err == nil { // the day was still ahead
			err = vehicleDayAhead(ctx, q, actor.OrgID, before.VehicleID, before.Day, now)
			if err != nil {
				return nil, err
			}
		} else if !errors.Is(err, ErrDayStarted) {
			return nil, err
		}
		return &before.VehicleID, s.setStatus(ctx, tx, actor, before, db.InsertExpectedInspectionChangeParams{
			ToStatus: statusAt(before.DeadlineAt, before.GraceEndsAt, before.CompletedAt, now),
			Cause:    string(api.ExpectedChangeCauseExcuseUndone), ChangedAt: now,
		})
	})
}

// setStatus saves a change that the actor makes, and its audit entry.
func (s Store) setStatus(ctx context.Context, tx pgx.Tx, actor access.Actor, e Expected, c db.InsertExpectedInspectionChangeParams) error {
	q := db.New(tx)
	if err := q.SetExpectedStatus(ctx, db.SetExpectedStatusParams{Status: c.ToStatus, OrgID: actor.OrgID, ID: e.ID}); err != nil {
		return err
	}
	c.OrgID, c.ExpectedInspectionID, c.FromStatus, c.ActorID = actor.OrgID, e.ID, e.Status, &actor.UserID
	if err := q.InsertExpectedInspectionChange(ctx, c); err != nil {
		return err
	}
	// The entry says what it was about, because one of a day ahead can be deleted later.
	audited := func(status string, reason *string) any {
		return struct {
			VehicleID      uuid.UUID `json:"vehicle_id"`
			Day            string    `json:"day"`
			InspectionType string    `json:"inspection_type"`
			Status         string    `json:"status"`
			Reason         *string   `json:"reason,omitempty"`
		}{e.VehicleID, e.Day.Format(time.DateOnly), e.InspectionType, status, reason}
	}
	return s.log(ctx, tx, actor, "expected_inspection", c.Cause, e.ID, audited(e.Status, nil), audited(c.ToStatus, c.Reason))
}
