// SPDX-License-Identifier: AGPL-3.0-or-later

package defects

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/records"
)

func TestEveryKindHasAStatement(t *testing.T) {
	found := map[api.CertificationKind]int{}
	for _, s := range Statements {
		if !s.Kind.Valid() || s.Version < 1 || s.Text == "" {
			t.Errorf("a statement is not complete: %+v", s)
		}
		found[s.Kind]++
	}
	for _, kind := range []api.CertificationKind{api.CertificationKindRepaired, api.CertificationKindRepairUnnecessary} {
		if found[kind] != 1 {
			t.Errorf("%s has %d statements, want 1", kind, found[kind])
		}
	}
}

// Hashes are stored for good. If this test fails, older signatures no longer match their
// records. The expected hash was calculated without this code.
func TestCertificationHashStaysTheSame(t *testing.T) {
	id := func(n byte) uuid.UUID { return uuid.UUID{6: 0x70, 8: 0x80, 15: n} }
	at := time.Date(2026, 12, 28, 8, 0, 0, 123456000, time.FixedZone("", 3600))
	text := func(s string) *string { return &s }
	d := Detail{
		Defect: Defect{ID: id(1), VehicleID: id(2), Component: &Component{id(3), "Front", "Lights"}, ReportedAt: at, State: State{Status: "in_progress"}},
		Events: []Event{
			{Number: 1, Kind: "reported", ActorID: new(id(4)), At: at, Status: new(api.DefectStatusOpen), Severity: new(api.DefectSeveritySafety),
				Text: text("Low beam is out – left"), InspectionID: new(id(5)), PhotoIDs: []uuid.UUID{id(6)}},
			{Number: 2, Kind: "work_recorded", ActorID: new(id(7)), At: at, Text: text("New bulb"), PhotoIDs: []uuid.UUID{}, Work: &api.DefectWork{
				Parts: []api.DefectPart{{Name: "H11 bulb", Quantity: 1}}, LaborHours: new(0.5), MeterReading: new(184230.0), MeterUnit: new(api.MeterUnit("mi"))}},
			{Number: 3, Kind: "commented", ActorID: new(id(7)), At: at, Text: text("Not signed"), PhotoIDs: []uuid.UUID{}},
		},
	}
	got, err := records.Hash(d.signed(Certification{
		ID: id(8), Revision: 2, Kind: "repair_unnecessary", Reason: text("Only dirt"), Statement: "I certify it.", StatementVersion: 1, SignerID: id(7), SignedAt: at,
	}))
	if err != nil {
		t.Fatal(err)
	}
	const want = "19f543912e5036983d2e7b97a711958f5bd5bb11c91c3b3163044f9be4c7fe9b"
	if hex.EncodeToString(got[:]) != want {
		t.Errorf("hash = %x, want %s", got, want)
	}
}
