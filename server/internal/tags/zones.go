// SPDX-License-Identifier: AGPL-3.0-or-later

package tags

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
)

// VehicleZones is a vehicle with its zones, in template order. A retired vehicle has only the
// zones that still hold a tag.
type VehicleZones struct {
	VehicleID uuid.UUID
	Zones     []Zone
}

// Zone is a zone of one vehicle.
type Zone struct {
	ID           uuid.UUID
	Name         string
	InUse        bool // a current template has it
	RequiresScan bool // a current template asks for a scan there
	Tag          *Tag // nil if there is none
}

// The order of a day's work, which decides the order of zones that not every template has.
var inspectionOrder = []api.InspectionType{api.InspectionTypePreTrip, api.InspectionTypePostTrip, api.InspectionTypePreShift}

// ListVehicleZones returns up to limit vehicles of an org whose ID comes after the given one:
// the active ones, and retired ones that still hold a tag. A vehicle ID limits the list to that vehicle.
func (s Store) ListVehicleZones(ctx context.Context, orgID uuid.UUID, vehicleID *uuid.UUID, after uuid.UUID, limit int32) ([]VehicleZones, error) {
	var found []VehicleZones
	err := s.read(ctx, func(q *db.Queries) error {
		vehicles, err := q.ListVehiclesForTags(ctx, db.ListVehiclesForTagsParams{OrgID: orgID, AfterID: after, VehicleID: vehicleID, MaxRows: limit})
		if err != nil {
			return err
		}
		vehicleIDs, typeIDs := make([]uuid.UUID, len(vehicles)), make([]uuid.UUID, len(vehicles))
		for i, v := range vehicles {
			vehicleIDs[i], typeIDs[i] = v.ID, v.TypeID
		}
		current, err := currentZones(ctx, q, orgID, typeIDs)
		if err != nil {
			return err
		}
		held, err := tagsOnVehicles(ctx, q, orgID, vehicleIDs)
		if err != nil {
			return err
		}

		var zoneIDs []uuid.UUID
		found = make([]VehicleZones, len(vehicles))
		for i, v := range vehicles {
			var zones []Zone
			if v.Status == string(api.VehicleLifecycleActive) {
				zones = slices.Clone(current[v.TypeID])
			}
			for _, tag := range held[v.ID] {
				at := slices.IndexFunc(zones, func(z Zone) bool { return z.ID == tag.Assignment.ZoneID })
				if at < 0 {
					at = len(zones)
					zones = append(zones, Zone{ID: tag.Assignment.ZoneID})
				}
				zones[at].Tag = &tag
			}
			for _, z := range zones {
				zoneIDs = append(zoneIDs, z.ID)
			}
			found[i] = VehicleZones{VehicleID: v.ID, Zones: zones}
		}
		names, err := zoneNames(ctx, q, orgID, zoneIDs)
		for _, v := range found {
			for i := range v.Zones {
				v.Zones[i].Name = names[v.Zones[i].ID]
			}
		}
		return err
	})
	return found, err
}

// currentZones returns the zones in the current templates of each vehicle type, without
// their names, which can differ between two templates.
func currentZones(ctx context.Context, q *db.Queries, orgID uuid.UUID, typeIDs []uuid.UUID) (map[uuid.UUID][]Zone, error) {
	versions, err := q.CurrentTemplateVersions(ctx, db.CurrentTemplateVersionsParams{OrgID: orgID, TypeIds: typeIDs})
	if err != nil {
		return nil, err
	}
	byType := map[uuid.UUID][]Zone{}
	for _, inspection := range inspectionOrder {
		for _, v := range versions {
			if v.InspectionType != string(inspection) {
				continue
			}
			var content templates.Content
			if err := json.Unmarshal(v.Content, &content); err != nil {
				return nil, fmt.Errorf("read a template version: %w", err)
			}
			zones := byType[v.TypeID]
			for _, z := range content.Zones {
				at := slices.IndexFunc(zones, func(known Zone) bool { return known.ID == z.ID })
				if at < 0 {
					at = len(zones)
					zones = append(zones, Zone{ID: z.ID, InUse: true})
				}
				zones[at].RequiresScan = zones[at].RequiresScan || z.RequiresScan
			}
			byType[v.TypeID] = zones
		}
	}
	return byType, nil
}

// tagsOnVehicles returns the tags that are on each vehicle now.
func tagsOnVehicles(ctx context.Context, q *db.Queries, orgID uuid.UUID, vehicleIDs []uuid.UUID) (map[uuid.UUID][]Tag, error) {
	open, err := q.OpenTagAssignments(ctx, db.OpenTagAssignmentsParams{OrgID: orgID, VehicleIds: vehicleIDs})
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(open))
	for i, a := range open {
		ids[i] = a.TagID
	}
	found, err := getTags(ctx, q, orgID, ids)
	if err != nil {
		return nil, err
	}
	byVehicle := map[uuid.UUID][]Tag{}
	for _, a := range open {
		byVehicle[a.VehicleID] = append(byVehicle[a.VehicleID], found[a.TagID])
	}
	return byVehicle, nil
}

// zoneNames returns the name that each zone was last published with.
func zoneNames(ctx context.Context, q *db.Queries, orgID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := q.ZoneNames(ctx, db.ZoneNamesParams{OrgID: orgID, Ids: ids})
	names := make(map[uuid.UUID]string, len(rows))
	for _, row := range rows {
		names[row.ID] = row.Name
	}
	return names, err
}
