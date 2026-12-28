// SPDX-License-Identifier: AGPL-3.0-or-later

package inspections

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/json/jsontext"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	maxRaw  = 65536 // more than any QR code or NFC text can hold
	maxText = 2000
)

// UnfinishedError lists what a record needs before it can be submitted.
type UnfinishedError []api.MissingFromInspection

func (e UnfinishedError) Error() string { return "the inspection is not finished" }

// hashRecord returns the SHA-256 of a normal record in the form of RFC 8785. Hashes are
// stored for good, so a record must always give the same one: a field added to
// api.InspectionRecord has to be left out of the JSON when it is not set.
func hashRecord(r api.InspectionRecord) ([sha256.Size]byte, error) {
	encoded, err := json.Marshal(r)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	canonical := jsontext.Value(encoded)
	if err := canonical.Canonicalize(); err != nil {
		return [sha256.Size]byte{}, err
	}
	return sha256.Sum256(canonical), nil
}

// normal returns a well-formed record in the one form that is stored, returned and hashed, or
// an error that says what is wrong with it. It does not look at the template.
func normal(r api.InspectionRecord) (api.InspectionRecord, error) {
	fail := func(format string, args ...any) (api.InspectionRecord, error) {
		return api.InspectionRecord{}, users.InvalidError(fmt.Sprintf(format, args...))
	}
	for _, id := range []struct {
		name string
		id   uuid.UUID
	}{{"id", r.Id}, {"walkaround_id", r.WalkaroundId}, {"signature.id", r.Signature.Id}} {
		if !isPhoneID(id.id) {
			return fail("%s must be a UUIDv7", id.name)
		}
	}

	r.Scans = append([]api.ZoneScan{}, r.Scans...)
	for i := range r.Scans {
		if err := normalizeScan(&r.Scans[i]); err != nil {
			return fail("scan %d: %s", i+1, err)
		}
	}
	r.Answers = append([]api.InspectionAnswer{}, r.Answers...)
	var defectIDs []uuid.UUID
	for i := range r.Answers {
		if err := normalizeAnswer(&r.Answers[i]); err != nil {
			return fail("answer %d: %s", i+1, err)
		}
		if d := r.Answers[i].Defect; d != nil {
			defectIDs = append(defectIDs, d.Id)
		}
	}
	slices.SortFunc(r.Scans, func(a, b api.ZoneScan) int { return compareIDs(a.Id, b.Id) })
	slices.SortFunc(r.Answers, func(a, b api.InspectionAnswer) int { return compareIDs(a.Id, b.Id) })
	slices.SortFunc(defectIDs, compareIDs)
	if repeats(r.Scans, func(s api.ZoneScan) uuid.UUID { return s.Id }) {
		return fail("two scans have the same ID")
	}
	if repeats(r.Answers, func(a api.InspectionAnswer) uuid.UUID { return a.Id }) {
		return fail("two answers have the same ID")
	}
	if repeats(defectIDs, func(id uuid.UUID) uuid.UUID { return id }) {
		return fail("two defects have the same ID")
	}

	var err error
	if r.Signature.SignedAt, err = normalTime("signed_at", r.Signature.SignedAt); err != nil {
		return api.InspectionRecord{}, err
	}
	if isBlank(r.Signature.Statement) {
		return fail("the signature needs the statement that the driver saw")
	}
	return r, checkText("statement", r.Signature.Statement)
}

func normalizeScan(s *api.ZoneScan) error {
	if !isPhoneID(s.Id) {
		return users.InvalidError("its ID must be a UUIDv7")
	}
	switch s.Method {
	case api.ScanMethodNone:
		if s.Reason == nil || !s.Reason.Valid() {
			return users.InvalidError("the method none needs a known reason")
		}
		if s.Raw != nil {
			return users.InvalidError("the method none cannot have a raw text")
		}
	case api.ScanMethodQr, api.ScanMethodNfcPlain:
		if s.Raw == nil || s.Reason != nil {
			return users.InvalidError("this method needs the raw text, and cannot have a reason")
		}
		if utf8.RuneCountInString(*s.Raw) > maxRaw {
			return users.InvalidError(fmt.Sprintf("the raw text can have up to %d characters", maxRaw))
		}
	case api.ScanMethodNfcSecure:
		return users.InvalidError("this server does not accept the method nfc_secure yet")
	default:
		return users.InvalidError("there is no scan method with this name")
	}
	var err error
	if s.PhoneTime, err = normalTime("phone_time", s.PhoneTime); err != nil {
		return err
	}
	s.PhotoIds, err = normalPhotos(s.PhotoIds)
	return err
}

func normalizeAnswer(a *api.InspectionAnswer) error {
	if !isPhoneID(a.Id) {
		return users.InvalidError("its ID must be a UUIDv7")
	}
	if !a.Result.Valid() {
		return users.InvalidError("there is no result with this name")
	}
	if (a.Result == api.AnswerResultDefect) != (a.Defect != nil) {
		return users.InvalidError("the result defect needs a defect, and no other result can have one")
	}
	if a.Defect == nil {
		return nil
	}
	d := *a.Defect
	if !isPhoneID(d.Id) {
		return users.InvalidError("the ID of the defect must be a UUIDv7")
	}
	if d.ExistingDefectId != nil && !isPhoneID(*d.ExistingDefectId) {
		return users.InvalidError("existing_defect_id must be a UUIDv7")
	}
	if err := checkText("note", d.Note); err != nil {
		return err
	}
	var err error
	d.PhotoIds, err = normalPhotos(d.PhotoIds)
	a.Defect = &d
	return err
}

// normalPhotos never returns nil, which would be null in JSON.
func normalPhotos(ids []uuid.UUID) ([]uuid.UUID, error) {
	ids = append([]uuid.UUID{}, ids...)
	slices.SortFunc(ids, compareIDs)
	if slices.ContainsFunc(ids, func(id uuid.UUID) bool { return !isPhoneID(id) }) {
		return nil, users.InvalidError("the ID of a photo must be a UUIDv7")
	}
	if repeats(ids, func(id uuid.UUID) uuid.UUID { return id }) {
		return nil, users.InvalidError("a photo is listed twice")
	}
	return ids, nil
}

// normalTime cuts what Postgres does not store. A phone's clock can be wrong by years, so the
// limits only keep out times that cannot be corrected or written as RFC 3339.
func normalTime(field string, t time.Time) (time.Time, error) {
	t = t.UTC().Truncate(time.Microsecond)
	if t.Year() < 1970 || t.Year() > 2200 {
		return time.Time{}, users.InvalidError(field + " must be between the years 1970 and 2200")
	}
	return t, nil
}

func checkText(field, text string) error {
	unprintable := func(r rune) bool { return unicode.IsControl(r) && !strings.ContainsRune("\r\n\t", r) }
	if utf8.RuneCountInString(text) > maxText || strings.ContainsFunc(text, unprintable) {
		return users.InvalidError(fmt.Sprintf("the %s can have up to %d printable characters", field, maxText))
	}
	return nil
}

func isBlank(text string) bool { return strings.TrimSpace(text) == "" }

func isPhoneID(id uuid.UUID) bool { return id.Version() == 7 && id.Variant() == uuid.RFC4122 }

func compareIDs(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) }

// repeats reports whether two neighbors in a sorted list have the same ID.
func repeats[T any](sorted []T, id func(T) uuid.UUID) bool {
	for i := 1; i < len(sorted); i++ {
		if id(sorted[i-1]) == id(sorted[i]) {
			return true
		}
	}
	return false
}

// checkAgainst makes sure that a normal record fits the template version it names, and has
// everything the template asks for. Scans are never missing, whatever the template says.
func checkAgainst(r api.InspectionRecord, c templates.Content) error {
	zones := map[uuid.UUID]bool{}
	answers := make(map[uuid.UUID]api.InspectionAnswer, len(r.Answers))
	for _, a := range r.Answers {
		if _, ok := answers[a.ComponentId]; ok {
			return users.InvalidError(fmt.Sprintf("the component %s has two answers", a.ComponentId))
		}
		answers[a.ComponentId] = a
	}
	var missing UnfinishedError
	for _, z := range c.Zones {
		zones[z.ID] = true
		for _, component := range z.Components {
			add := func(part api.MissingPart) {
				missing = append(missing, api.MissingFromInspection{
					ZoneId: z.ID, ZoneName: z.Name, ComponentId: component.ID, ComponentName: component.Name, Missing: part,
				})
			}
			a, ok := answers[component.ID]
			if !ok {
				add(api.MissingPartAnswer)
				continue
			}
			delete(answers, component.ID)
			if !slices.Contains(component.AllowedAnswers, string(a.Result)) {
				return users.InvalidError(fmt.Sprintf("the template does not allow the answer %s for %q", a.Result, component.Name))
			}
			if a.Defect == nil {
				continue
			}
			if isBlank(a.Defect.Note) {
				add(api.MissingPartNote)
			}
			if component.DefectNeedsPhoto && len(a.Defect.PhotoIds) == 0 {
				add(api.MissingPartPhoto)
			}
		}
	}
	for id := range answers {
		return users.InvalidError(fmt.Sprintf("the template version has no component %s", id))
	}
	for _, s := range r.Scans {
		if !zones[s.ZoneId] {
			return users.InvalidError(fmt.Sprintf("the template version has no zone %s", s.ZoneId))
		}
	}
	if len(missing) > 0 {
		return missing
	}
	return nil
}

// unscanned returns the zones that need a scan and have none, not even a failed one.
func unscanned(r api.InspectionRecord, c templates.Content) []uuid.UUID {
	ids := []uuid.UUID{}
	for _, z := range c.Zones {
		if z.RequiresScan && !slices.ContainsFunc(r.Scans, func(s api.ZoneScan) bool { return s.ZoneId == z.ID }) {
			ids = append(ids, z.ID)
		}
	}
	return ids
}
