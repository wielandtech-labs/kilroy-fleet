// SPDX-License-Identifier: AGPL-3.0-or-later

// Package exports turns inspections into files that a fleet can hand over: a PDF of one
// inspection, or a PDF or CSV file of those of a vehicle, which a job makes.
package exports

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors, inspections.ErrNotFound and users.InvalidError are the caller's doing. Every
// other error is a fault.
var (
	ErrNotFound        = errors.New("no such export in this organization")
	ErrVehicleNotFound = errors.New("there is no vehicle with this ID")
	ErrNotReady        = errors.New("this export has no file, or not yet")
	ErrExpired         = errors.New("the file of this export has been deleted; make a new export")
)

const (
	maxDays = 366
	// keepFile is how long a file can be downloaded, and keepRow how long the server knows that
	// there was one.
	keepFile = 24 * time.Hour
	keepRow  = 30 * 24 * time.Hour
	// giveUp is longer than all tries of a job can take.
	giveUp = 24 * time.Hour
)

// Export is a file about the inspections of a vehicle, or the wish for one.
type Export db.GetExportRow

// New says what to export. Both days are included, as midnight UTC.
type New struct {
	VehicleID uuid.UUID
	Format    api.ExportFormat
	From, To  time.Time
}

// File is what someone downloads.
type File struct {
	Name    string
	Format  api.ExportFormat
	Content []byte
}

// Store makes exports.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// Create asks for an export of a vehicle in the actor's org. A job makes the file.
func (s Store) Create(ctx context.Context, actor access.Actor, n New) (Export, error) {
	switch {
	case !n.Format.Valid():
		return Export{}, users.InvalidError("there is no export format with this name")
	case n.From.Year() < 1970 || n.To.Year() > 2200:
		return Export{}, users.InvalidError("the days must be between the years 1970 and 2200")
	case n.To.Before(n.From):
		return Export{}, users.InvalidError("to_day must not be before from_day")
	case !n.To.Before(n.From.AddDate(0, 0, maxDays)):
		return Export{}, users.InvalidError(fmt.Sprintf("an export can cover up to %d days", maxDays))
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Export{}, err
	}
	now := s.Clock.Now().Truncate(time.Microsecond)
	var created Export
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if _, err := getVehicle(ctx, q, actor.OrgID, n.VehicleID); err != nil {
			return err
		}
		err := q.InsertExport(ctx, db.InsertExportParams{
			ID: id, OrgID: actor.OrgID, VehicleID: n.VehicleID, Format: string(n.Format), FromDay: n.From, ToDay: n.To,
			RequestedBy: actor.UserID, RequestedAt: now,
		})
		if err != nil {
			return err
		}
		err = audit.Write(ctx, tx, audit.Entry{
			OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "export.created",
			Target: audit.Target{Kind: "export", ID: id}, At: now, After: struct {
				VehicleID uuid.UUID `json:"vehicle_id"`
				Format    string    `json:"format"`
				FromDay   string    `json:"from_day"`
				ToDay     string    `json:"to_day"`
			}{n.VehicleID, string(n.Format), n.From.Format(time.DateOnly), n.To.Format(time.DateOnly)},
		})
		if err != nil {
			return err
		}
		if err := events.Enqueue(ctx, tx, Args{OrgID: actor.OrgID, ExportID: id}); err != nil {
			return err
		}
		row, err := q.GetExport(ctx, db.GetExportParams{OrgID: actor.OrgID, ID: id})
		created = Export(row)
		return err
	})
	return created, err
}

// List returns up to limit exports of an org that have not expired, the latest first. It starts
// after the one with the given ID, unless that is zero.
func (s Store) List(ctx context.Context, orgID uuid.UUID, vehicleID *uuid.UUID, after uuid.UUID, limit int32) ([]Export, error) {
	now := s.Clock.Now()
	params := db.ListExportsParams{OrgID: orgID, Now: &now, VehicleID: vehicleID, MaxRows: limit}
	if after != uuid.Nil {
		params.BeforeID = &after
	}
	rows, err := db.New(s.Pool).ListExports(ctx, params)
	found := make([]Export, len(rows))
	for i, row := range rows {
		found[i] = Export(row)
	}
	return found, err
}

// File returns the file of an export until it expires.
func (s Store) File(ctx context.Context, orgID, id uuid.UUID) (File, error) {
	q := db.New(s.Pool)
	row, err := q.GetExport(ctx, db.GetExportParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return File{}, ErrNotFound
	} else if err != nil {
		return File{}, err
	}
	if row.Status != string(api.ExportStatusReady) {
		return File{}, ErrNotReady
	}
	if !row.ExpiresAt.After(s.Clock.Now()) {
		return File{}, ErrExpired
	}
	file, err := q.GetExportFile(ctx, db.GetExportFileParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) { // it expired just now
		return File{}, ErrExpired
	} else if err != nil {
		return File{}, err
	}
	return File{Name: *file.FileName, Format: api.ExportFormat(row.Format), Content: file.Content}, nil
}

// Inspection returns a PDF of one inspection of an org.
func (s Store) Inspection(ctx context.Context, orgID, id uuid.UUID) (File, error) {
	var d document
	err := s.reading(ctx, func(q *db.Queries) error {
		row, err := q.GetInspection(ctx, db.GetInspectionParams{OrgID: orgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return inspections.ErrNotFound
		} else if err != nil {
			return err
		}
		vehicle, err := getVehicle(ctx, q, orgID, row.VehicleID)
		if err != nil {
			return err
		}
		d, err = read(ctx, q, orgID, vehicle, []uuid.UUID{id})
		return err
	})
	if err != nil {
		return File{}, err
	}
	content, err := writePDF(d)
	r := d.Reports[0]
	name := text("file.inspection", "inspection", text("inspection_type."+string(r.InspectionType)), "unit", r.Vehicle.UnitNumber,
		"day", r.CompletedAt.In(r.Zone).Format(time.DateOnly))
	return File{Name: fileName(name, api.ExportFormatPdf), Format: api.ExportFormatPdf, Content: content}, err
}

// span makes the file of an export. It returns how many inspections are in it.
func (s Store) span(ctx context.Context, orgID uuid.UUID, e Export) (File, int, error) {
	var d document
	err := s.reading(ctx, func(q *db.Queries) error {
		vehicle, err := getVehicle(ctx, q, orgID, e.VehicleID)
		if err != nil {
			return err
		}
		ids, err := inspections.SubmittedIDs(ctx, q, orgID, inspections.LogFilter{VehicleID: &e.VehicleID, FromDay: &e.FromDay, ToDay: &e.ToDay})
		if err != nil {
			return err
		}
		d, err = read(ctx, q, orgID, vehicle, ids)
		d.Span = &span{From: e.FromDay, To: e.ToDay, Vehicle: d.history.at(vehicle.ID, e.ToDay.AddDate(0, 0, 1))}
		return err
	})
	if err != nil {
		return File{}, 0, err
	}
	file := File{Format: api.ExportFormat(e.Format)}
	file.Name = fileName(text("file.span", "unit", d.Span.Vehicle.UnitNumber,
		"from", e.FromDay.Format(time.DateOnly), "to", e.ToDay.Format(time.DateOnly)), file.Format)
	if file.Format == api.ExportFormatCsv {
		file.Content, err = writeCSV(d)
	} else {
		file.Content, err = writePDF(d)
	}
	return file, len(d.Reports), err
}

// reading runs queries that all see the same moment.
func (s Store) reading(ctx context.Context, do func(*db.Queries) error) error {
	return pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return do(db.New(tx))
	})
}

// fileName leaves out what some systems do not allow in the name of a file.
func fileName(name string, format api.ExportFormat) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '-'
		}
		return r
	}, name) + "." + string(format)
}

// Args are the arguments of the job that makes a file.
type Args struct {
	OrgID    uuid.UUID `json:"org_id"`
	ExportID uuid.UUID `json:"export_id"`
}

// Kind names the job in the queue.
func (Args) Kind() string { return "make_export" }

// InsertOpts limits the tries.
func (Args) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 3} }

// Worker makes the files.
type Worker struct {
	river.WorkerDefaults[Args]
	Store Store
}

// Timeout allows for a year of inspections on a slow server.
func (Worker) Timeout(*river.Job[Args]) time.Duration { return 10 * time.Minute }

// Work makes a file unless that is done. After the last try, the export has failed.
func (w Worker) Work(ctx context.Context, job *river.Job[Args]) error {
	orgID, id := job.Args.OrgID, job.Args.ExportID
	q := db.New(w.Store.Pool)
	row, err := q.GetExport(ctx, db.GetExportParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && row.Status != string(api.ExportStatusPending) {
		return nil
	}
	if err == nil {
		err = w.make(ctx, orgID, Export(row))
	}
	if err != nil && job.Attempt >= job.MaxAttempts {
		expires := w.Store.Clock.Now().Add(keepFile)
		// The result counts even if the server is about to stop.
		failed := q.FailExport(context.WithoutCancel(ctx), db.FailExportParams{ExpiresAt: &expires, OrgID: orgID, ID: id})
		return errors.Join(err, failed)
	}
	return err
}

func (w Worker) make(ctx context.Context, orgID uuid.UUID, e Export) error {
	file, count, err := w.Store.span(ctx, orgID, e)
	if err != nil {
		return err
	}
	expires := w.Store.Clock.Now().Add(keepFile)
	return db.New(w.Store.Pool).FinishExport(ctx, db.FinishExportParams{
		Content: file.Content, FileName: &file.Name, Inspections: new(int32(count)), //nolint:gosec // a year has far fewer
		ExpiresAt: &expires, OrgID: orgID, ID: e.ID,
	})
}

// CleanArgs are the arguments of the job that deletes expired files, which has none.
type CleanArgs struct{}

// Kind names the job in the queue.
func (CleanArgs) Kind() string { return "remove_expired_exports" }

// InsertOpts turns retries off, because the next run does the same work.
func (CleanArgs) InsertOpts() river.InsertOpts { return river.InsertOpts{MaxAttempts: 1} }

// Cleaner deletes expired files.
type Cleaner struct {
	river.WorkerDefaults[CleanArgs]
	Store  Store
	Logger *slog.Logger
}

// Work deletes the expired files of every org.
func (c Cleaner) Work(ctx context.Context, _ *river.Job[CleanArgs]) error {
	q, now := db.New(c.Store.Pool), c.Store.Clock.Now()
	count, err := q.RemoveExpiredFiles(ctx, &now)
	if err != nil {
		return err
	}
	if count > 0 {
		c.Logger.InfoContext(ctx, "removed expired exports", "count", count)
	}
	expires, old := now.Add(keepFile), now.Add(-keepRow)
	if err := q.FailLostExports(ctx, db.FailLostExportsParams{ExpiresAt: &expires, Before: now.Add(-giveUp)}); err != nil {
		return err
	}
	return q.DeleteOldExports(ctx, &old)
}
