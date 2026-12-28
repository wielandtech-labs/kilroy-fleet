// SPDX-License-Identifier: AGPL-3.0-or-later

package inspections

import (
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// Reason codes from the verdict rules in docs/CONTRACTS.md. Scans that the driver could not
// make have an api.NoScanReason instead.
const (
	unknownTag = "unknown_tag"
	wrongZone  = "wrong_zone"
	retiredTag = "retired_tag"
)

// place is a zone of a vehicle.
type place struct{ vehicleID, zoneID uuid.UUID }

// tagState is what the server knows about the tag that a scan names, at the time of the scan.
type tagState struct {
	at        *place // nil if it was in no zone
	retiredAt *time.Time
}

type verdict struct {
	verdict api.ScanVerdict
	reasons []string
}

// judge applies the verdict rules for plain scans: 1 to 4 and 8. The tag is nil if the org
// has no such tag. The time is that of the scan, corrected for the phone's clock.
func judge(scan api.ZoneScan, vehicleID uuid.UUID, at time.Time, tag *tagState) verdict {
	if scan.Method == api.ScanMethodNone {
		return verdict{api.ScanVerdictUnverified, []string{string(*scan.Reason)}}
	}
	if tag == nil {
		return verdict{api.ScanVerdictRejected, []string{unknownTag}}
	}
	retired := tag.retiredAt != nil && !at.Before(*tag.retiredAt)
	switch {
	case tag.at == nil && retired:
		return verdict{api.ScanVerdictRejected, []string{retiredTag}}
	case tag.at == nil || *tag.at != place{vehicleID, scan.ZoneId}:
		return verdict{api.ScanVerdictRejected, []string{wrongZone}}
	}
	return verdict{api.ScanVerdictBasic, []string{}}
}
