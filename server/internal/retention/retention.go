// SPDX-License-Identifier: AGPL-3.0-or-later

// Package retention removes inspection records that an org no longer wants to keep, and holds
// back those that it must. Which records can go is decided in the database, by
// removable_records.
package retention

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/photos"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors and users.InvalidError are the caller's doing. Every other error is a fault.
var (
	ErrNotConfirmed = errors.New("this lets the daily job remove records; look at how many, and confirm that number")
	ErrNotFound     = errors.New("no such legal hold in this organization")
	ErrReleased     = errors.New("someone has already released this legal hold")
)

// The law asks for three months, and the lowest setting is above that. The database has the same
// limits.
const (
	minMonths = 4
	maxMonths = 600
)

// maxProblems is how many vehicles can fail before a run gives up on an org.
const maxProblems = 20

// Counts says how many records a run removed, or would remove.
type Counts = api.RemovalCounts

func sum(a, b Counts) Counts {
	return Counts{
		Inspections: a.Inspections + b.Inspections, Defects: a.Defects + b.Defects, ReportReviews: a.ReportReviews + b.ReportReviews,
		ExpectedInspections: a.ExpectedInspections + b.ExpectedInspections, Photos: a.Photos + b.Photos,
	}
}

// Setting is how long an org keeps its records.
type Setting struct {
	KeepMonths *int32 // nil keeps everything
	Next       Counts // what a run would remove now, if removal is not paused

	// Not nil while removal is paused after a restore: when the backup was made. Later changes to
	// the setting and the legal holds are lost, so an admin has to look at them first.
	RestoredBackupAt *time.Time
}

// Store changes how long records are kept, and removes them.
type Store struct {
	Pool   *pgxpool.Pool
	Clock  clock.Clock
	Photos photos.Store
}

// Get returns the setting of an org.
func (s Store) Get(ctx context.Context, orgID uuid.UUID) (Setting, error) {
	var found Setting
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := db.New(tx)
		var err error
		if found, err = get(ctx, q, orgID); err != nil {
			return err
		}
		found.Next, err = s.count(ctx, q, orgID, found.KeepMonths)
		return err
	})
	return found, err
}

func get(ctx context.Context, q *db.Queries, orgID uuid.UUID) (Setting, error) {
	row, err := q.GetRetention(ctx, orgID)
	return Setting{KeepMonths: row.KeepMonths, RestoredBackupAt: row.RestoredBackupAt}, err
}

// Preview counts what a run would remove now with another setting.
func (s Store) Preview(ctx context.Context, orgID uuid.UUID, months int) (Counts, error) {
	keep, err := checkMonths(months)
	if err != nil {
		return Counts{}, err
	}
	return s.count(ctx, db.New(s.Pool), orgID, &keep)
}

func (s Store) count(ctx context.Context, q *db.Queries, orgID uuid.UUID, months *int32) (Counts, error) {
	if months == nil {
		return Counts{}, nil
	}
	row, err := q.CountRemovable(ctx, db.CountRemovableParams{OrgID: orgID, Months: months, Moment: s.Clock.Now()})
	return Counts{
		Inspections: row.Inspections, Defects: row.Defects, ReportReviews: row.ReportReviews,
		ExpectedInspections: row.ExpectedInspections, Photos: row.Photos,
	}, err
}

func checkMonths(months int) (int32, error) {
	if months < minMonths || months > maxMonths {
		return 0, users.InvalidError(fmt.Sprintf("records can be kept for %d to %d months", minMonths, maxMonths))
	}
	return int32(months), nil
}

// Save changes the setting of the actor's org. Nil keeps everything. A shorter time than before
// is refused unless the actor confirmed exactly what would go now.
func (s Store) Save(ctx context.Context, actor access.Actor, months *int, confirmed *Counts) (Setting, error) {
	var after Setting
	if months != nil {
		keep, err := checkMonths(*months)
		if err != nil {
			return Setting{}, err
		}
		after.KeepMonths = &keep
	}
	err := s.locked(ctx, actor.OrgID, func(tx pgx.Tx, q *db.Queries) error {
		saved, err := get(ctx, q, actor.OrgID)
		if err != nil {
			return err
		}
		before := saved.KeepMonths
		after.RestoredBackupAt = saved.RestoredBackupAt
		if after.Next, err = s.count(ctx, q, actor.OrgID, after.KeepMonths); err != nil {
			return err
		}
		isShorter := after.KeepMonths != nil && (before == nil || *after.KeepMonths < *before)
		if isShorter && (confirmed == nil || *confirmed != after.Next) {
			return ErrNotConfirmed
		}
		if before == after.KeepMonths || before != nil && after.KeepMonths != nil && *before == *after.KeepMonths {
			return nil
		}
		if err := q.SetKeepMonths(ctx, db.SetKeepMonthsParams{KeepMonths: after.KeepMonths, ID: actor.OrgID}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "retention.changed",
			Target: audit.Target{Kind: "org", ID: actor.OrgID}, At: s.now(),
			Before: auditedSetting{KeepMonths: before}, After: auditedSetting{after.KeepMonths, confirmed},
		})
	})
	return after, err
}

// Resume ends the pause after a restore. The actor has looked at the setting and the legal holds,
// and confirms exactly what would go now. Without a pause, it changes nothing.
func (s Store) Resume(ctx context.Context, actor access.Actor, confirmed Counts) (Setting, error) {
	var after Setting
	err := s.locked(ctx, actor.OrgID, func(tx pgx.Tx, q *db.Queries) error {
		before, err := get(ctx, q, actor.OrgID)
		if err != nil {
			return err
		}
		after.KeepMonths = before.KeepMonths
		if after.Next, err = s.count(ctx, q, actor.OrgID, before.KeepMonths); err != nil {
			return err
		}
		if before.RestoredBackupAt == nil {
			return nil
		}
		if confirmed != after.Next {
			return ErrNotConfirmed
		}
		if err := q.ResumeRemoval(ctx, actor.OrgID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "retention.confirmed",
			Target: audit.Target{Kind: "org", ID: actor.OrgID}, At: s.now(),
			Before: struct {
				RestoredBackupAt time.Time `json:"restored_backup_at"`
			}{before.RestoredBackupAt.UTC()},
			After: auditedSetting{after.KeepMonths, &confirmed},
		})
	})
	return after, err
}

type auditedSetting struct {
	KeepMonths *int32  `json:"keep_months"` // null keeps everything
	Confirmed  *Counts `json:"confirmed,omitempty"`
}

// RemoveExpired removes the expired records of every org. Each vehicle is a transaction of its
// own, so a run that stops halfway leaves nothing half removed, and the next one does the rest. A
// problem with one vehicle or org does not keep it from the others. After a restore, an org keeps
// its records until Resume.
func (s Store) RemoveExpired(ctx context.Context) (Counts, error) {
	var total Counts
	orgIDs, err := db.New(s.Pool).ListOrgIDs(ctx)
	if err != nil {
		return total, err
	}
	var problems []error
	for _, orgID := range orgIDs {
		removed, err := s.removeExpired(ctx, orgID)
		total = sum(total, removed)
		// Always, because an earlier run can have stopped before it got here.
		if err := errors.Join(err, s.Photos.DeleteReleased(ctx, orgID)); err != nil {
			problems = append(problems, fmt.Errorf("org %s: %w", orgID, err))
		}
	}
	return total, errors.Join(problems...)
}

func (s Store) removeExpired(ctx context.Context, orgID uuid.UUID) (Counts, error) {
	var total Counts
	vehicleIDs, err := db.New(s.Pool).ListVehiclesToClean(ctx, db.ListVehiclesToCleanParams{OrgID: orgID, Moment: s.Clock.Now()})
	if err != nil {
		return total, err
	}
	var problems []error
	for _, vehicleID := range vehicleIDs {
		var removed Counts
		// The function reads the setting and the legal holds again under the lock.
		err := s.locked(ctx, orgID, func(tx pgx.Tx, q *db.Queries) error {
			var err error
			removed, err = s.removeOf(ctx, tx, q, orgID, vehicleID)
			return err
		})
		if err != nil {
			problems = append(problems, fmt.Errorf("vehicle %s: %w", vehicleID, err))
			if len(problems) == maxProblems || ctx.Err() != nil {
				break
			}
			continue
		}
		total = sum(total, removed)
	}
	return total, errors.Join(problems...)
}

func (s Store) removeOf(ctx context.Context, tx pgx.Tx, q *db.Queries, orgID, vehicleID uuid.UUID) (Counts, error) {
	setting, err := get(ctx, q, orgID)
	if err != nil {
		return Counts{}, err
	}
	row, err := q.RemoveExpiredRecords(ctx, db.RemoveExpiredRecordsParams{OrgID: orgID, VehicleID: vehicleID, Moment: s.Clock.Now()})
	if err != nil {
		return Counts{}, err
	}
	removed := Counts{
		Inspections: int64(row.Inspections), Defects: int64(row.Defects), ReportReviews: int64(row.ReportReviews),
		ExpectedInspections: int64(row.ExpectedInspections),
	}
	if removed.Photos, err = s.Photos.Release(ctx, q, orgID, row.PhotoIds); err != nil {
		return Counts{}, err
	}
	if removed == (Counts{}) {
		return removed, nil
	}
	return removed, audit.Write(ctx, tx, audit.Entry{
		OrgID: orgID, Actor: audit.System, Action: "vehicle.records_removed",
		Target: audit.Target{Kind: "vehicle", ID: vehicleID}, At: s.now(),
		After: struct {
			KeepMonths *int32 `json:"keep_months"`
			Counts
		}{setting.KeepMonths, removed},
	})
}

// locked runs a change to an org. Records are saved under the same lock, and legal holds placed,
// so neither can happen between looking and removing.
func (s Store) locked(ctx context.Context, orgID uuid.UUID, do func(pgx.Tx, *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, orgID); err != nil {
			return err
		}
		return do(tx, q)
	})
}

// now leaves out what Postgres does not store, so that a time reads the same later.
func (s Store) now() time.Time { return s.Clock.Now().Truncate(time.Microsecond) }

// Args are the arguments of the daily job, which has none.
type Args struct{}

// Kind names the job in the queue.
func (Args) Kind() string { return "remove_expired_records" }

// Worker does the daily job.
type Worker struct {
	river.WorkerDefaults[Args]
	Store  Store
	Logger *slog.Logger
}

// Timeout is long because the first run after a change can have years to remove.
func (Worker) Timeout(*river.Job[Args]) time.Duration { return time.Hour }

// Work removes the expired records of every org.
func (w Worker) Work(ctx context.Context, _ *river.Job[Args]) error {
	removed, err := w.Store.RemoveExpired(ctx)
	if removed != (Counts{}) {
		w.Logger.InfoContext(ctx, "removed expired records", "inspections", removed.Inspections, "defects", removed.Defects,
			"report_reviews", removed.ReportReviews, "expected_inspections", removed.ExpectedInspections, "photos", removed.Photos)
	}
	return err
}
