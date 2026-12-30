// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"bytes"
	"compress/zlib"
	"encoding/csv"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/exports"
)

const exportsPath = "/api/v1/exports"

// The clock of a garage starts on December 27, 2026.
const (
	exportFrom = "2026-12-01"
	exportTo   = "2026-12-31"
)

func filePath(id uuid.UUID) string { return exportsPath + "/" + id.String() + "/file" }
func pdfPath(id uuid.UUID) string  { return inspectionPath(id) + "/pdf" }

func exportBody(v api.Vehicle, format, from, to string) string {
	return fmt.Sprintf(`{"vehicle_id":%q,"format":%q,"from_day":%q,"to_day":%q}`, v.Id, format, from, to)
}

func (o office) export(format, from, to string) api.Export {
	o.Helper()
	return decode[api.Export](o.T, send(o.T, o.s, o.manager, http.MethodPost, exportsPath, exportBody(o.truck, format, from, to)), http.StatusAccepted)
}

func (o office) listed(query string) []api.Export {
	o.Helper()
	return decode[api.ExportList](o.T, send(o.T, o.s, o.manager, http.MethodGet, exportsPath+query, ""), http.StatusOK).Items
}

func (o office) worker() exports.Worker { return exports.Worker{Store: o.s.exports()} }

// makeFile runs the job of an export for the nth time.
func (o office) makeFile(id uuid.UUID, attempt int) error {
	o.Helper()
	args := fmt.Appendf(nil, `{"org_id":%q,"export_id":%q}`, o.admin.OrgID, id)
	return work(o, o.worker(), queued{Args: args, Attempt: attempt, MaxAttempts: 3})
}

func (o office) clean() {
	o.Helper()
	if err := work(o, exports.Cleaner{Store: o.s.exports(), Logger: slog.New(slog.DiscardHandler)}, queued{Args: []byte("{}")}); err != nil {
		o.Fatal(err)
	}
}

// download returns a file and its name.
func (o office) download(target, mediaType string) (content []byte, name string) {
	o.Helper()
	rec := send(o.T, o.s, o.manager, http.MethodGet, target, "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != mediaType {
		o.Fatalf("GET %s = %d, %s", target, rec.Code, rec.Header().Get("Content-Type"))
	}
	kind, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	if err != nil || kind != "attachment" {
		o.Errorf("Content-Disposition: %q, error %v", rec.Header().Get("Content-Disposition"), err)
	}
	return rec.Body.Bytes(), params["filename"]
}

// exported makes an export and returns its file.
func (o office) exported(format, mediaType string) (content []byte, name string) {
	o.Helper()
	e := o.export(format, exportFrom, exportTo)
	if err := o.makeFile(e.Id, 1); err != nil {
		o.Fatal(err)
	}
	return o.download(filePath(e.Id), mediaType)
}

// wantInPDF makes sure that each text is on one line of a PDF.
func (o office) wantInPDF(file []byte, want ...string) {
	o.Helper()
	var all []byte
	for _, stream := range regexp.MustCompile(`(?s)stream\n(.*?)\nendstream`).FindAllSubmatch(file, -1) {
		if r, err := zlib.NewReader(bytes.NewReader(stream[1])); err == nil {
			content, _ := io.ReadAll(r)
			all = append(all, content...)
		}
	}
	for _, line := range want {
		var encoded []byte
		for _, unit := range utf16.Encode([]rune(line)) {
			encoded = append(encoded, byte(unit>>8), byte(unit))
		}
		if !bytes.Contains(all, encoded) {
			o.Errorf("the PDF lacks %q", line)
		}
	}
}

// handled submits an inspection with a defect that was repaired, certified and reviewed, and with
// an amendment.
func (o office) handled() uuid.UUID {
	o.Helper()
	sub, d := o.broken("=1+1 on the frêin")
	o.submit(sub)
	o.apply(o.mechanic, d.Id, "work", `,"description":"New hose","parts":[{"name":"Hose","quantity":2}]`)
	o.apply(o.certifier(), d.Id, "certifications", repaired)
	decode[api.Amendment](o.T, send(o.T, o.s, o.manager, http.MethodPost, inspectionPath(sub.Record.Id)+"/amendments", `{"text":"It was the left one"}`), http.StatusCreated)
	report := o.lastReport(o.truck)
	r := o.signedReview(o.truck, sub.Record.Id, seen(report)...)
	r.Record.AmendmentIds = each(report.LastReport.Amendments, func(a api.Amendment) uuid.UUID { return a.Id })
	decode[api.ReportReview](o.T, o.putReview(o.driver, r), http.StatusOK)
	return sub.Record.Id
}

func TestExportsHaveTheWholeRecord(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	id := o.handled()
	inspection := decode[api.Inspection](t, send(t, o.s, o.manager, http.MethodGet, inspectionPath(id), ""), http.StatusOK)

	single, name := o.download(pdfPath(id), "application/pdf")
	if want := "Pre-trip T-1 2026-12-27.pdf"; name != want {
		t.Errorf("the file is named %q, want %q", name, want)
	}
	combined, name := o.exported("pdf", "application/pdf")
	if want := "Inspections T-1 2026-12-01 to 2026-12-31.pdf"; name != want {
		t.Errorf("the file is named %q, want %q", name, want)
	}
	for _, file := range [][]byte{single, combined} {
		o.wantInPDF(file, "Example Freight", "T-1", "SN-1", "North", "Sam", "Company policy", "1. Front: Truck", "=1+1 on the frêin", "New hose",
			"Closed: certified, and reviewed by a driver", "It was the left one", "I reviewed the last report.", inspection.RecordSha256, "The stored record still has this hash.")
	}

	file, _ := o.exported("csv", "text/csv")
	rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(file, []byte("\ufeff")))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if want := 1 + len(inspection.Record.Answers); len(rows) != want {
		t.Fatalf("%d rows, want %d", len(rows), want)
	}
	cell := func(column string) string { return rows[1][slices.Index(rows[0], column)] }
	for column, want := range map[string]string{
		"inspection_id": id.String(), "unit_number": "T-1", "driver": "Sam", "answer": "Defect", "basis": "Company policy",
		"defect_note": "'=1+1 on the frêin", "record_sha256": inspection.RecordSha256, "record_matches_hash": "yes",
	} {
		if got := cell(column); got != want {
			t.Errorf("%s is %q, want %q", column, got, want)
		}
	}
	for _, column := range []string{"certifications", "driver_reviews", "amendments"} {
		if cell(column) == "" {
			t.Errorf("%s is empty", column)
		}
	}
}

func TestExportingAgainGivesTheSameFile(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	id := o.handled()
	all := func() [][]byte {
		single, _ := o.download(pdfPath(id), "application/pdf")
		combined, _ := o.exported("pdf", "application/pdf")
		sheet, _ := o.exported("csv", "text/csv")
		return [][]byte{single, combined, sheet}
	}
	before := all()

	// Names that change later do not change what was recorded.
	o.clock.Advance(40 * 24 * time.Hour)
	o.s.WebhookNetwork = localNetwork
	other := addSite(t, o.s, o.admin, "South")
	o.change(o.truck, fmt.Sprintf(`{"unit_number":"T-99","plate":"NEW","site_id":%q}`, other.Id))
	for target, body := range map[string]string{
		userPath(o.driver.UserID):            `{"name":"Samuel"}`,
		userPath(o.mechanic.UserID):          `{"name":"Maximilian"}`,
		sitesPath + "/" + o.site.Id.String(): `{"name":"Far North","time_zone":"Europe/Berlin"}`,
		typesPath + "/" + o.kind.Id.String(): `{"name":"Truck"}`,
	} {
		if rec := send(t, o.s, o.admin, http.MethodPatch, target, body); rec.Code != http.StatusOK {
			t.Fatalf("PATCH %s = %d: %s", target, rec.Code, rec.Body)
		}
	}
	for i, after := range all() {
		if !bytes.Equal(before[i], after) {
			t.Errorf("file %d changed", i)
		}
	}

	decode[api.Amendment](t, send(t, o.s, o.manager, http.MethodPost, inspectionPath(id)+"/amendments", `{"text":"One more"}`), http.StatusCreated)
	for i, after := range all() {
		if bytes.Equal(before[i], after) {
			t.Errorf("file %d lacks the new amendment", i)
		}
	}
}

func TestExportOfDays(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	first := o.finished()
	o.submit(first)
	o.clock.Advance(48 * time.Hour)
	second := o.finished()
	o.submit(second)
	for days, want := range map[[2]string]int{
		{exportFrom, exportTo}:       2,
		{"2026-12-27", "2026-12-27"}: 1,
		{"2026-12-28", "2026-12-28"}: 0,
		{"2026-12-28", "2026-12-29"}: 1,
	} {
		for _, format := range []string{"pdf", "csv"} {
			e := o.export(format, days[0], days[1])
			if err := o.makeFile(e.Id, 1); err != nil {
				t.Fatal(err)
			}
			got := o.listed("?limit=1")[0]
			if got.Id != e.Id || got.Status != api.ExportStatusReady || got.Inspections == nil || *got.Inspections != want {
				t.Errorf("%s of %v: %+v, want %d inspections", format, days, got, want)
			}
		}
	}
}

func TestExportExpires(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	o.submit(o.finished())
	e := o.export("pdf", exportFrom, exportTo)
	if e.Status != api.ExportStatusPending || e.ExpiresAt != nil || e.RequestedBy != o.manager.UserID {
		t.Errorf("the new export is %+v", e)
	}
	wantProblem(t, send(t, o.s, o.manager, http.MethodGet, filePath(e.Id), ""), http.StatusConflict, "export_not_ready")
	if err := o.makeFile(e.Id, 1); err != nil {
		t.Fatal(err)
	}
	ready := o.listed("")
	if len(ready) != 1 || ready[0].ExpiresAt == nil || !ready[0].ExpiresAt.Equal(o.clock.Now().Add(24*time.Hour)) {
		t.Fatalf("the list is %+v", ready)
	}

	o.clock.Advance(24*time.Hour - time.Second)
	o.clean()
	o.download(filePath(e.Id), "application/pdf")
	o.clock.Advance(time.Second)
	gone := func(when string) {
		t.Helper()
		wantProblem(t, send(t, o.s, o.manager, http.MethodGet, filePath(e.Id), ""), http.StatusGone, "export_expired")
		if got := o.listed(""); len(got) != 0 {
			t.Errorf("%s: the list still has %+v", when, got)
		}
	}
	gone("before the file is deleted")
	o.clean()
	gone("after that")
	if got := o.count("exports WHERE content IS NOT NULL"); got != 0 {
		t.Errorf("%d files are left", got)
	}
	o.clock.Advance(31 * 24 * time.Hour)
	o.clean()
	wantProblem(t, send(t, o.s, o.manager, http.MethodGet, filePath(e.Id), ""), http.StatusNotFound, "not_found")
}

func TestExportThatFails(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	sub := o.finished()
	o.submit(sub)
	e := o.export("pdf", exportFrom, exportTo)
	o.asOwner("ALTER TABLE inspections RENAME TO hidden")
	for attempt := 1; attempt <= 3; attempt++ {
		if err := o.makeFile(e.Id, attempt); err == nil {
			t.Fatal("there is no error")
		}
		want := api.ExportStatusPending
		if attempt == 3 {
			want = api.ExportStatusFailed
		}
		if got := o.listed("")[0].Status; got != want {
			t.Errorf("after try %d the export is %s, want %s", attempt, got, want)
		}
	}
	o.asOwner("ALTER TABLE hidden RENAME TO inspections")
	wantProblem(t, send(t, o.s, o.manager, http.MethodGet, filePath(e.Id), ""), http.StatusConflict, "export_not_ready")

	// An export whose job got lost does not stay pending.
	lost := o.export("csv", exportFrom, exportTo)
	o.clock.Advance(25 * time.Hour)
	o.clean()
	if got := o.listed(""); len(got) != 1 || got[0].Id != lost.Id || got[0].Status != api.ExportStatusFailed {
		t.Errorf("the list is %+v", got)
	}
	// A job that comes back late changes nothing.
	if err := o.makeFile(lost.Id, 1); err != nil || o.listed("")[0].Status != api.ExportStatusFailed {
		t.Errorf("error %v, the list is %+v", err, o.listed(""))
	}
}

func TestInvalidExports(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	for _, body := range []string{
		`{}`,
		exportBody(o.truck, "docx", exportFrom, exportTo),
		exportBody(o.truck, "pdf", exportTo, exportFrom),
		exportBody(o.truck, "pdf", "2026-02-30", exportTo),
		exportBody(o.truck, "pdf", "0001-01-01", "0001-01-02"),
		exportBody(o.truck, "pdf", "2025-12-01", "2026-12-02"), // 367 days
	} {
		wantProblem(t, send(t, o.s, o.manager, http.MethodPost, exportsPath, body), http.StatusBadRequest, "bad_request")
	}
	wantProblem(t, send(t, o.s, o.manager, http.MethodPost, exportsPath, exportBody(api.Vehicle{Id: newID()}, "pdf", exportFrom, exportTo)), http.StatusNotFound, "not_found")
	if got := o.count("exports"); got != 0 {
		t.Errorf("%d exports, want 0", got)
	}
	o.export("pdf", "2025-12-01", "2026-12-01") // 366 days
}

func TestListExports(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	var want []uuid.UUID
	for range 3 {
		want = append(want, o.export("csv", exportFrom, exportTo).Id)
	}
	slices.Reverse(want)
	id := func(e api.Export) uuid.UUID { return e.Id }
	page := decode[api.ExportList](t, send(t, o.s, o.admin, http.MethodGet, exportsPath+"?limit=2", ""), http.StatusOK)
	if got := each(page.Items, id); !slices.Equal(got, want[:2]) || page.NextCursor == nil {
		t.Fatalf("the first page is %+v, want %v", page, want[:2])
	}
	if got := each(o.listed("?cursor="+*page.NextCursor), id); !slices.Equal(got, want[2:]) {
		t.Errorf("the second page is %v, want %v", got, want[2:])
	}
	if got := each(o.listed("?vehicle_id="+o.truck.Id.String()), id); !slices.Equal(got, want) {
		t.Errorf("the vehicle has %v, want %v", got, want)
	}
	if got := o.listed("?vehicle_id=" + newID().String()); len(got) != 0 {
		t.Errorf("another vehicle has %+v", got)
	}
	if got := o.count("audit_entries WHERE action = 'export.created' AND target_kind = 'export' AND after ->> 'from_day' = '" + exportFrom + "'"); got != 3 {
		t.Errorf("%d audit entries, want 3", got)
	}
}

func TestExportAccess(t *testing.T) {
	t.Parallel()
	o := newOffice(t)
	sub := o.finished()
	o.submit(sub)
	e := o.export("pdf", exportFrom, exportTo)
	if err := o.makeFile(e.Id, 1); err != nil {
		t.Fatal(err)
	}
	calls := [][3]string{
		{http.MethodPost, exportsPath, exportBody(o.truck, "pdf", exportFrom, exportTo)},
		{http.MethodGet, filePath(e.Id), ""},
		{http.MethodGet, pdfPath(sub.Record.Id), ""},
		{http.MethodGet, exportsPath, ""},
	}
	olga := newOtherFleet(t, o.s)
	for i, c := range calls {
		for _, actor := range []access.Actor{o.driver, o.mechanic, o.certifier()} {
			wantProblem(t, send(t, o.s, actor, c[0], c[1], c[2]), http.StatusForbidden, "forbidden")
		}
		if i < 3 {
			wantProblem(t, send(t, o.s, olga, c[0], c[1], c[2]), http.StatusNotFound, "not_found")
		}
		if rec := send(t, o.s, o.admin, c[0], c[1], c[2]); rec.Code >= 300 {
			t.Errorf("%s %s = %d for an admin", c[0], c[1], rec.Code)
		}
	}
	if got := decode[api.ExportList](t, send(t, o.s, olga, http.MethodGet, exportsPath, ""), http.StatusOK); !reflect.DeepEqual(got.Items, []api.Export{}) {
		t.Errorf("another org sees %+v", got.Items)
	}
	// Nobody can download without signing in.
	if c := newClient(t, o.s); c.send(http.MethodGet, filePath(e.Id), nil).Code != http.StatusUnauthorized || strings.Contains(filePath(e.Id), "?") {
		t.Error("the link works without a session")
	}
}
