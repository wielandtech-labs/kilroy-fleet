// SPDX-License-Identifier: AGPL-3.0-or-later

package inspections

import (
	"context"
	"errors"
	"math"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// LogEntry is a submitted inspection, or an expected one that was missed.
type LogEntry struct {
	ID, VehicleID uuid.UUID
	SiteID        uuid.UUID // where the vehicle is now
	Type          string
	At            time.Time // when it was completed, or should have been
	TimeZone      string
	Result        api.InspectionResult
	Late          bool             // it counts for an expected inspection that is late
	DriverID      *uuid.UUID       // nil if it was missed
	Level         *api.ScanVerdict // nil if it was missed or needed no scans
}

// LogFilter limits a log. Nil lets everything through.
type LogFilter struct {
	SiteID, VehicleID, DriverID *uuid.UUID
	FromDay, ToDay              *time.Time // both included, as midnight UTC
	InspectionType              *api.InspectionType
	Result                      *api.InspectionResult
	Level                       *api.ScanVerdict
	OnlyLate                    bool
}

// Log returns up to limit submitted and missed inspections of an org, the latest first. It
// starts after the entry with the given ID, unless that is zero.
func (s Store) Log(ctx context.Context, orgID uuid.UUID, f LogFilter, after uuid.UUID, limit int32) ([]LogEntry, error) {
	var found []LogEntry
	// Both queries must see the same moment, or an inspection that arrives in between could be
	// there twice.
	err := pgx.BeginTxFunc(ctx, s.Pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		q := db.New(tx)
		var before *time.Time
		if after != uuid.Nil {
			at, err := loggedAt(ctx, q, orgID, after)
			if err != nil {
				return err
			}
			before = &at
		}
		if f.Result == nil || *f.Result != api.InspectionResultMissed {
			entries, err := submitted(ctx, q, orgID, f, before, after, limit)
			if err != nil {
				return err
			}
			found = entries
		}
		// A missed inspection has neither a driver nor a level, and is not late.
		if (f.Result == nil || *f.Result == api.InspectionResultMissed) && f.DriverID == nil && f.Level == nil && !f.OnlyLate {
			entries, err := missed(ctx, q, orgID, f, before, after, limit)
			if err != nil {
				return err
			}
			found = append(found, entries...)
		}
		return nil
	})
	slices.SortFunc(found, func(a, b LogEntry) int {
		if c := b.At.Compare(a.At); c != 0 {
			return c
		}
		return slices.Compare(b.ID[:], a.ID[:]) // as Postgres does
	})
	return found[:min(len(found), int(limit))], err
}

// SubmittedIDs returns the inspections in a log, the first one first, for a caller with its own
// transaction.
func SubmittedIDs(ctx context.Context, q *db.Queries, orgID uuid.UUID, f LogFilter) ([]uuid.UUID, error) {
	entries, err := submitted(ctx, q, orgID, f, nil, uuid.Nil, math.MaxInt32)
	ids := make([]uuid.UUID, len(entries))
	for i, e := range entries {
		ids[len(ids)-1-i] = e.ID
	}
	return ids, err
}

// loggedAt returns the time of an entry. An inspection that was missed when the client read the
// page before may have arrived since, but keeps its place.
func loggedAt(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (time.Time, error) {
	inspection, err := q.GetInspection(ctx, db.GetInspectionParams{OrgID: orgID, ID: id})
	if !errors.Is(err, pgx.ErrNoRows) {
		return inspection.CompletedAt, err
	}
	expected, err := q.GetExpectedInspection(ctx, db.GetExpectedInspectionParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, users.InvalidError("the cursor does not belong to this list; start again from the first page")
	}
	return expected.DeadlineAt, err
}

func submitted(ctx context.Context, q *db.Queries, orgID uuid.UUID, f LogFilter, before *time.Time, beforeID uuid.UUID, limit int32) ([]LogEntry, error) {
	params := db.ListInspectionLogParams{
		OrgID: orgID, SiteID: f.SiteID, VehicleID: f.VehicleID, DriverID: f.DriverID, FromDay: f.FromDay, ToDay: f.ToDay,
		InspectionType: (*string)(f.InspectionType), Result: (*string)(f.Result), Level: (*string)(f.Level), OnlyLate: f.OnlyLate,
		BeforeTime: before, BeforeID: &beforeID, MaxRows: limit,
	}
	// No time zone is a whole day from UTC.
	if f.FromDay != nil {
		params.FromTime = new(f.FromDay.AddDate(0, 0, -1))
	}
	if f.ToDay != nil {
		params.ToTime = new(f.ToDay.AddDate(0, 0, 2))
	}
	rows, err := q.ListInspectionLog(ctx, params)
	entries := make([]LogEntry, len(rows))
	for i, row := range rows {
		entries[i] = LogEntry{
			ID: row.ID, VehicleID: row.VehicleID, SiteID: row.SiteID, Type: row.InspectionType, At: row.CompletedAt,
			TimeZone: row.TimeZone, Result: api.InspectionResult(row.Result), DriverID: &row.DriverID, Late: row.Late,
		}
		if row.Level != "" {
			entries[i].Level = new(api.ScanVerdict(row.Level))
		}
	}
	return entries, err
}

func missed(ctx context.Context, q *db.Queries, orgID uuid.UUID, f LogFilter, before *time.Time, beforeID uuid.UUID, limit int32) ([]LogEntry, error) {
	rows, err := q.ListMissedInspections(ctx, db.ListMissedInspectionsParams{
		OrgID: orgID, SiteID: f.SiteID, VehicleID: f.VehicleID, InspectionType: (*string)(f.InspectionType),
		FromDay: f.FromDay, ToDay: f.ToDay, BeforeTime: before, BeforeID: &beforeID, MaxRows: limit,
	})
	entries := make([]LogEntry, len(rows))
	for i, row := range rows {
		entries[i] = LogEntry{
			ID: row.ID, VehicleID: row.VehicleID, SiteID: row.SiteID, Type: row.InspectionType, At: row.DeadlineAt,
			TimeZone: row.TimeZone, Result: api.InspectionResultMissed,
		}
	}
	return entries, err
}
