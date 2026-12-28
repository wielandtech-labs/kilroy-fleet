// SPDX-License-Identifier: AGPL-3.0-or-later

// Package fleet manages an organization's sites, vehicle types and vehicles.
package fleet

import (
	"context"
	"errors"
	"math"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// These errors, SiteInUseError, users.InvalidError and RowErrors are the caller's doing. Every other error
// is a fault.
var (
	ErrNotFound        = errors.New("no such record in this organization")
	ErrNameTaken       = errors.New("another one has this name")
	ErrUnitNumberTaken = errors.New("another active vehicle has this unit number")
	ErrSiteRetired     = errors.New("this site is retired; reactivate it first, or choose another one")
	ErrVehicleRetired  = errors.New("this vehicle is retired")
	ErrAlreadyHeld     = errors.New("there is already a hold on this vehicle")
	ErrHoldReleased    = errors.New("someone has already released this hold")
)

// allRows is a limit for reading a whole list.
const allRows = math.MaxInt32

// Store reads and changes the fleet.
type Store struct {
	Pool  *pgxpool.Pool
	Clock clock.Clock
}

// change runs a change to the actor's fleet. Changes to one org happen one at a time, so
// what each one reads stays true until it is saved.
func (s Store) change(ctx context.Context, actor access.Actor, do func(pgx.Tx, *db.Queries) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		if err := q.LockOrg(ctx, actor.OrgID); err != nil {
			return err
		}
		return do(tx, q)
	})
}

// log adds an audit entry for a change to one record.
func (s Store) log(ctx context.Context, tx pgx.Tx, actor access.Actor, kind, verb string, id uuid.UUID, before, after any) error {
	return s.logAs(ctx, tx, actor.OrgID, audit.User(actor.UserID), kind, verb, id, before, after)
}

// logAs is log for a change that a command can make too.
func (s Store) logAs(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, by audit.Actor, kind, verb string, id uuid.UUID, before, after any) error {
	return audit.Write(ctx, tx, audit.Entry{
		OrgID: orgID, Actor: by, Action: kind + "." + verb,
		Target: audit.Target{Kind: kind, ID: id}, At: s.Clock.Now(),
		Before: before, After: after,
	})
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// refused turns the constraints that a caller can break into errors for them.
func refused(err error) error {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok {
		return err
	}
	switch pgErr.ConstraintName {
	case "sites_name_key", "vehicle_types_name_key":
		return ErrNameTaken
	case "vehicles_unit_number_key":
		return ErrUnitNumberTaken
	case "vehicles_type_fkey":
		return users.InvalidError("there is no vehicle type with this ID")
	}
	return err
}
