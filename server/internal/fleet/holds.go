// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/events"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// Condition says whether a vehicle can be used. The database calculates it from the vehicle's
// defects and holds each time it is read.
type Condition struct {
	VehicleStatus api.VehicleStatus
	Hold          *Hold // nil if there is none now
}

// Hold is a manager's decision that a vehicle must not be operated.
type Hold struct {
	ID       uuid.UUID
	Reason   string
	PlacedBy uuid.UUID
	PlacedAt time.Time
	Release  *Release // nil while it holds
}

// Release is the end of a hold.
type Release struct {
	By     uuid.UUID
	At     time.Time
	Reason string
}

func condition(row db.GetVehicleRow) Condition {
	c := Condition{VehicleStatus: api.VehicleStatus(row.VehicleStatus)}
	if row.HoldID != nil {
		c.Hold = &Hold{ID: *row.HoldID, Reason: *row.Reason, PlacedBy: *row.PlacedBy, PlacedAt: *row.PlacedAt}
	}
	return c
}

func hold(row db.GetVehicleHoldRow) Hold {
	h := Hold{ID: row.ID, Reason: row.Reason, PlacedBy: row.PlacedBy, PlacedAt: row.PlacedAt}
	if row.ReleasedAt != nil {
		h.Release = &Release{By: *row.ReleasedBy, At: *row.ReleasedAt, Reason: *row.ReleaseReason}
	}
	return h
}

// ListHolds returns up to limit holds of a vehicle, the latest first. They were placed before
// the given one, unless that is nil.
func (s Store) ListHolds(ctx context.Context, orgID, vehicleID uuid.UUID, before *uuid.UUID, limit int32) ([]Hold, error) {
	q := db.New(s.Pool)
	if _, err := getVehicle(ctx, q, orgID, vehicleID); err != nil {
		return nil, err
	}
	rows, err := q.ListVehicleHolds(ctx, db.ListVehicleHoldsParams{OrgID: orgID, VehicleID: vehicleID, BeforeID: before, MaxRows: limit})
	found := make([]Hold, len(rows))
	for i, row := range rows {
		found[i] = hold(db.GetVehicleHoldRow(row))
	}
	return found, err
}

// PlaceHold takes a vehicle out of service. A vehicle has at most one hold at a time.
func (s Store) PlaceHold(ctx context.Context, actor access.Actor, vehicleID uuid.UUID, reason string) (Hold, error) {
	reason, err := users.CleanText("reason", reason)
	if err != nil {
		return Hold{}, err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return Hold{}, err
	}
	placed := Hold{ID: id, Reason: reason, PlacedBy: actor.UserID, PlacedAt: s.now()}
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		v, err := getVehicle(ctx, q, actor.OrgID, vehicleID)
		if err != nil {
			return err
		}
		if v.Status != active {
			return ErrVehicleRetired
		}
		if v.Hold != nil {
			return ErrAlreadyHeld
		}
		if err := q.InsertVehicleHold(ctx, db.InsertVehicleHoldParams{
			ID: id, OrgID: actor.OrgID, VehicleID: vehicleID, Reason: reason, PlacedBy: placed.PlacedBy, PlacedAt: placed.PlacedAt,
		}); err != nil {
			return err
		}
		if err := s.announceHold(ctx, tx, actor, vehicleID, placed); err != nil {
			return err
		}
		return s.log(ctx, tx, actor, "vehicle", "held", vehicleID, nil, auditedHold{id, reason})
	})
	return placed, err
}

// ReleaseHold ends a hold. The vehicle's defects stay as they are. It works for a retired
// vehicle too.
func (s Store) ReleaseHold(ctx context.Context, actor access.Actor, vehicleID, id uuid.UUID, reason string) (Hold, error) {
	reason, err := users.CleanText("reason", reason)
	if err != nil {
		return Hold{}, err
	}
	var released Hold
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.GetVehicleHold(ctx, db.GetVehicleHoldParams{OrgID: actor.OrgID, VehicleID: vehicleID, ID: id})
		if err != nil {
			return notFound(err)
		}
		if row.ReleasedAt != nil {
			return ErrHoldReleased
		}
		released = hold(row)
		released.Release = &Release{By: actor.UserID, At: s.now(), Reason: reason}
		if err := q.ReleaseVehicleHold(ctx, db.ReleaseVehicleHoldParams{
			ReleasedBy: &released.Release.By, ReleasedAt: &released.Release.At, ReleaseReason: &reason, OrgID: actor.OrgID, ID: id,
		}); err != nil {
			return err
		}
		if err := s.announceHold(ctx, tx, actor, vehicleID, released); err != nil {
			return err
		}
		return s.log(ctx, tx, actor, "vehicle", "hold_released", vehicleID, auditedHold{id, row.Reason}, auditedHold{id, reason})
	})
	return released, err
}

// announceHold tells webhooks that a hold was placed or released. Placing one also causes an
// email.
func (s Store) announceHold(ctx context.Context, tx pgx.Tx, actor access.Actor, vehicleID uuid.UUID, h Hold) error {
	p := events.Payload{Type: api.EventTypeHoldPlaced, At: h.PlacedAt, Hold: &events.Hold{ID: h.ID, Reason: h.Reason}}
	alert := api.AlertKindHold
	if h.Release != nil {
		p.Type, p.At, p.Hold.ReleaseReason = api.EventTypeHoldReleased, h.Release.At, &h.Release.Reason
		alert = ""
	}
	return events.Write(ctx, tx, actor.OrgID, vehicleID, &actor.UserID, alert, p)
}

// auditedHold is what the audit log keeps when a hold is placed or released, with the reason
// for doing so.
type auditedHold struct {
	HoldID uuid.UUID `json:"hold_id"`
	Reason string    `json:"reason"`
}

// now leaves out what Postgres does not store, so that a time reads the same later.
func (s Store) now() time.Time { return s.Clock.Now().Truncate(time.Microsecond) }
