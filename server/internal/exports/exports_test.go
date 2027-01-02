// SPDX-License-Identifier: AGPL-3.0-or-later

package exports

import (
	"bytes"
	"compress/zlib"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/defects"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/inspections"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/spreadsheet"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/templates"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/verdict"
)

var update = flag.Bool("update", false, "write the sample files again")

// maker makes sample records, always the same ones.
type maker struct {
	last    byte
	history history
	driver  uuid.UUID
	mia     uuid.UUID
	ona     uuid.UUID
}

func (m *maker) id() uuid.UUID {
	m.last++
	return uuid.UUID{1, 0x9b, 0x61, 0, 0, 0, 0x70, 0, 0x80, 15: m.last}
}

func newMaker() *maker {
	m := &maker{history: history{now: map[uuid.UUID]values{}, past: map[uuid.UUID][]past{}}}
	person := func(name string) uuid.UUID {
		id := m.id()
		m.history.now[id] = values{Name: name}
		return id
	}
	m.driver, m.mia, m.ona = person("José Núñez-Świątek"), person("Mia Çelik"), person("Oña Łukasiewicz")
	return m
}

var (
	start    = time.Date(2026, 12, 1, 23, 10, 0, 0, time.UTC)
	longNote = strings.TrimSpace(strings.Repeat("The crack runs from the lower bolt to the edge, and it got longer since the last trip. ", 23))
	longWord = strings.Repeat("Bremsschlauchverschraubung", 40)
)

// report returns an inspection of 5 zones with 8 components each.
func (m *maker) report(at time.Time, kind api.InspectionType, rules api.RuleSet, found int, note func(int) string) report {
	zone, err := time.LoadLocation("America/Chicago")
	if err != nil {
		panic(err)
	}
	r := report{
		Template: inspections.Template{Number: 4, RuleSet: rules},
		Vehicle:  values{UnitNumber: "T-104", VIN: "1FUJGLDR5CLBP8834", Plate: "ÅÄÖ 104"},
		Type:     "Tractor", Site: "Côte-des-Neiges", Zone: zone, Matches: true,
	}
	r.InspectionType, r.TimeZone, r.CompletedAt, r.ReceivedAt = kind, zone.String(), at, at.Add(4*time.Minute)
	r.RecordSHA256 = strings.Repeat("5e8d", 16)
	r.Record = api.InspectionRecord{Id: m.id(), Signature: api.InspectionSignature{
		SignerId: m.driver, SignedAt: at.Add(-10 * time.Minute), Statement: "I inspected this vehicle as recorded above.",
	}}
	r.Level = new(api.ScanVerdictUnverified)
	scan := func(method api.ScanMethod, v api.ScanVerdict, reasons, flags []string) {
		z := r.Template.Content.Zones[len(r.Template.Content.Zones)-1]
		s := api.ZoneScan{Id: m.id(), ZoneId: z.ID, Method: method}
		if method == api.ScanMethodNone {
			s.PhotoIds = []uuid.UUID{m.id()}
		}
		r.Record.Scans = append(r.Record.Scans, s)
		r.Verdicts = append(r.Verdicts, api.ScanVerdictDetail{ScanId: s.Id, ScannedAt: at.Add(-5 * time.Minute), Verdict: v, Reasons: reasons, Flags: flags})
	}
	for i, name := range []string{"Cab", "Front", "Driver side", "Rear and coupling", "Passenger side"} {
		z := templates.Zone{ID: m.id(), Name: name, RequiresScan: i > 0}
		for j, part := range []string{"Lights and reflectors", "Tires", "Wheels, rims and lug nuts", "Brake hoses", "Mirrors", "Steps and handholds", "Mud flaps", "Leaks under the vehicle"} {
			c := templates.Component{ID: m.id(), Name: part}
			a := api.InspectionAnswer{Id: m.id(), ComponentId: c.ID, Result: api.AnswerResultOk}
			if n := i*8 + j; n < found {
				a.Result = api.AnswerResultDefect
				a.Defect = &api.ReportedDefect{Id: m.id(), Note: note(n)}
				if n%3 == 0 {
					a.Defect.PhotoIds = []uuid.UUID{m.id()}
				}
				if n == 1 {
					a.Defect.NoPhotoReason = new(api.NoPhotoReasonCameraBroken)
				}
			} else if j == 7 {
				a.Result = api.AnswerResultNotApplicable
			}
			z.Components, r.Record.Answers = append(z.Components, c), append(r.Record.Answers, a)
		}
		r.Template.Content.Zones = append(r.Template.Content.Zones, z)
		switch i {
		case 1:
			scan(api.ScanMethodNfcSecure, api.ScanVerdictStrong, nil, nil)
		case 2:
			scan(api.ScanMethodQr, api.ScanVerdictRejected, []string{verdict.WrongZone}, []string{verdict.ClockSkew})
			scan(api.ScanMethodQr, api.ScanVerdictBasic, nil, []string{verdict.ClockSkew})
		case 3:
			scan(api.ScanMethodNone, api.ScanVerdictUnverified, []string{"tag_unreadable"}, nil)
		}
	}
	for i, d := range r.reported() {
		d.Tracked = m.tracked(d, r, i%4)
		for range d.Tracked.Certifications {
			d.Matches = append(d.Matches, true)
		}
		r.Defects = append(r.Defects, d)
	}
	return r
}

// tracked says what became of a defect: nothing, a repair, a repair and a review, or a repair that
// did not last.
func (m *maker) tracked(d defect, r report, story int) defects.Detail {
	t := defects.Detail{Defect: defects.Defect{ID: d.Report.Id, State: defects.State{Status: api.DefectStatusOpen, Severity: api.DefectSeveritySafety}, ReportedAt: r.CompletedAt}}
	at := r.ReceivedAt
	add := func(e defects.Event) {
		e.At, e.Number = at, int32(len(t.Events)+1)
		t.Events = append(t.Events, e)
		at = at.Add(47 * time.Minute)
	}
	add(defects.Event{Kind: api.DefectEventKindReported, ActorID: &m.driver, Text: &d.Report.Note, NoPhotoReason: d.Report.NoPhotoReason, Status: &t.Status, Severity: &t.Severity})
	if story == 0 {
		return t
	}
	hours, meter, unit := 1.5, 120345.6, api.MeterUnitMi
	add(defects.Event{Kind: api.DefectEventKindWorkRecorded, ActorID: &m.mia, Text: new("Replaced the hose and bled the brakes."), Work: &api.DefectWork{
		Parts: []api.DefectPart{{Name: "Hose Ø 10 mm", Quantity: 2}}, LaborHours: &hours, MeterReading: &meter, MeterUnit: &unit,
	}})
	c := defects.Certification{
		ID: m.id(), Revision: 2, Kind: api.CertificationKindRepaired, SignerID: m.ona, SignedAt: at,
		Statement: "I certify that the defect described in this record has been repaired.", RecordSHA256: strings.Repeat("0a1b", 16),
	}
	if story == 2 {
		c.Kind, c.Reason, c.Statement = api.CertificationKindRepairUnnecessary, new("Only dirt"), "I certify that repair of the defect described in this record is unnecessary, for the reason I gave."
	}
	t.Certifications = []defects.Certification{c}
	add(defects.Event{Kind: api.DefectEventKindStatusChanged, ActorID: &m.ona, Status: new(api.DefectStatusResolved), CertificationID: &c.ID})
	t.Status = api.DefectStatusResolved
	switch story {
	case 2:
		add(defects.Event{Kind: api.DefectEventKindStatusChanged, Status: new(api.DefectStatusClosed)})
		t.Status = api.DefectStatusClosed
	case 3:
		add(defects.Event{Kind: api.DefectEventKindStatusChanged, ActorID: &m.mia, Status: new(api.DefectStatusOpen), Text: new("It leaks again.")})
		t.Status = api.DefectStatusOpen
	}
	return t
}

func (m *maker) finish(r report) report {
	r.Amendments = []inspections.Amendment{{ID: m.id(), AuthorID: m.mia, CreatedAt: r.ReceivedAt.Add(time.Hour), Text: "It was the right low beam.\nThe left one is fine."}}
	v := inspections.ReportReview{RecordSHA256: strings.Repeat("c0de", 16), ReceivedAt: r.ReceivedAt.Add(12 * time.Hour), ReviewedAt: r.ReceivedAt.Add(12 * time.Hour)}
	v.Record = api.ReportReviewRecord{SignerId: m.driver, SignedAt: v.ReviewedAt, FleetSyncedAt: v.ReviewedAt.Add(-time.Minute), Statement: "I reviewed the last report of this vehicle."}
	v.Record.AmendmentIds = []uuid.UUID{r.Amendments[0].ID}
	for _, d := range r.Defects {
		v.Record.Defects = append(v.Record.Defects, api.ReviewedDefect{Id: d.Tracked.ID})
	}
	v.Record.Defects = append(v.Record.Defects, api.ReviewedDefect{Id: m.id()})
	r.Reviews = []review{{v, true}}
	return r
}

// crowded is one inspection with 30 defects, long notes and accents.
func crowded() document {
	m := newMaker()
	r := m.report(start, api.InspectionTypePostTrip, api.RuleSetFmcsa396, 30, func(i int) string {
		switch i {
		case 0:
			return longNote
		case 1:
			return longWord
		case 2:
			return "Première ligne : fêlé, œil cassé\n\n\tDruhý řádek: žluťoučký kůň\r\nTrzeci wiersz: zażółć gęślą jaźń"
		}
		return fmt.Sprintf("Problem %d: loose, and it rattles", i+1)
	})
	return document{Org: "Transports Bélanger & Fils", Reports: []report{m.finish(r)}, history: m.history}
}

// month is an export of a vehicle with one inspection of each sort.
func month() document {
	m := newMaker()
	note := func(i int) string { return []string{"Left low beam is out", "=HYPERLINK(\"https://example.com\")"}[i] }
	d := document{Org: "Transports Bélanger & Fils", history: m.history, Reports: []report{
		m.finish(m.report(start, api.InspectionTypePostTrip, api.RuleSetFmcsa396, 2, note)),
		m.report(start.AddDate(0, 0, 1), api.InspectionTypePreTrip, api.RuleSetFmcsa396, 1, note),
		m.report(start.AddDate(0, 0, 2), api.InspectionTypePostTrip, api.RuleSetFmcsa396, 0, note),
		m.report(start.AddDate(0, 0, 3), api.InspectionTypePreShift, api.RuleSetNone, 0, note),
	}}
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	d.Span = &span{From: from, To: from.AddDate(0, 0, 30), Vehicle: d.Reports[0].Vehicle}
	return d
}

// The files in testdata show people what exports look like. If a change to them is meant, run
// `go test ./internal/exports -update`, and look at the new ones.
func TestSamples(t *testing.T) {
	for name, make := range map[string]func() ([]byte, error){
		"inspection-30-defects.pdf": func() ([]byte, error) { return writePDF(crowded()) },
		"vehicle-month.pdf":         func() ([]byte, error) { return writePDF(month()) },
		"vehicle-month.csv":         func() ([]byte, error) { return writeCSV(month()) },
	} {
		t.Run(name, func(t *testing.T) {
			got, err := make()
			if err != nil {
				t.Fatal(err)
			}
			if again, err := make(); err != nil || !bytes.Equal(again, got) {
				t.Errorf("the same document gave another file, error %v", err)
			}
			path := filepath.Join("testdata", name)
			if *update {
				if err := os.WriteFile(path, got, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.EqualFunc(unpacked(t, got), unpacked(t, want), bytes.Equal) {
				t.Error("this differs from the sample file; if that is meant, run the test with -update")
			}
		})
	}
}

// unpacked returns the content of a file, without how it is compressed, which can change with
// the version of Go.
func unpacked(t *testing.T, file []byte) [][]byte {
	t.Helper()
	if !bytes.HasPrefix(file, []byte("%PDF")) {
		return [][]byte{file}
	}
	var found [][]byte
	for _, stream := range regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`).FindAllSubmatch(file, -1) {
		r, err := zlib.NewReader(bytes.NewReader(stream[1]))
		if err != nil { // it is not compressed
			found = append(found, stream[1])
			continue
		}
		content, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		found = append(found, content)
	}
	return found
}

// placed is a line of text on a page. Its place is measured from the bottom left.
type placed struct {
	page           int
	x, y, size     float64
	weight, string string
}

var (
	pageContent = regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`)
	operation   = regexp.MustCompile(`(?s)/F(\w+) ([\d.]+) Tf|BT ([\d.-]+) ([\d.-]+) Td \(((?:[^\\)]|\\.)*)\) ?Tj`)
	escaped     = regexp.MustCompile(`(?s)\\(.)`)
)

func lines(t *testing.T, d document) []placed {
	t.Helper()
	file, w, err := draw(d, false)
	if err != nil {
		t.Fatal(err)
	}
	w.SetFont(font, "B", 10)
	var found []placed
	fonts := map[string]string{} // weight by ID; the first one used is the small one in the header
	for i, page := range pageContent.FindAllSubmatch(file, w.PageCount()) {
		var size float64
		var weight string
		for _, m := range operation.FindAllSubmatch(page[1], -1) {
			if len(m[1]) > 0 {
				id := string(m[1])
				if _, ok := fonts[id]; !ok {
					fonts[id] = []string{"", "B"}[len(fonts)]
				}
				weight = fonts[id]
				size, _ = strconv.ParseFloat(string(m[2]), 64)
				continue
			}
			x, _ := strconv.ParseFloat(string(m[3]), 64)
			y, _ := strconv.ParseFloat(string(m[4]), 64)
			raw := escaped.ReplaceAllFunc(m[5], func(b []byte) []byte {
				if b[1] == 'r' {
					return []byte{'\r'}
				}
				return b[1:]
			})
			units := make([]uint16, len(raw)/2)
			for i := range units {
				units[i] = uint16(raw[2*i])<<8 | uint16(raw[2*i+1])
			}
			found = append(found, placed{i + 1, x, y, size, weight, string(utf16.Decode(units))})
		}
	}
	for i, l := range found {
		if width := w.width(style{weight: l.weight, size: l.size}, l.string); l.x < margin-.1 || l.x+width > pageWidth-margin+.1 {
			t.Errorf("page %d: %q sticks out, from %.0f to %.0f", l.page, l.string, l.x, l.x+width)
		}
		if l.y < 20 || l.y > pageHeight-20 {
			t.Errorf("page %d: %q is at height %.0f", l.page, l.string, l.y)
		}
		for _, other := range found[:i] {
			if l.page == other.page && l.x == other.x && l.y < other.y && other.y-l.y < l.size {
				t.Errorf("page %d: %q covers %q", l.page, l.string, other.string)
			}
		}
	}
	return found
}

func joined(all []placed, between string) string {
	var out []string
	for _, l := range all {
		out = append(out, l.string)
	}
	return strings.Join(out, between)
}

func TestLongNotesManyDefectsAndAccents(t *testing.T) {
	all := lines(t, crowded())
	whole := strings.Join(strings.Fields(joined(all, " ")), " ")
	for _, want := range []string{
		"30. Rear and coupling: Steps and handholds", "José Núñez-Świątek", "Mia Çelik", "Oña Łukasiewicz", "ÅÄÖ 104",
		"Première ligne : fêlé, œil cassé", "Druhý řádek: žluťoučký kůň", "Trzeci wiersz: zażółć gęślą jaźń", "It was the right low beam.",
	} {
		if !strings.Contains(whole, want) {
			t.Errorf("the PDF lacks %q", want)
		}
	}
	// The long notes run over lines, and beside labels.
	var words, letters strings.Builder
	for _, l := range all {
		if l.x > margin+indent+labelWidth && l.size == bodyStyle.size {
			words.WriteString(l.string + " ")
			letters.WriteString(l.string)
		}
	}
	if got := strings.Count(words.String(), longNote); got != 2 { // the note, and in the history
		t.Errorf("the long note is there %d times, want 2", got)
	}
	if got := strings.Count(letters.String(), longWord); got != 2 {
		t.Errorf("the long word is there %d times, want 2", got)
	}
	if strings.Contains(whole, text("replaced")) {
		t.Error("nothing was replaced, but the PDF says so")
	}
}

func TestPrintable(t *testing.T) {
	for given, want := range map[string]string{
		"Jose\u0301":            "José", // the accent is a character of its own
		"Nguye\u0302\u0303n":    "Nguyen",
		"brake \U0001f600 漢":    "brake ? ?",
		"a\u200bb\u202ec\ufeff": "abc",
		"a\tb\r\nc\rd":          "a b\nc\nd",
		"\ue000\ue001":          "??",
		"Привет, Ελλάδα":        "Привет, Ελλάδα",
		"x\u0336":               "x",
	} {
		d := document{Org: given, Span: &span{Vehicle: values{UnitNumber: "T-1"}}}
		found := lines(t, d)
		if !slices.ContainsFunc(found, func(l placed) bool {
			return l.string == strings.ReplaceAll(want, "\n", " ") || strings.HasPrefix(want, l.string+"\n")
		}) {
			t.Errorf("%q: found %q, want %q", given, joined(found, "|"), want)
		}
	}
	d := document{Org: "漢", Span: &span{Vehicle: values{UnitNumber: "T-1"}}}
	if !strings.Contains(joined(lines(t, d), " "), "A question mark can stand for") {
		t.Error("the PDF does not say that a character was replaced")
	}
}

func TestBasis(t *testing.T) {
	m := newMaker()
	for _, test := range []struct {
		kind    api.InspectionType
		rules   api.RuleSet
		defects int
		text    string
	}{
		{api.InspectionTypePostTrip, api.RuleSetFmcsa396, 1, "basis.federal"},
		{api.InspectionTypePostTrip, api.RuleSetFmcsa396, 0, "basis.no_defects"},
		{api.InspectionTypePreTrip, api.RuleSetFmcsa396, 1, "basis.pre_trip"},
		{api.InspectionTypePreTrip, api.RuleSetNone, 1, "basis.other"},
		{api.InspectionTypePostTrip, api.RuleSetNone, 1, "basis.other"},
		{api.InspectionTypePreShift, api.RuleSetNone, 1, "basis.other"},
		{api.InspectionTypePreShift, api.RuleSetFmcsa396, 1, "basis.other"},
	} {
		r := m.report(start, test.kind, test.rules, test.defects, func(int) string { return "Broken" })
		all := lines(t, document{Org: "Org", Reports: []report{r}, history: m.history})
		federal, policy := 0, 0
		for _, l := range all {
			switch l.string {
			case text("part.federal"):
				federal++
			case text("part.policy"):
				policy++
			}
		}
		whole, want := joined(all, " "), text(test.text, "federal", text("part.federal"), "policy", text("part.policy"))
		if !strings.Contains(whole, want) || !strings.Contains(whole, text("basis.limits")) {
			t.Errorf("%+v: the PDF lacks the text", test)
		}
		if isFederal := test.text == "basis.federal"; isFederal && (federal != 6 || policy != 1) || !isFederal && (federal != 0 || policy != 7) {
			t.Errorf("%+v: %d parts are marked as federal, and %d as policy", test, federal, policy)
		}
	}
}

func TestChangedRecordsAreReported(t *testing.T) {
	d := month()
	d.Reports = d.Reports[:1]
	if strings.Contains(joined(lines(t, d), " "), "Warning") {
		t.Error("the PDF warns about a record that did not change")
	}
	d.Reports[0].Matches, d.Reports[0].Defects[1].Matches[0], d.Reports[0].Reviews[0].Matches = false, false, false
	if got := strings.Count(joined(lines(t, d), " "), "Warning: the stored record"); got != 3 {
		t.Errorf("%d warnings, want 3", got)
	}
}

func TestCSVIsSafe(t *testing.T) {
	d := month()
	const formula = "=cmd|' /C calc'!A0"
	for id := range d.history.now {
		d.history.now[id] = values{Name: formula}
	}
	r := &d.Reports[0]
	r.Vehicle, r.Type, r.Site = values{UnitNumber: "+1", VIN: "-1", SerialNumber: "@1", Plate: "\t=1"}, formula, "\r=1"
	r.Record.Signature.Statement = formula
	for i := range r.Template.Content.Zones {
		z := &r.Template.Content.Zones[i]
		z.Name = formula
		for j := range z.Components {
			z.Components[j].Name = formula
		}
	}
	file, err := writeCSV(d)
	if err != nil {
		t.Fatal(err)
	}
	content, ok := bytes.CutPrefix(file, []byte(spreadsheet.ByteOrderMark))
	if !ok {
		t.Error("the file has no byte order mark")
	}
	rows, err := csv.NewReader(bytes.NewReader(content)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1+4*40 {
		t.Errorf("%d rows, want a header and one for each answer", len(rows))
	}
	quoted := 0
	for _, row := range rows {
		for i, cell := range row {
			if strings.HasPrefix(cell, "'") {
				quoted++
			} else if spreadsheet.Neutralize(cell) != cell {
				t.Errorf("column %s has %q", rows[0][i], cell)
			}
		}
	}
	if quoted < 40*8 {
		t.Errorf("only %d cells were made safe", quoted)
	}
}

func TestHistory(t *testing.T) {
	id := uuid.New()
	h := history{now: map[uuid.UUID]values{id: {Name: "C"}}, past: map[uuid.UUID][]past{id: {{start, values{Name: "A"}}, {start.Add(time.Hour), values{Name: "B"}}}}}
	for after, want := range map[time.Duration]string{-time.Second: "A", 0: "B", time.Minute: "B", time.Hour: "C"} {
		if got := h.name(id, start.Add(after)); got != want {
			t.Errorf("after %v the name is %q, want %q", after, got, want)
		}
	}
}

// Every name that is put together from a value of the API must have a text.
func TestTexts(t *testing.T) {
	var raw map[string]string
	if err := json.Unmarshal(english, &raw); err != nil {
		t.Fatal(err)
	}
	want := func(prefix string, names ...string) {
		for _, name := range names {
			if raw[prefix+name] == "" {
				t.Errorf("en.json lacks %s%s", prefix, name)
			}
		}
	}
	want("inspection_type.", "pre_trip", "post_trip", "pre_shift")
	want("severity.", "safety", "minor")
	want("status.", "open", "in_progress", "waiting_parts", "resolved", "closed")
	want("answer.", "ok", "defect", "not_applicable")
	want("method.", "nfc_secure", "nfc_plain", "qr", "none")
	want("verdict.", "pending", "strong", "basic", "unverified", "rejected", "none")
	want("reason.", "tag_missing", "tag_unreadable", "phone_no_nfc", "other",
		verdict.UnknownTag, verdict.WrongZone, verdict.RetiredTag, verdict.BadCode, verdict.Replay)
	want("no_photo.", "camera_broken", "camera_blocked", "other")
	want("flag.", verdict.CounterOrder, verdict.ClockSkew, verdict.SecureTagBasicScan)
	want("certification.", "repaired", "repair_unnecessary")
	want("meter.", "mi", "km", "h")
	want("event.", "reported", "still_present", "commented", "work_recorded")

	// And every name in the code.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`\b(text|counted|add)\("([a-z_.]+)"[,)]`).FindAllSubmatch(content, -1) {
			if string(m[1]) == "counted" {
				want(string(m[2]), ".one", ".other")
			} else {
				want("", string(m[2]))
			}
		}
	}
}

func TestFileName(t *testing.T) {
	if got := fileName("Pre-trip Å/B:\n\"1\" 2026-12-28", "pdf"); got != "Pre-trip Å-B---1- 2026-12-28.pdf" {
		t.Errorf("the name is %q", got)
	}
}
