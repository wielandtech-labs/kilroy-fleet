// SPDX-License-Identifier: AGPL-3.0-or-later

package fleet

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// Sites use the same two words.
const (
	active  = string(api.VehicleLifecycleActive)
	retired = string(api.VehicleLifecycleRetired)
)

// Vehicle is a truck, trailer, bus or machine. The VIN, serial number and plate are empty
// if it has none.
type Vehicle struct {
	ID                       uuid.UUID
	UnitNumber               string
	TypeID, SiteID           uuid.UUID
	VIN, SerialNumber, Plate string
	MeterUnit                string
	Status                   string
	Condition
}

// VehicleChanges holds the details to change. Nil means no change.
type VehicleChanges struct {
	UnitNumber               *string
	TypeID, SiteID           *uuid.UUID
	VIN, SerialNumber, Plate *string
	MeterUnit                *api.MeterUnit
	Status                   *api.VehicleLifecycle
}

// ListVehicles returns up to limit vehicles of an org whose ID comes after the given one.
func (s Store) ListVehicles(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]Vehicle, error) {
	return listVehicles(ctx, db.New(s.Pool), orgID, after, limit)
}

func listVehicles(ctx context.Context, q *db.Queries, orgID, after uuid.UUID, limit int32) ([]Vehicle, error) {
	rows, err := q.ListVehicles(ctx, db.ListVehiclesParams{OrgID: orgID, AfterID: after, MaxRows: limit})
	if err != nil {
		return nil, err
	}
	found := make([]Vehicle, len(rows))
	for i, row := range rows {
		found[i] = VehicleFrom(db.GetVehicleRow(row))
	}
	return found, nil
}

// GetVehicle returns one vehicle of an org.
func (s Store) GetVehicle(ctx context.Context, orgID, id uuid.UUID) (Vehicle, error) {
	return getVehicle(ctx, db.New(s.Pool), orgID, id)
}

func getVehicle(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) (Vehicle, error) {
	row, err := q.GetVehicle(ctx, db.GetVehicleParams{OrgID: orgID, ID: id})
	return VehicleFrom(row), notFound(err)
}

// VehicleFrom returns the vehicle that a query read.
func VehicleFrom(row db.GetVehicleRow) Vehicle {
	return Vehicle{
		ID: row.ID, UnitNumber: row.UnitNumber, TypeID: row.TypeID, SiteID: row.SiteID,
		VIN: row.Vin, SerialNumber: row.SerialNumber, Plate: row.Plate,
		MeterUnit: row.MeterUnit, Status: row.Status, Condition: condition(row),
	}
}

// CreateVehicle adds an active vehicle to the actor's org. It ignores the ID, status and
// condition that it is given.
func (s Store) CreateVehicle(ctx context.Context, actor access.Actor, v Vehicle) (Vehicle, error) {
	v.Status = active
	v, err := checked(v)
	if err != nil {
		return Vehicle{}, err
	}
	err = s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		if err := checkSite(ctx, q, actor.OrgID, v.SiteID); err != nil {
			return err
		}
		if v, err = s.insertVehicle(ctx, tx, q, actor, v); err != nil {
			return err
		}
		return schedules.Refresh(ctx, tx, actor.OrgID, &v.ID, s.Clock.Now())
	})
	return v, err
}

// UpdateVehicle changes a vehicle in the actor's org and returns the result.
func (s Store) UpdateVehicle(ctx context.Context, actor access.Actor, id uuid.UUID, c VehicleChanges) (Vehicle, error) {
	var after Vehicle
	err := s.change(ctx, actor, func(tx pgx.Tx, q *db.Queries) error {
		before, err := getVehicle(ctx, q, actor.OrgID, id)
		if err != nil {
			return err
		}
		if after, err = checked(before.with(c)); err != nil {
			return err
		}
		// A retired vehicle can stay at a retired site, but not move to one.
		if after.Status == active || after.SiteID != before.SiteID {
			if err := checkSite(ctx, q, actor.OrgID, after.SiteID); err != nil {
				return err
			}
		}
		if err := s.saveVehicle(ctx, tx, q, actor, before, after); err != nil {
			return err
		}
		return schedules.Refresh(ctx, tx, actor.OrgID, &id, s.Clock.Now())
	})
	return after, err
}

// checkSite fails unless vehicles can be put at the site.
func checkSite(ctx context.Context, q *db.Queries, orgID, id uuid.UUID) error {
	site, err := q.GetSite(ctx, db.GetSiteParams{OrgID: orgID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return users.InvalidError("there is no site with this ID")
	}
	if err == nil && site.Status == retired {
		return ErrSiteRetired
	}
	return err
}

// insertVehicle saves a new vehicle and returns it with its ID.
func (s Store) insertVehicle(ctx context.Context, tx pgx.Tx, q *db.Queries, actor access.Actor, v Vehicle) (Vehicle, error) {
	var err error
	if v.ID, err = uuid.NewV7(); err != nil {
		return Vehicle{}, err
	}
	err = q.InsertVehicle(ctx, db.InsertVehicleParams{
		ID: v.ID, OrgID: actor.OrgID, UnitNumber: v.UnitNumber, TypeID: v.TypeID, SiteID: v.SiteID,
		Vin: v.VIN, SerialNumber: v.SerialNumber, Plate: v.Plate,
		MeterUnit: v.MeterUnit, Status: v.Status, CreatedAt: s.Clock.Now(),
	})
	if err != nil {
		return Vehicle{}, refused(err)
	}
	v.Condition = Condition{VehicleStatus: api.VehicleStatusOk}
	return v, s.log(ctx, tx, actor, "vehicle", "created", v.ID, nil, v.audited())
}

// saveVehicle saves a changed vehicle. It does nothing if there is no change.
func (s Store) saveVehicle(ctx context.Context, tx pgx.Tx, q *db.Queries, actor access.Actor, before, after Vehicle) error {
	if before == after {
		return nil
	}
	err := q.UpdateVehicle(ctx, db.UpdateVehicleParams{
		UnitNumber: after.UnitNumber, TypeID: after.TypeID, SiteID: after.SiteID,
		Vin: after.VIN, SerialNumber: after.SerialNumber, Plate: after.Plate,
		MeterUnit: after.MeterUnit, Status: after.Status, OrgID: actor.OrgID, ID: after.ID,
	})
	if err != nil {
		return refused(err)
	}
	verb := "updated"
	if before.Status != after.Status {
		verb = "retired"
		if after.Status == active {
			verb = "reactivated"
		}
	}
	return s.log(ctx, tx, actor, "vehicle", verb, after.ID, before.audited(), after.audited())
}

// with returns the vehicle after changes that are not checked yet.
func (v Vehicle) with(c VehicleChanges) Vehicle {
	set(&v.UnitNumber, c.UnitNumber)
	set(&v.TypeID, c.TypeID)
	set(&v.SiteID, c.SiteID)
	set(&v.VIN, c.VIN)
	set(&v.SerialNumber, c.SerialNumber)
	set(&v.Plate, c.Plate)
	if c.MeterUnit != nil {
		v.MeterUnit = string(*c.MeterUnit)
	}
	if c.Status != nil {
		v.Status = string(*c.Status)
	}
	return v
}

func set[T any](field, value *T) {
	if value != nil {
		*field = *value
	}
}

// checked returns the vehicle in the form it is stored in, or its first mistake.
func checked(v Vehicle) (Vehicle, error) {
	v, mistakes := v.clean()
	if len(mistakes) > 0 {
		return Vehicle{}, users.InvalidError(mistakes[0].message)
	}
	return v, nil
}

// mistake is a value that cannot be accepted. The field has its name in the API, which is
// also its column in a CSV file.
type mistake struct{ field, message string }

// clean returns the vehicle in the form it is stored in, and every mistake in it, apart from
// those in the type and site.
func (v Vehicle) clean() (Vehicle, []mistake) {
	var mistakes []mistake
	add := func(field, message string) { mistakes = append(mistakes, mistake{field, message}) }
	name := func(value *string, field, label string) {
		cleaned, err := users.CleanName(label, *value)
		if err != nil {
			add(field, err.Error())
		}
		*value = cleaned
	}

	name(&v.UnitNumber, "unit_number", "unit number")
	v.VIN = strings.ToUpper(strings.TrimSpace(v.VIN))
	v.SerialNumber = strings.TrimSpace(v.SerialNumber)
	v.Plate = strings.TrimSpace(v.Plate)
	if v.VIN == "" && v.SerialNumber == "" {
		add("vin", "a vehicle needs a VIN or a serial number")
	}
	if v.VIN != "" && !validVIN(v.VIN) {
		add("vin", "a VIN has 17 letters and digits, without I, O and Q; use the serial number for anything else")
	}
	if v.SerialNumber != "" {
		name(&v.SerialNumber, "serial_number", "serial number")
	}
	if v.Plate != "" {
		name(&v.Plate, "plate", "plate")
	}
	if !api.MeterUnit(v.MeterUnit).Valid() {
		add("meter_unit", fmt.Sprintf("%q is not a meter unit; use mi, km or h", v.MeterUnit))
	}
	if !api.VehicleLifecycle(v.Status).Valid() {
		add("status", fmt.Sprintf("%q is not a status; use active or retired", v.Status))
	}
	return v, mistakes
}

// Warnings returns what looks wrong about a vehicle but can be right.
func (v Vehicle) Warnings() []api.VehicleWarning {
	if v.VIN != "" && !checkDigitMatches(v.VIN) {
		return []api.VehicleWarning{api.VehicleWarningVinCheckDigit}
	}
	return []api.VehicleWarning{}
}

// audited returns what the audit log keeps of a vehicle.
func (v Vehicle) audited() any {
	return struct {
		UnitNumber   string    `json:"unit_number"`
		TypeID       uuid.UUID `json:"type_id"`
		SiteID       uuid.UUID `json:"site_id"`
		VIN          string    `json:"vin"`
		SerialNumber string    `json:"serial_number"`
		Plate        string    `json:"plate"`
		MeterUnit    string    `json:"meter_unit"`
		Status       string    `json:"status"`
	}{v.UnitNumber, v.TypeID, v.SiteID, v.VIN, v.SerialNumber, v.Plate, v.MeterUnit, v.Status}
}
