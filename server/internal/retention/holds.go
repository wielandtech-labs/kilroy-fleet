// SPDX-License-Identifier: AGPL-3.0-or-later

package retention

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

// Scope says which records a legal hold covers. At least one field is set, and nil sets no
// limit.
type Scope struct {
	VehicleID      *uuid.UUID
	FromDay, ToDay *time.Time // both included
}

// LegalHold keeps records whatever the setting is.
type LegalHold struct {
	ID uuid.UUID
	Scope
	Reason   string
	PlacedBy uuid.UUID
	PlacedAt time.Time

	// Nil until someone releases it.
	ReleasedBy    *uuid.UUID
	ReleasedAt    *time.Time
	ReleaseReason *string
}

func legalHold(row db.GetLegalHoldRow) LegalHold {
	return LegalHold{
		ID: row.ID, Scope: Scope{row.VehicleID, row.FromDay, row.ToDay}, Reason: row.Reason, PlacedBy: row.PlacedBy, PlacedAt: row.PlacedAt,
		ReleasedBy: row.ReleasedBy, ReleasedAt: row.ReleasedAt, ReleaseReason: row.ReleaseReason,
	}
}

// ListHolds returns up to limit legal holds of an org, the latest first. They were placed before
// the given one, unless that is nil.
func (s Store) ListHolds(ctx context.Context, orgID uuid.UUID, before *uuid.UUID, limit int32) ([]LegalHold, error) {
	rows, err := db.New(s.Pool).ListLegalHolds(ctx, db.ListLegalHoldsParams{OrgID: orgID, BeforeID: before, MaxRows: limit})
	found := make([]LegalHold, len(rows))
	for i, row := range rows {
		found[i] = legalHold(db.GetLegalHoldRow(row))
	}
	return found, err
}

// PlaceHold keeps records of the actor's org from being removed.
func (s Store) PlaceHold(ctx context.Context, actor access.Actor, scope Scope, reason string) (LegalHold, error) {
	reason, err := users.CleanText("reason", reason)
	if err != nil {
		return LegalHold{}, err
	}
	if scope == (Scope{}) {
		return LegalHold{}, users.InvalidError("a legal hold needs a vehicle, a first day or a last day")
	}
	if scope.FromDay != nil && scope.ToDay != nil && scope.ToDay.Before(*scope.FromDay) {
		return LegalHold{}, users.InvalidError("the last day is before the first")
	}
	id, err := uuid.NewV7()
	if err != nil {
		return LegalHold{}, err
	}
	placed := LegalHold{ID: id, Scope: scope, Reason: reason, PlacedBy: actor.UserID, PlacedAt: s.now()}
	return placed, s.locked(ctx, actor.OrgID, func(tx pgx.Tx, q *db.Queries) error {
		if scope.VehicleID != nil {
			_, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: actor.OrgID, ID: *scope.VehicleID})
			if errors.Is(err, pgx.ErrNoRows) {
				return users.InvalidError("there is no vehicle with this ID")
			} else if err != nil {
				return err
			}
		}
		err := q.InsertLegalHold(ctx, db.InsertLegalHoldParams{
			ID: id, OrgID: actor.OrgID, VehicleID: scope.VehicleID, FromDay: scope.FromDay, ToDay: scope.ToDay,
			Reason: reason, PlacedBy: placed.PlacedBy, PlacedAt: placed.PlacedAt,
		})
		if err != nil {
			return err
		}
		return logHold(ctx, tx, actor, "placed", placed, reason, placed.PlacedAt)
	})
}

// ReleaseHold ends a legal hold of the actor's org.
func (s Store) ReleaseHold(ctx context.Context, actor access.Actor, id uuid.UUID, reason string) (LegalHold, error) {
	reason, err := users.CleanText("reason", reason)
	if err != nil {
		return LegalHold{}, err
	}
	var released LegalHold
	err = s.locked(ctx, actor.OrgID, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.GetLegalHold(ctx, db.GetLegalHoldParams{OrgID: actor.OrgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if row.ReleasedAt != nil {
			return ErrReleased
		}
		now := s.now()
		released = legalHold(row)
		released.ReleasedBy, released.ReleasedAt, released.ReleaseReason = &actor.UserID, &now, &reason
		err = q.ReleaseLegalHold(ctx, db.ReleaseLegalHoldParams{
			ReleasedBy: &actor.UserID, ReleasedAt: &now, ReleaseReason: &reason, OrgID: actor.OrgID, ID: id,
		})
		if err != nil {
			return err
		}
		return logHold(ctx, tx, actor, "released", released, reason, now)
	})
	return released, err
}

func logHold(ctx context.Context, tx pgx.Tx, actor access.Actor, verb string, h LegalHold, reason string, at time.Time) error {
	day := func(d *time.Time) *string {
		if d == nil {
			return nil
		}
		return new(d.Format(time.DateOnly))
	}
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: actor.OrgID, Actor: audit.User(actor.UserID), Action: "legal_hold." + verb,
		Target: audit.Target{Kind: "legal_hold", ID: h.ID}, At: at,
		After: struct {
			VehicleID *uuid.UUID `json:"vehicle_id,omitempty"`
			FromDay   *string    `json:"from_day,omitempty"`
			ToDay     *string    `json:"to_day,omitempty"`
			Reason    string     `json:"reason"`
		}{h.VehicleID, day(h.FromDay), day(h.ToDay), reason},
	})
}
