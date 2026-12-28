// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// Type is a kind of vehicle. Its inspection types are sorted and have no repeats.
type Type struct {
	ID              uuid.UUID
	Name            string
	InspectionTypes []string
	RuleSet         string
}

// TypeChanges holds the details to change. Nil means no change.
type TypeChanges struct {
	Name            *string
	InspectionTypes *[]api.InspectionType
	RuleSet         *api.RuleSet
}

// ListTypes returns up to limit vehicle types of an org whose ID comes after the given one.
func (s Store) ListTypes(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]Type, error) {
	return listTypes(ctx, db.New(s.Pool), orgID, after, limit)
}

func listTypes(ctx context.Context, q *db.Queries, orgID, after uuid.UUID, limit int32) ([]Type, error) {
	rows, err := q.ListVehicleTypes(ctx, db.ListVehicleTypesParams{OrgID: orgID, AfterID: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	found := make([]Type, len(rows))
	for i, row := range rows {
		found[i] = Type(row)
	}
	return found, nil
}

// CreateType adds a vehicle type to the actor's org.
func (s Store) CreateType(ctx context.Context, actor access.Actor, name string, inspections []api.InspectionType, rules api.RuleSet) (Type, error) {
	created, err := newType(name, inspections, rules)
	if err != nil {
		return Type{}, err
	}
	return created, s.change(ctx, actor, func(tx pgx.Tx, _ *db.Queries) error {
		return s.insertType(ctx, tx, actor.OrgID, audit.User(actor.UserID), created)
	})
}

// FindOrCreateType returns the vehicle type of an org with this name, ignoring case. If there
// is none, it adds one. The caller's transaction must hold the lock on the org.
func (s Store) FindOrCreateType(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, by audit.Actor, name string, inspections []api.InspectionType, rules api.RuleSet) (Type, error) {
	row, err := db.New(tx).GetVehicleTypeByName(ctx, db.GetVehicleTypeByNameParams{OrgID: orgID, Name: name})
	if !errors.Is(err, pgx.ErrNoRows) {
		return Type(row), err
	}
	created, err := newType(name, inspections, rules)
	if err != nil {
		return Type{}, err
	}
	return created, s.insertType(ctx, tx, orgID, by, created)
}

func newType(name string, inspections []api.InspectionType, rules api.RuleSet) (Type, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Type{}, err
	}
	return Type{ID: id}.with(TypeChanges{Name: &name, InspectionTypes: &inspections, RuleSet: &rules})
}

func (s Store) insertType(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, by audit.Actor, t Type) error {
	err := db.New(tx).InsertVehicleType(ctx, db.InsertVehicleTypeParams{
		ID: t.ID, OrgID: orgID, Name: t.Name, InspectionTypes: t.InspectionTypes, RuleSet: t.RuleSet, CreatedAt: s.Clock.Now(),
	})
	if err != nil {
		return refused(err)
	}
	return s.logAs(ctx, tx, orgID, by, "vehicle_type", "created", t.ID, nil, t.audited())
}

// UpdateType changes a vehicle type in the actor's org and returns the result.
func (s Store) UpdateType(ctx context.Context, actor access.Actor, id uuid.UUID, c TypeChanges) (Type, error) {
	var after Type
	err := s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.GetVehicleType(ctx, db.GetVehicleTypeParams{OrgID: actor.OrgID, ID: id})
		if err != nil {
			return notFound(err)
		}
		before := Type(row)
		if after, err = before.with(c); err != nil || reflect.DeepEqual(before, after) {
			return err
		}
		err = q.UpdateVehicleType(ctx, db.UpdateVehicleTypeParams{
			Name: after.Name, InspectionTypes: after.InspectionTypes, RuleSet: after.RuleSet, OrgID: actor.OrgID, ID: id,
		})
		if err != nil {
			return refused(err)
		}
		if !slices.Equal(before.InspectionTypes, after.InspectionTypes) {
			if err := schedules.Refresh(ctx, tx, actor.OrgID, nil, s.Clock.Now()); err != nil {
				return err
			}
		}
		return s.log(ctx, tx, actor, "vehicle_type", "updated", id, before.audited(), after.audited())
	})
	return after, err
}

// with returns the vehicle type after valid changes.
func (t Type) with(c TypeChanges) (Type, error) {
	var err error
	if c.Name != nil {
		if t.Name, err = users.CleanName("name", *c.Name); err != nil {
			return Type{}, err
		}
	}
	if c.InspectionTypes != nil {
		if len(*c.InspectionTypes) == 0 {
			return Type{}, users.InvalidError("a vehicle type needs at least one inspection type")
		}
		if t.InspectionTypes, err = users.CleanSet("inspection type", *c.InspectionTypes); err != nil {
			return Type{}, err
		}
	}
	if c.RuleSet != nil {
		if !c.RuleSet.Valid() {
			return Type{}, users.InvalidError(fmt.Sprintf("%q is not a rule set", string(*c.RuleSet)))
		}
		t.RuleSet = string(*c.RuleSet)
	}
	return t, nil
}

// audited returns what the audit log keeps of a vehicle type.
func (t Type) audited() any {
	return struct {
		Name            string   `json:"name"`
		InspectionTypes []string `json:"inspection_types"`
		RuleSet         string   `json:"rule_set"`
	}{t.Name, t.InspectionTypes, t.RuleSet}
}
