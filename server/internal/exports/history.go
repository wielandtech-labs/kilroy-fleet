// SPDX-License-Identifier: AGPL-3.0-or-later

package exports

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

// Records name users, vehicles, sites and vehicle types only by ID, and those can change. An
// export shows them as they were at the time, so that it stays the same after such a change. The
// audit log has the earlier values.

// values is what an export shows of a record, in the form that the audit log has it. A record
// has only some of them.
type values struct {
	Name         string    `json:"name"`
	TimeZone     string    `json:"time_zone"`
	UnitNumber   string    `json:"unit_number"`
	VIN          string    `json:"vin"`
	SerialNumber string    `json:"serial_number"`
	Plate        string    `json:"plate"`
	SiteID       uuid.UUID `json:"site_id"`
}

// past is what a record was before a change.
type past struct {
	until  time.Time
	values values
}

type history struct {
	now  map[uuid.UUID]values
	past map[uuid.UUID][]past // in the order of the changes
}

// at returns what a record was at a time.
func (h history) at(id uuid.UUID, t time.Time) values {
	for _, p := range h.past[id] {
		if p.until.After(t) {
			return p.values
		}
	}
	return h.now[id]
}

func (h history) name(id uuid.UUID, t time.Time) string { return h.at(id, t).Name }

// readHistory returns the history of a vehicle, and of all users, sites and vehicle types.
func readHistory(ctx context.Context, q *db.Queries, orgID uuid.UUID, vehicle db.GetVehicleRow) (history, error) {
	h := history{now: map[uuid.UUID]values{}, past: map[uuid.UUID][]past{}}
	h.now[vehicle.ID] = values{
		UnitNumber: vehicle.UnitNumber, VIN: vehicle.Vin, SerialNumber: vehicle.SerialNumber, Plate: vehicle.Plate, SiteID: vehicle.SiteID,
	}
	users, err := q.ListUserNames(ctx, orgID)
	if err != nil {
		return history{}, err
	}
	for _, u := range users {
		h.now[u.ID] = values{Name: u.Name}
	}
	fleet, err := q.ListFleetNames(ctx, orgID)
	if err != nil {
		return history{}, err
	}
	for _, f := range fleet {
		h.now[f.ID] = values{Name: f.Name, TimeZone: f.TimeZone}
	}
	rows, err := q.ListFormerValues(ctx, db.ListFormerValuesParams{OrgID: orgID, VehicleID: vehicle.ID})
	if err != nil {
		return history{}, err
	}
	for _, row := range rows {
		var v values
		if err := json.Unmarshal(row.Before, &v); err != nil {
			return history{}, fmt.Errorf("read the audit log: %w", err)
		}
		// Other entries are about something that belongs to the record, such as its schedule.
		if v.Name != "" || v.UnitNumber != "" {
			h.past[row.TargetID] = append(h.past[row.TargetID], past{row.At, v})
		}
	}
	return h, nil
}
