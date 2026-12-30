// SPDX-License-Identifier: AGPL-3.0-or-later

package tags

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// ErrTaskNotFound is the caller's doing.
var ErrTaskNotFound = errors.New("no such tag repair task in this organization")

// RepairTask is an open task to repair or replace the tag of a zone.
type RepairTask struct {
	ID              uuid.UUID
	Place           Place
	ZoneName        string
	Reports         int64
	FirstReportedAt time.Time
	LastReportedAt  time.Time
	LastReason      string
	LastInspection  uuid.UUID
	PhotoIDs        []uuid.UUID // of the latest report that has any
}

// Report is a scan in which a driver said that the tag of a zone is missing or unreadable.
type Report struct {
	ScanID uuid.UUID
	Place  Place
	At     time.Time // corrected for the phone's clock
}

// AddReport adds a report to the task of its zone, or opens one. A phone can send it long
// after it was made, so it goes to the task that was open then. If the zone got another tag
// since, without a task, there is nothing left to repair. The caller holds the org's lock.
func AddReport(ctx context.Context, q *db.Queries, orgID uuid.UUID, r Report) error {
	fixedAt, err := q.ZoneTaggedAfter(ctx, db.ZoneTaggedAfterParams{OrgID: orgID, VehicleID: r.Place.VehicleID, ZoneID: r.Place.ZoneID, After: r.At})
	isFixed := !errors.Is(err, pgx.ErrNoRows)
	if err != nil && isFixed {
		return err
	}
	task, err := q.TagRepairTaskAfter(ctx, db.TagRepairTaskAfterParams{OrgID: orgID, VehicleID: r.Place.VehicleID, ZoneID: r.Place.ZoneID, After: &r.At})
	isNew := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !isNew {
		return err
	}
	// Assigning a tag closes the task at the same moment.
	if isFixed && (isNew || task.ClosedAt == nil || task.ClosedAt.After(fixedAt)) {
		return nil
	}
	if isNew {
		if task.ID, err = uuid.NewV7(); err != nil {
			return err
		}
		err = q.InsertTagRepairTask(ctx, db.InsertTagRepairTaskParams{ID: task.ID, OrgID: orgID, VehicleID: r.Place.VehicleID, ZoneID: r.Place.ZoneID})
		if err != nil {
			return err
		}
	}
	return q.InsertTagReport(ctx, db.InsertTagReportParams{OrgID: orgID, ScanID: r.ScanID, TaskID: task.ID, ReportedAt: r.At})
}

// ListRepairTasks returns up to limit open tasks of an org whose ID comes after the given one.
// It leaves out retired vehicles, which cannot get a tag.
func (s Store) ListRepairTasks(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]RepairTask, error) {
	var found []RepairTask
	err := s.read(ctx, func(q *db.Queries) error {
		rows, err := q.ListTagRepairTasks(ctx, db.ListTagRepairTasksParams{OrgID: orgID, AfterID: after, MaxRows: limit})
		if err != nil {
			return err
		}
		zoneIDs := make([]uuid.UUID, len(rows))
		for i, row := range rows {
			zoneIDs[i] = row.ZoneID
		}
		names, err := zoneNames(ctx, q, orgID, zoneIDs)
		found = make([]RepairTask, len(rows))
		for i, row := range rows {
			found[i] = RepairTask{
				ID: row.ID, Place: Place{row.VehicleID, row.ZoneID}, ZoneName: names[row.ZoneID], Reports: row.Reports,
				FirstReportedAt: row.FirstReportedAt, LastReportedAt: row.LastReportedAt, LastReason: row.LastReason,
				LastInspection: row.LastInspectionID, PhotoIDs: row.PhotoIds,
			}
		}
		return err
	})
	return found, err
}

// CloseRepairTask closes a task by hand. It does nothing if the task is closed already.
func (s Store) CloseRepairTask(ctx context.Context, actor access.Actor, id uuid.UUID, reason string) error {
	reason, err := users.CleanName("reason", reason)
	if err != nil {
		return err
	}
	return s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		task, err := q.GetTagRepairTask(ctx, db.GetTagRepairTaskParams{OrgID: actor.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTaskNotFound
		} else if err != nil || task.ClosedAt != nil {
			return err
		}
		return closeRepairTask(ctx, tx, q, actor, id, closing{Place: Place{task.VehicleID, task.ZoneID}, Reason: &reason}, s.now())
	})
}

// closeRepaired closes the task of a zone that just got a tag, if it has one.
func closeRepaired(ctx context.Context, tx pgx.Tx, q *db.Queries, actor access.Actor, p Place, tagID uuid.UUID, at time.Time) error {
	open, err := q.OpenTagRepairTask(ctx, db.OpenTagRepairTaskParams{OrgID: actor.OrgID, VehicleID: p.VehicleID, ZoneID: p.ZoneID})
	if err != nil {
		return err
	}
	for _, id := range open { // at most one
		if err := closeRepairTask(ctx, tx, q, actor, id, closing{Place: p, NewTagID: &tagID}, at); err != nil {
			return err
		}
	}
	return nil
}

// closing is why a task was closed, as the audit log keeps it: a new tag, or a reason.
type closing struct {
	Place
	NewTagID *uuid.UUID `json:"new_tag_id,omitempty"`
	Reason   *string    `json:"reason,omitempty"`
}

func closeRepairTask(ctx context.Context, tx pgx.Tx, q *db.Queries, actor access.Actor, id uuid.UUID, c closing, at time.Time) error {
	err := q.CloseTagRepairTask(ctx, db.CloseTagRepairTaskParams{
		ClosedAt: &at, ClosedBy: &actor.UserID, NewTagID: c.NewTagID, ClosedReason: c.Reason, OrgID: actor.OrgID, ID: id,
	})
	if err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "tag_repair_task.closed",
		Target: audit.Target{Kind: "tag_repair_task", ID: id}, At: at, After: c,
	})
}
