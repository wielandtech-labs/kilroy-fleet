// SPDX-License-Identifier: AGPL-3.0-or-later

package inspections

import (
	"bytes"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tags"
)

// unverifiedDays is how far back UnverifiedZones looks.
const unverifiedDays = 30

// UnverifiedZones counts the zones that needed a scan in a vehicle's inspections, and those
// of them that were unverified.
type UnverifiedZones struct {
	VehicleID         uuid.UUID
	Zones, Unverified int64
}

// tagProblems returns the scans that say what is wrong with a tag, at most one for each zone.
// The last scan of a zone decides, because a driver can correct the reason, or scan the tag
// after all.
func tagProblems(scans []api.ZoneScan) []api.ZoneScan {
	last := map[uuid.UUID]api.ZoneScan{}
	for _, scan := range scans {
		known, ok := last[scan.ZoneId]
		if !ok || compareScans(scan, known) > 0 {
			last[scan.ZoneId] = scan
		}
	}
	var found []api.ZoneScan
	for _, scan := range last {
		if r := scan.Reason; r != nil && (*r == api.NoScanReasonTagMissing || *r == api.NoScanReasonTagUnreadable) {
			found = append(found, scan)
		}
	}
	slices.SortFunc(found, compareScans)
	return found
}

func compareScans(a, b api.ZoneScan) int {
	if c := a.PhoneTime.Compare(b.PhoneTime); c != 0 {
		return c
	}
	return bytes.Compare(a.Id[:], b.Id[:])
}

// reportTags opens or adds to the repair tasks of the tags that the driver had a problem with.
func reportTags(ctx context.Context, q *db.Queries, orgID uuid.UUID, r api.InspectionRecord, a arrival) error {
	for _, scan := range tagProblems(r.Scans) {
		report := tags.Report{ScanID: scan.Id, Place: tags.Place{VehicleID: r.VehicleId, ZoneID: scan.ZoneId}, At: a.correct(scan.PhoneTime)}
		if err := tags.AddReport(ctx, q, orgID, report); err != nil {
			return err
		}
	}
	return nil
}

// UnverifiedZones returns the numbers of the last 30 days for up to limit active vehicles of
// an org whose ID comes after the given one. It leaves out those without any zone to count.
func (s Store) UnverifiedZones(ctx context.Context, orgID, after uuid.UUID, limit int32) ([]UnverifiedZones, error) {
	rows, err := db.New(s.Pool).CountUnverifiedZones(ctx, db.CountUnverifiedZonesParams{
		OrgID: orgID, AfterID: after, FromTime: s.now().Add(-unverifiedDays * 24 * time.Hour), MaxRows: limit,
	})
	found := make([]UnverifiedZones, len(rows))
	for i, row := range rows {
		found[i] = UnverifiedZones(row)
	}
	return found, err
}
