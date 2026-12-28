// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

const reviewsPath = "/api/v1/report-reviews"

func lastReportPath(id uuid.UUID) string { return vehiclePath(id) + "/last-report" }

func (l lane) lastReport(v api.Vehicle) api.VehicleReview {
	l.Helper()
	return decode[api.VehicleReview](l.T, send(l.T, l.s, l.driver, http.MethodGet, lastReportPath(v.Id), ""), http.StatusOK)
}

// signedReview returns a review that the driver signed a minute ago, with data that is an hour old.
func (l lane) signedReview(v api.Vehicle, report uuid.UUID, seen ...api.ReviewedDefect) api.ReportReviewSubmission {
	now := l.clock.Now()
	return api.ReportReviewSubmission{PhoneTimeAtSync: now, Record: api.ReportReviewRecord{
		Id: newID(), VehicleId: v.Id, ReportId: report, AmendmentIds: []uuid.UUID{}, Defects: append([]api.ReviewedDefect{}, seen...),
		FleetSyncedAt: now.Add(-time.Hour), SignerId: l.driver.UserID, SignedAt: now.Add(-time.Minute), Statement: "I reviewed the last report.",
	}}
}

func (l lane) putReview(actor access.Actor, sub api.ReportReviewSubmission) *httptest.ResponseRecorder {
	l.Helper()
	return send(l.T, l.s, actor, http.MethodPut, reviewsPath+"/"+sub.Record.Id.String(), asJSON(l.T, sub))
}

func (l lane) review(v api.Vehicle, report uuid.UUID, seen ...api.ReviewedDefect) api.ReportReview {
	l.Helper()
	return decode[api.ReportReview](l.T, l.putReview(l.driver, l.signedReview(v, report, seen...)), http.StatusOK)
}

// seen is what a phone says about the defects that it shows.
func seen(r api.VehicleReview) []api.ReviewedDefect {
	var all []api.ReviewDefect
	if r.LastReport != nil {
		all = r.LastReport.Defects
	}
	return each(slices.Concat(all, r.UnreviewedDefects), func(d api.ReviewDefect) api.ReviewedDefect {
		return api.ReviewedDefect{Id: d.Id, Revision: &d.Revision}
	})
}

func (g garage) wantDefect(what string, id uuid.UUID, status api.DefectStatus) {
	g.Helper()
	if got := g.read(id).Defect.Status; got != status {
		g.Errorf("%s: the defect is %s, want %s", what, got, status)
	}
}

func TestLastReport(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	p := g.phone()
	// Every answer has to be what phones download too.
	want := func(what string, want api.VehicleReview) {
		t.Helper()
		got := g.lastReport(g.truck)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n%+v, want\n%+v", what, got, want)
		}
		p.sync()
		v := p.records[g.truck.Id].(api.SyncVehicle) //nolint:forcetypeassert // it is a vehicle
		if onPhone := (api.VehicleReview{LastReport: v.LastReport, UnreviewedDefects: v.UnreviewedDefects, PendingDefects: v.PendingDefects}); !reflect.DeepEqual(onPhone, got) {
			t.Errorf("%s: the phone has\n%+v, want\n%+v", what, onPhone, got)
		}
	}
	none := api.VehicleReview{UnreviewedDefects: []api.ReviewDefect{}, PendingDefects: []api.SyncDefect{}}
	want("never inspected", none)

	report := func(sub api.InspectionSubmission) *api.LastReport {
		return &api.LastReport{
			InspectionId: sub.Record.Id, InspectionType: "pre_trip", DriverId: g.driver.UserID, CompletedAt: sub.Record.Signature.SignedAt,
			Defects: []api.ReviewDefect{}, Amendments: []api.Amendment{},
		}
	}
	clean := g.finished()
	g.submit(clean)
	expected := none
	expected.LastReport = report(clean)
	want("no defects", expected)

	g.setClock(g.clock.Now().Add(time.Hour))
	first, d := g.broken("Cracked")
	g.submit(first)
	expected.LastReport = report(first)
	reported := api.ReviewDefect{
		Id: d.Id, Revision: 1, ZoneName: text("Front"), ComponentName: text("Truck"), Status: "open", Severity: "safety",
		ReportedAt: first.Record.Signature.SignedAt, Note: "Cracked",
	}
	pending := api.SyncDefect{
		Id: d.Id, ComponentId: &g.version.Zones[0].Components[0].Id, ZoneName: reported.ZoneName, ComponentName: reported.ComponentName,
		Status: "open", Severity: "safety", ReportedAt: reported.ReportedAt, Note: "Cracked",
	}
	expected.LastReport.Defects, expected.PendingDefects = []api.ReviewDefect{reported}, []api.SyncDefect{pending}
	want("a defect", expected)

	// An inspection from before that arrives late is not the last one.
	late := g.finished()
	late.Record.Signature.SignedAt = late.Record.Signature.SignedAt.Add(-30 * time.Minute)
	g.submit(late)
	want("an earlier inspection that came later", expected)

	// The next report confirms the defect, with a note of its own.
	g.setClock(g.clock.Now().Add(time.Hour))
	second, again := g.broken("Worse now")
	again.ExistingDefectId = &d.Id
	g.submit(second)
	expected.LastReport = report(second)
	reported.Revision, reported.Note = 2, "Worse now"
	expected.LastReport.Defects = []api.ReviewDefect{reported}
	want("still present", expected)

	amended := decode[api.Amendment](t, send(t, s, g.driver, http.MethodPost, inspectionPath(second.Record.Id)+"/amendments", `{"text":"It is the left one"}`), http.StatusCreated)
	expected.LastReport.Amendments = []api.Amendment{amended}
	want("amended", expected)

	loose := g.report(g.truck, "minor")
	certified := g.apply(g.certifier(), loose.Id, "certifications", unnecessary+`,"reason":"Only dirt"`)
	expected.UnreviewedDefects = []api.ReviewDefect{{
		Id: loose.Id, Revision: 2, Status: "resolved", Severity: "minor", ReportedAt: loose.ReportedAt, Note: "Oil leak",
		Certification: &certified.Certifications[0],
	}}
	want("a certified defect from elsewhere", expected)

	certified = g.apply(g.certifier(), d.Id, "certifications", repaired)
	fixed := reported
	fixed.Revision, fixed.Status, fixed.Certification = 3, "resolved", &certified.Certifications[0]
	expected.LastReport.Defects, expected.PendingDefects = []api.ReviewDefect{fixed}, none.PendingDefects
	want("certified", expected)

	// After reopening, the certification does not count any more.
	g.apply(g.mechanic, d.Id, "status", `,"status":"open","reason":"Out again"`)
	reported.Revision = 4
	expected.LastReport.Defects, expected.PendingDefects = []api.ReviewDefect{reported}, []api.SyncDefect{pending}
	want("reopened", expected)
}

func TestReviewClosesWhatTheDriverSaw(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	inspection, d := g.broken("Cracked")
	g.submit(inspection)
	loose, open := g.report(g.truck, "minor").Id, g.report(g.truck, "minor").Id
	g.force(d.Id, "resolved")
	g.force(loose, "resolved")

	// The phone's clock is 10 minutes behind.
	behind := 10 * time.Minute
	shown := g.lastReport(g.truck)
	sub := g.signedReview(g.truck, shown.LastReport.InspectionId, append(seen(shown), api.ReviewedDefect{Id: open, Revision: new(1)})...)
	sub.PhoneTimeAtSync = g.clock.Now().Add(-behind)
	sub.Record.SignedAt = sub.Record.SignedAt.Add(-behind).In(time.FixedZone("", -6*3600))
	sub.Record.AmendmentIds = []uuid.UUID{newID(), newID()}
	slices.Reverse(sub.Record.AmendmentIds)
	rec := g.putReview(g.driver, sub)
	got := decode[api.ReportReview](t, rec, http.StatusOK)

	want := api.ReportReview{
		Record: sub.Record, RecordSha256: got.RecordSha256, PhoneTimeAtSync: sub.PhoneTimeAtSync,
		ReceivedAt: g.clock.Now(), ReviewedAt: g.clock.Now().Add(-time.Minute),
	}
	want.Record.SignedAt = sub.Record.SignedAt.UTC()
	want.Record.AmendmentIds = slices.Clone(sub.Record.AmendmentIds)
	slices.Reverse(want.Record.AmendmentIds)
	want.Record.Defects = slices.SortedFunc(slices.Values(sub.Record.Defects), func(a, b api.ReviewedDefect) int { return strings.Compare(a.Id.String(), b.Id.String()) })
	if !reflect.DeepEqual(got, want) {
		t.Errorf("saved\n%+v, want\n%+v", got, want)
	}
	raw := decode[struct{ Record jsontext.Value }](t, g.putReview(g.driver, sub), http.StatusOK).Record
	if err := raw.Canonicalize(); err != nil {
		t.Fatal(err)
	}
	if hash := sha256.Sum256(raw); hex.EncodeToString(hash[:]) != got.RecordSha256 {
		t.Errorf("the record %s does not have the hash %s", raw, got.RecordSha256)
	}

	for _, id := range []uuid.UUID{d.Id, loose} {
		closed := g.read(id)
		event := api.DefectEvent{Number: 3, Kind: "status_changed", At: g.clock.Now(), Status: new(api.DefectStatusClosed), PhotoIds: []uuid.UUID{}, ReviewId: &sub.Record.Id}
		if closed.Defect.Status != "closed" || !reflect.DeepEqual(closed.Events[len(closed.Events)-1], event) {
			t.Errorf("the defect is %+v, and its last event is not %+v", closed, event)
		}
		if n := g.count(fmt.Sprintf(`audit_entries WHERE action = 'defect.status_changed' AND target_id = '%s' AND actor_id = '%s' AND after->>'status' = 'closed'`, id, g.driver.UserID)); n != 1 {
			t.Errorf("%d audit entries for closing, want 1", n)
		}
		if n := g.count(fmt.Sprintf(`events WHERE type = 'defect.changed' AND payload->'defect'->>'id' = '%s' AND payload->'change'->>'review_id' = '%s'`, id, sub.Record.Id)); n != 1 {
			t.Errorf("%d webhook events for closing, want 1", n)
		}
	}
	g.wantDefect("not repaired", open, "open")
	if n := g.count(fmt.Sprintf(`audit_entries WHERE action = 'report.reviewed' AND target_id = '%s' AND actor_id = '%s' AND after->>'record_sha256' = '%s'`, sub.Record.Id, g.driver.UserID, got.RecordSha256)); n != 1 {
		t.Errorf("%d audit entries for the review, want 1", n)
	}
	if left := g.lastReport(g.truck); len(left.UnreviewedDefects) != 0 || left.LastReport.Defects[0].Status != "closed" || left.LastReport.Defects[0].Certification == nil {
		t.Errorf("after the review there is still %+v", left)
	}

	// A retry can say another time, but not another record. It does not close anything again.
	g.apply(g.mechanic, loose, "status", `,"status":"open","reason":"Leaks again"`)
	g.setClock(g.clock.Now().Add(time.Hour))
	sub.PhoneTimeAtSync = g.clock.Now()
	if again := decode[api.ReportReview](t, g.putReview(g.driver, sub), http.StatusOK); !reflect.DeepEqual(again, got) {
		t.Errorf("sent again: %+v, want %+v", again, got)
	}
	g.wantDefect("reopened after the review", loose, "open")
	sub.Record.Statement = "Something else"
	wantProblem(t, g.putReview(g.driver, sub), http.StatusConflict, "review_differs")
}

// A review that was signed with old data is kept, and says what the driver saw.
func TestReviewWithOldData(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	inspection, d := g.broken("Cracked")
	g.submit(inspection)
	other := g.report(g.truck, "minor").Id
	g.force(other, "resolved")
	before := g.lastReport(g.truck)

	// All of this happens while the phone is offline.
	g.force(d.Id, "resolved")
	g.apply(g.mechanic, other, "status", `,"status":"open","reason":"Leaks again"`)
	g.force(other, "resolved")
	g.setClock(g.clock.Now().Add(time.Hour))
	g.submit(g.finished())

	saved := g.review(g.truck, before.LastReport.InspectionId, seen(before)...)
	if saved.Record.ReportId != inspection.Record.Id || !slices.ContainsFunc(saved.Record.Defects, func(r api.ReviewedDefect) bool { return r.Id == d.Id && *r.Revision == 1 }) {
		t.Errorf("the review says %+v, want the report %s with revision 1 of %s", saved.Record, inspection.Record.Id, d.Id)
	}
	g.wantDefect("certified after the phone's last sync", d.Id, "resolved")
	g.wantDefect("certified again after the phone's last sync", other, "resolved")

	// A comment does not make the certification newer.
	after := g.lastReport(g.truck)
	g.apply(g.mechanic, d.Id, "comments", `,"text":"Watch this one"`)
	trailer := g.add("T-2", "")
	g.review(trailer, newID(), seen(after)...)
	g.wantDefect("reviewed as a defect of another vehicle", d.Id, "resolved")
	// The server may not have the report yet, nor know a defect in it or its revision.
	kept := g.review(g.truck, newID(), append(seen(after), api.ReviewedDefect{Id: newID()}, api.ReviewedDefect{Id: newID(), Revision: new(3)})...)
	if len(kept.Record.Defects) != 4 {
		t.Errorf("the review has %+v", kept.Record.Defects)
	}
	g.wantDefect("seen", d.Id, "closed")
	g.wantDefect("seen", other, "closed")

	// Neither a missing revision nor one that never was can close anything.
	third := g.report(g.truck, "minor").Id
	g.force(third, "resolved")
	g.review(g.truck, newID(), api.ReviewedDefect{Id: third})
	g.review(g.truck, newID(), api.ReviewedDefect{Id: third, Revision: new(99)})
	g.wantDefect("without a real revision", third, "resolved")

	g.change(g.truck, `{"status":"retired"}`)
	g.review(g.truck, newID())
}

func TestRefusedReviews(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	twice := newID()
	for name, change := range map[string]func(*api.ReportReviewSubmission){
		"ID":         func(s *api.ReportReviewSubmission) { s.Record.Id = uuid.New() },
		"statement":  func(s *api.ReportReviewSubmission) { s.Record.Statement = " " },
		"long":       func(s *api.ReportReviewSubmission) { s.Record.Statement = strings.Repeat("a", 2001) },
		"signed_at":  func(s *api.ReportReviewSubmission) { s.Record.SignedAt = time.Time{} },
		"synced_at":  func(s *api.ReportReviewSubmission) { s.Record.FleetSyncedAt = time.Time{} },
		"phone time": func(s *api.ReportReviewSubmission) { s.PhoneTimeAtSync = time.Time{} },
		"defect":     func(s *api.ReportReviewSubmission) { s.Record.Defects = []api.ReviewedDefect{{Id: twice}, {Id: twice}} },
		"amendment":  func(s *api.ReportReviewSubmission) { s.Record.AmendmentIds = []uuid.UUID{twice, twice} },
		"revision": func(s *api.ReportReviewSubmission) {
			s.Record.Defects = []api.ReviewedDefect{{Id: twice, Revision: new(0)}}
		},
		"high number": func(s *api.ReportReviewSubmission) {
			s.Record.Defects = []api.ReviewedDefect{{Id: twice, Revision: new(1 << 31)}}
		},
	} {
		sub := g.signedReview(g.truck, newID())
		change(&sub)
		t.Log(name)
		wantProblem(t, g.putReview(g.driver, sub), http.StatusBadRequest, "bad_request")
	}
	sub := g.signedReview(g.truck, newID())
	wantProblem(t, send(t, s, g.driver, http.MethodPut, reviewsPath+"/"+newID().String(), asJSON(t, sub)), http.StatusBadRequest, "bad_request")
	wantProblem(t, g.putReview(g.person("Jo", api.RoleDriver), sub), http.StatusForbidden, "not_signer")
	if n := g.count("report_reviews"); n != 0 {
		t.Errorf("%d reviews were saved", n)
	}
}

func TestReviewAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	for _, actor := range []access.Actor{g.mechanic, g.manager} {
		sub := g.signedReview(g.truck, newID())
		sub.Record.SignerId = actor.UserID
		wantProblem(t, g.putReview(actor, sub), http.StatusForbidden, "forbidden")
	}
	for _, actor := range []access.Actor{g.admin, g.manager, g.mechanic, g.driver} {
		decode[api.VehicleReview](t, send(t, s, actor, http.MethodGet, lastReportPath(g.truck.Id), ""), http.StatusOK)
	}
	wantProblem(t, send(t, s, g.driver, http.MethodGet, lastReportPath(newID()), ""), http.StatusNotFound, "not_found")
}

func TestReviewsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newGarage(t, s, newFleet(t, s)), newGarage(t, s, newOtherFleet(t, s))
	inspection, d := dana.broken("Cracked")
	dana.submit(inspection)
	dana.force(d.Id, "resolved")
	wantProblem(t, send(t, s, olga.driver, http.MethodGet, lastReportPath(dana.truck.Id), ""), http.StatusNotFound, "not_found")
	wantProblem(t, olga.putReview(olga.driver, olga.signedReview(dana.truck, newID())), http.StatusNotFound, "not_found")

	// Naming a defect and a report of another org neither fails nor changes anything there.
	mine := olga.signedReview(olga.truck, inspection.Record.Id, api.ReviewedDefect{Id: d.Id, Revision: new(2)})
	decode[api.ReportReview](t, olga.putReview(olga.driver, mine), http.StatusOK)
	dana.wantDefect("reviewed in another org", d.Id, "resolved")
	// The same ID is free in the other org.
	theirs := dana.signedReview(dana.truck, inspection.Record.Id)
	theirs.Record.Id = mine.Record.Id
	decode[api.ReportReview](t, dana.putReview(dana.driver, theirs), http.StatusOK)
}

func TestReviewsAreLocked(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.report(g.truck, "minor").Id
	g.review(g.truck, newID(), api.ReviewedDefect{Id: id, Revision: new(1)})
	for table, column := range map[string]string{"report_reviews": "statement", "report_review_defects": "revision"} {
		for _, statement := range []string{"UPDATE " + table + " SET " + column + " = " + column, "DELETE FROM " + table, "TRUNCATE " + table + " CASCADE"} {
			if _, err := s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
				t.Errorf("%s: %v, want permission denied", statement, err)
			}
		}
	}

	// No code can close a defect without a review.
	_, err := s.Pool.Exec(t.Context(), `INSERT INTO defect_events (org_id, defect_id, number, kind, at, status, photo_ids)
		VALUES ($1, $2, 2, 'status_changed', now(), 'closed', '{}')`, g.admin.OrgID, id)
	if pgErr, ok := err.(*pgconn.PgError); !ok || pgErr.ConstraintName != "defect_events_closed_is_reviewed" { //nolint:errorlint // not wrapped
		t.Errorf("closing without a review: %v", err)
	}
}
