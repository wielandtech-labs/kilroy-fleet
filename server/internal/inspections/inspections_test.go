// SPDX-License-Identifier: AGPL-3.0-or-later

package inspections

import (
	"encoding/hex"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/records"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

// id returns a UUIDv7 that ends in n.
func id(n byte) uuid.UUID {
	id := uuid.MustParse("01932c07-9a3e-7b52-8f4d-2c6e1a90b700")
	id[15] = n
	return id
}

func ptr[T any](value T) *T { return &value }

func sample() api.InspectionRecord {
	at := time.Date(2026, 3, 2, 6, 0, 0, 123456789, time.FixedZone("", -6*3600))
	return api.InspectionRecord{
		Id: id(1), WalkaroundId: id(2), VehicleId: id(3), TemplateVersionId: id(4),
		Scans: []api.ZoneScan{
			{Id: id(7), ZoneId: id(5), Method: "qr", Raw: ptr("https://kilroy.example.com/t/x?a=1&b=<2>"), PhoneTime: at},
			{Id: id(6), ZoneId: id(5), Method: "none", Reason: ptr(api.NoScanReasonTagUnreadable), PhoneTime: at, PhotoIds: []uuid.UUID{id(22), id(21)}},
		},
		Answers: []api.InspectionAnswer{
			{Id: id(9), ComponentId: id(11), Result: "defect", Defect: &api.ReportedDefect{Id: id(12), Note: "Größe \"5\"\n\u2028tief"}},
			{Id: id(8), ComponentId: id(10), Result: "ok"},
		},
		Signature: api.InspectionSignature{Id: id(13), SignerId: id(14), SignedAt: at.Add(time.Minute), Statement: "I checked this vehicle."},
	}
}

// Hashes are stored for good. If this test fails, older signatures no longer match their
// records. The expected hash was calculated without this code, and before a defect could have a
// reason for a missing photo, which its defect does not have.
func TestRecordHashStaysTheSame(t *testing.T) {
	r, err := normal(sample())
	if err != nil {
		t.Fatal(err)
	}
	got, err := records.Hash(r)
	if err != nil {
		t.Fatal(err)
	}
	const want = "059ca4fd71a9705f47d3b917dba4fa7d2a74439ce033b739215619d2423cc5c7"
	if hex.EncodeToString(got[:]) != want {
		t.Errorf("hash = %x, want %s", got, want)
	}

	// The order of lists and the time zone say nothing about the content.
	other := sample()
	slices.Reverse(other.Scans)
	slices.Reverse(other.Answers)
	slices.Reverse(other.Scans[0].PhotoIds)
	other.Signature.SignedAt = other.Signature.SignedAt.UTC()
	if other, err = normal(other); err != nil || !reflect.DeepEqual(other, r) {
		t.Errorf("another order gives %+v, %v", other, err)
	}
}

// Any other change must give another hash, down to every field.
func TestRecordHashCoversEverything(t *testing.T) {
	hash := func(r api.InspectionRecord) string {
		r, err := normal(r)
		if err != nil {
			t.Fatal(err)
		}
		h, err := records.Hash(r)
		if err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(h[:])
	}
	seen := map[string]int{hash(sample()): -1}
	for i, change := range []func(*api.InspectionRecord){
		func(r *api.InspectionRecord) { r.Id = id(99) },
		func(r *api.InspectionRecord) { r.WalkaroundId = id(99) },
		func(r *api.InspectionRecord) { r.VehicleId = id(99) },
		func(r *api.InspectionRecord) { r.TemplateVersionId = id(99) },
		func(r *api.InspectionRecord) { r.Scans = r.Scans[:1] },
		func(r *api.InspectionRecord) { r.Scans[0].Id = id(99) },
		func(r *api.InspectionRecord) { r.Scans[0].ZoneId = id(99) },
		func(r *api.InspectionRecord) { r.Scans[0].Method = "nfc_plain" },
		func(r *api.InspectionRecord) { r.Scans[0].Raw = ptr("") },
		func(r *api.InspectionRecord) { r.Scans[0].PhoneTime = r.Scans[0].PhoneTime.Add(time.Microsecond) },
		func(r *api.InspectionRecord) { r.Scans[1].Reason = ptr(api.NoScanReasonOther) },
		func(r *api.InspectionRecord) { r.Scans[1].PhotoIds = nil },
		func(r *api.InspectionRecord) { r.Answers = r.Answers[:1] },
		func(r *api.InspectionRecord) { r.Answers[1].Id = id(99) },
		func(r *api.InspectionRecord) { r.Answers[1].ComponentId = id(99) },
		func(r *api.InspectionRecord) { r.Answers[1].Result = "not_applicable" },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.Id = id(99) },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.Note += " " },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.PhotoIds = []uuid.UUID{id(99)} },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.ExistingDefectId = ptr(id(99)) },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.NoPhotoReason = ptr(api.NoPhotoReasonCameraBroken) },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.NoPhotoReason = ptr(api.NoPhotoReasonOther) },
		func(r *api.InspectionRecord) { r.Signature.Id = id(99) },
		func(r *api.InspectionRecord) { r.Signature.SignerId = id(99) },
		func(r *api.InspectionRecord) { r.Signature.SignedAt = r.Signature.SignedAt.Add(time.Second) },
		func(r *api.InspectionRecord) { r.Signature.Statement += "." },
	} {
		r := sample()
		change(&r)
		h := hash(r)
		if other, ok := seen[h]; ok {
			t.Errorf("changes %d and %d give the same hash", i, other)
		}
		seen[h] = i
	}
}

func TestMalformedRecordsAreRefused(t *testing.T) {
	for i, spoil := range []func(*api.InspectionRecord){
		func(r *api.InspectionRecord) { r.Id = uuid.New() },
		func(r *api.InspectionRecord) { r.WalkaroundId = uuid.Nil },
		func(r *api.InspectionRecord) { r.Scans[0].Id = r.Scans[1].Id },
		func(r *api.InspectionRecord) { r.Scans[0].Id = uuid.Nil },
		func(r *api.InspectionRecord) { r.Scans[0].Method, r.Scans[0].Raw = "nfc_secure", nil },
		func(r *api.InspectionRecord) { r.Scans[0].Method = "smell" },
		func(r *api.InspectionRecord) { r.Scans[0].Raw = nil },
		func(r *api.InspectionRecord) { r.Scans[0].Raw = ptr(strings.Repeat("ä", maxRaw+1)) },
		func(r *api.InspectionRecord) { r.Scans[0].Reason = ptr(api.NoScanReasonOther) },
		func(r *api.InspectionRecord) { r.Scans[0].PhoneTime = time.Time{} },
		func(r *api.InspectionRecord) { r.Scans[1].Reason = nil },
		func(r *api.InspectionRecord) { r.Scans[1].Reason = ptr(api.NoScanReason("lazy")) },
		func(r *api.InspectionRecord) { r.Scans[1].Raw = ptr("x") },
		func(r *api.InspectionRecord) { r.Scans[1].PhotoIds = []uuid.UUID{id(21), id(21)} },
		func(r *api.InspectionRecord) { r.Scans[1].PhotoIds = []uuid.UUID{uuid.Nil} },
		func(r *api.InspectionRecord) { r.Answers[0].Id = r.Answers[1].Id },
		func(r *api.InspectionRecord) { r.Answers[0].Result = "fine" },
		func(r *api.InspectionRecord) { r.Answers[0].Result = "ok" },
		func(r *api.InspectionRecord) { r.Answers[1].Result = "defect" },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.Id = uuid.Nil },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.ExistingDefectId = &uuid.Nil },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.NoPhotoReason = ptr(api.NoPhotoReason("lazy")) },
		func(r *api.InspectionRecord) {
			r.Answers[0].Defect.PhotoIds, r.Answers[0].Defect.NoPhotoReason = []uuid.UUID{id(20)}, ptr(api.NoPhotoReasonOther)
		},
		func(r *api.InspectionRecord) { r.Answers[0].Defect.Note = "a\x00b" },
		func(r *api.InspectionRecord) { r.Answers[0].Defect.Note = strings.Repeat("a", maxText+1) },
		func(r *api.InspectionRecord) {
			r.Answers[1].Result, r.Answers[1].Defect = "defect", &api.ReportedDefect{Id: r.Answers[0].Defect.Id, Note: "Same"}
		},
		func(r *api.InspectionRecord) { r.Signature.Id = uuid.Nil },
		func(r *api.InspectionRecord) { r.Signature.Statement = " " },
		func(r *api.InspectionRecord) { r.Signature.SignedAt = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC) },
	} {
		r := sample()
		spoil(&r)
		if _, err := normal(r); !isInvalid(err) {
			t.Errorf("record %d: %v, want an InvalidError", i, err)
		}
	}
}

func isInvalid(err error) bool {
	_, ok := err.(users.InvalidError) //nolint:errorlint // returned as it is
	return ok
}

func TestCheckAgainstTemplate(t *testing.T) {
	c := templates.Content{Zones: []templates.Zone{
		{ID: id(5), Name: "Front", RequiresScan: true, Components: []templates.Component{
			{ID: id(10), Name: "Horn", AllowedAnswers: []string{"defect", "ok"}},
			{ID: id(11), Name: "Lights", AllowedAnswers: []string{"defect", "not_applicable", "ok"}, DefectNeedsPhoto: true},
		}},
		{ID: id(15), Name: "Rear", RequiresScan: true, Components: []templates.Component{{ID: id(16), Name: "Doors", AllowedAnswers: []string{"defect", "ok"}}}},
		{ID: id(17), Name: "Cab"},
	}}
	r := sample()
	r.Answers[0].Defect.Note = " \n"
	want := UnfinishedError{
		{ZoneId: id(5), ZoneName: "Front", ComponentId: id(11), ComponentName: "Lights", Missing: "note"},
		{ZoneId: id(5), ZoneName: "Front", ComponentId: id(11), ComponentName: "Lights", Missing: "photo"},
		{ZoneId: id(15), ZoneName: "Rear", ComponentId: id(16), ComponentName: "Doors", Missing: "answer"},
	}
	if got := checkAgainst(r, c); !reflect.DeepEqual(got, want) {
		t.Errorf("missing = %+v, want %+v", got, want)
	}
	if got := unscanned(r, c); !slices.Equal(got, []uuid.UUID{id(15)}) {
		t.Errorf("unscanned = %v, want only the rear", got)
	}

	finished := func() api.InspectionRecord {
		r := sample()
		r.Answers[0].Defect.PhotoIds = []uuid.UUID{id(20)}
		r.Answers = append(r.Answers, api.InspectionAnswer{Id: id(18), ComponentId: id(16), Result: "ok"})
		return r
	}
	if err := checkAgainst(finished(), c); err != nil {
		t.Errorf("a finished record: %v", err)
	}
	explained := finished()
	explained.Answers[0].Defect.PhotoIds, explained.Answers[0].Defect.NoPhotoReason = nil, ptr(api.NoPhotoReasonCameraBroken)
	if err := checkAgainst(explained, c); err != nil {
		t.Errorf("a reason instead of the photo: %v", err)
	}
	for i, spoil := range []func(*api.InspectionRecord){
		func(r *api.InspectionRecord) { r.Answers[1].Result = "not_applicable" },
		func(r *api.InspectionRecord) { r.Answers[1].ComponentId = r.Answers[0].ComponentId },
		func(r *api.InspectionRecord) {
			r.Answers = append(r.Answers, api.InspectionAnswer{Id: id(19), ComponentId: id(99), Result: "ok"})
		},
		func(r *api.InspectionRecord) { r.Scans[0].ZoneId = id(99) },
	} {
		r := finished()
		spoil(&r)
		if err := checkAgainst(r, c); !isInvalid(err) {
			t.Errorf("record %d: %v, want an InvalidError", i, err)
		}
	}
}

// What the server returns must not have null where the API promises a list.
func TestNormalRecordHasNoNull(t *testing.T) {
	r, err := normal(sample())
	if err != nil {
		t.Fatal(err)
	}
	r.Scans, r.Answers = r.Scans[:0], append(r.Answers, sample().Answers[1])
	encoded, err := json.Marshal(r)
	if err != nil || strings.Contains(string(encoded), "null") {
		t.Errorf("%s, %v", encoded, err)
	}
}
