// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/retention"
)

const (
	retentionPath  = "/api/v1/retention"
	previewPath    = retentionPath + "/preview?keep_months="
	resumePath     = retentionPath + "/resume"
	legalHoldsPath = "/api/v1/legal-holds"
)

func releaseLegalPath(id uuid.UUID) string { return legalHoldsPath + "/" + id.String() + "/release" }

func (g garage) retention() api.Retention {
	g.Helper()
	return decode[api.Retention](g.T, send(g.T, g.s, g.admin, http.MethodGet, retentionPath, ""), http.StatusOK)
}

func (g garage) preview(months int) api.RemovalCounts {
	g.Helper()
	return decode[api.RemovalCounts](g.T, send(g.T, g.s, g.admin, http.MethodGet, previewPath+fmt.Sprint(months), ""), http.StatusOK)
}

func (g garage) saveRetention(change api.RetentionChange) *httptest.ResponseRecorder {
	g.Helper()
	return send(g.T, g.s, g.admin, http.MethodPut, retentionPath, asJSON(g.T, change))
}

// keep sets the number of months and confirms whatever that removes.
func (g garage) keep(months int) {
	g.Helper()
	decode[api.Retention](g.T, g.saveRetention(api.RetentionChange{KeepMonths: &months, Confirmed: new(g.preview(months))}), http.StatusOK)
}

// removes runs the job, and checks that it removes this much and that the preview said so.
func (g garage) removes(what string, want api.RemovalCounts) {
	g.Helper()
	if next := g.retention().NextRemoval; next != want {
		g.Errorf("%s: the next run would remove %+v, want %+v", what, next, want)
	}
	if got, err := g.s.retention().RemoveExpired(g.Context()); err != nil || got != want {
		g.Errorf("%s: removed %+v, %v; want %+v", what, got, err, want)
	}
}

func (g garage) legalHold(body string) api.LegalHold {
	g.Helper()
	return decode[api.LegalHold](g.T, send(g.T, g.s, g.admin, http.MethodPost, legalHoldsPath, body), http.StatusCreated)
}

// signedAt submits an inspection of the truck that was signed and sent at a time.
func (g garage) signedAt(at time.Time) uuid.UUID {
	g.Helper()
	g.setClock(at)
	sub := g.finished()
	sub.Record.Signature.SignedAt = at
	g.submit(sub)
	return sub.Record.Id
}

func (g garage) has(id uuid.UUID) bool {
	g.Helper()
	return send(g.T, g.s, g.admin, http.MethodGet, inspectionPath(id), "").Code == http.StatusOK
}

func months(from time.Time, count int) time.Time { return from.AddDate(0, count, 0) }

func utc(when string) time.Time {
	at, err := time.Parse("2006-01-02 15:04", when)
	if err != nil {
		panic(err)
	}
	return at
}

func TestKeptThroughMonthEnds(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	for _, tt := range []struct {
		day    string
		months int
		want   string
	}{
		{"2027-01-15", 3, "2027-04-15"},
		{"2026-11-28", 3, "2027-02-28"},
		{"2026-11-29", 3, "2027-03-01"}, // there is no February 29
		{"2026-11-30", 3, "2027-03-01"},
		{"2026-12-01", 3, "2027-03-01"},
		{"2027-11-29", 3, "2028-02-29"}, // but in a leap year there is
		{"2027-11-30", 3, "2028-03-01"},
		{"2027-01-31", 3, "2027-05-01"},
		{"2027-02-28", 3, "2027-05-28"},
		{"2027-05-31", 3, "2027-08-31"},
		{"2027-08-31", 3, "2027-12-01"},
		{"2026-10-31", 4, "2027-03-01"},
		{"2028-02-29", 12, "2029-03-01"},
	} {
		var got string
		if err := s.Pool.QueryRow(t.Context(), "SELECT kept_through($1::text::date, $2)::text", tt.day, tt.months).Scan(&got); err != nil || got != tt.want {
			t.Errorf("a record of %s is kept for %d months through %s, %v; want %s", tt.day, tt.months, got, err, tt.want)
		}
	}
}

// Chicago is 6 hours behind UTC in winter and 5 in summer.
func TestRemovalAtMonthEnds(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, signed string
		months       int
		first        string // the moment from which the record can go
	}{
		{"the day has begun in UTC only", "2027-01-31 03:00", 3, "2027-05-01 05:00"}, // January 30
		{"a month without the 31st", "2027-01-31 18:00", 3, "2027-05-02 05:00"},      // through May 1
		{"February", "2027-11-30 18:00", 3, "2028-03-02 06:00"},                      // through March 1
		{"the last day of February", "2027-02-28 18:00", 3, "2027-05-29 05:00"},      // through May 28
		{"the lowest setting", "2027-10-31 18:00", 4, "2028-03-02 06:00"},            // through March 1
		{"both months have a 31st", "2027-05-31 18:00", 3, "2027-09-01 05:00"},       // through August 31
		{"no fewer than three months, whatever the database is asked", "2027-01-15 18:00", 2, "never"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newUserServer(t)
			g := newGarage(t, s, newFleet(t, s))
			id := g.signedAt(utc(tt.signed))
			removable := func(at time.Time) bool {
				t.Helper()
				var found bool
				err := s.Pool.QueryRow(t.Context(), "SELECT EXISTS (SELECT FROM removable_records($1, $2, $3, NULL) WHERE kind = 'inspection' AND id = $4)",
					g.admin.OrgID, tt.months, at, id).Scan(&found)
				if err != nil {
					t.Fatal(err)
				}
				return found
			}
			if tt.first == "never" {
				if removable(utc(tt.signed).AddDate(10, 0, 0)) {
					t.Error("it can go after ten years")
				}
				return
			}
			first := utc(tt.first)
			if removable(first.Add(-time.Microsecond)) {
				t.Errorf("it can go before %s", tt.first)
			}
			if !removable(first) {
				t.Errorf("it cannot go at %s", tt.first)
			}
			if tt.months < 4 {
				return
			}
			// The job agrees.
			g.keep(tt.months)
			g.setClock(first.Add(-time.Microsecond))
			g.removes("a moment before", api.RemovalCounts{})
			g.setClock(first)
			g.removes("on time", api.RemovalCounts{Inspections: 1})
			if g.has(id) {
				t.Error("the inspection is still there")
			}
		})
	}
}

// The period counts from the day of the report, not from its arrival. But the phone's clock may
// have been wrong, so three months must have passed since the arrival too.
func TestReportsThatArriveLate(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.keep(4)
	send := func(signed time.Time) uuid.UUID {
		sub := g.finished()
		sub.Record.Signature.SignedAt = signed
		g.submit(sub)
		return sub.Record.Id
	}
	g.setClock(utc("2027-03-01 18:00"))
	late, wrong := send(utc("2027-02-10 18:00")), send(utc("1999-01-01 18:00"))
	g.setClock(utc("2027-06-01 18:00"))
	g.removes("three months after the arrival", api.RemovalCounts{})
	g.setClock(utc("2027-06-02 18:00"))
	g.removes("a day more", api.RemovalCounts{Inspections: 1})
	if g.has(wrong) || !g.has(late) {
		t.Error("the wrong one was removed")
	}
	g.setClock(utc("2027-06-11 18:00"))
	g.removes("four months after the late one was signed", api.RemovalCounts{Inspections: 1})
}

func TestKeepsEverythingByDefault(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.signedAt(g.clock.Now())
	g.setClock(g.clock.Now().AddDate(30, 0, 0))
	if got := g.retention(); got.KeepMonths != nil {
		t.Errorf("records are kept for %d months, want everything", *got.KeepMonths)
	}
	g.removes("after 30 years", api.RemovalCounts{})
	if !g.has(id) {
		t.Error("the inspection is gone")
	}
}

func TestDefectsOutliveTheirReports(t *testing.T) {
	t.Parallel()
	s, m := newPhotoServer(t)
	g := newGarage(t, s, newFleet(t, s))
	start := g.clock.Now()
	add := func(id uuid.UUID, shade byte) { wantUploaded(t, upload(t, s, g.driver, id, picture(t, 8, shade))) }

	// The first report has one defect. The second confirms it, and has another.
	first, cracked := g.broken("Cracked")
	add(cracked.PhotoIds[0], 1)
	g.submit(first)
	g.setClock(start.Add(24 * time.Hour))
	second, again := g.broken("Still cracked")
	again.ExistingDefectId = &cracked.Id
	leak := &api.ReportedDefect{Id: newID(), Note: "Leaking", PhotoIds: []uuid.UUID{newID()}}
	second.Record.Answers[1].Result, second.Record.Answers[1].Defect = "defect", leak
	add(again.PhotoIds[0], 2)
	add(leak.PhotoIds[0], 3)
	g.submit(second)
	repair := newID()
	add(repair, 4)
	g.apply(g.mechanic, cracked.Id, "work", fmt.Sprintf(`,"description":"New lens","photo_ids":[%q]`, repair))
	g.keep(4)

	g.setClock(start.AddDate(3, 0, 0))
	g.removes("unresolved for three years", api.RemovalCounts{})

	resolved := g.clock.Now()
	g.force(cracked.Id, "resolved")
	g.removes("certified today", api.RemovalCounts{})
	certified := g.read(cracked.Id)
	g.setClock(months(resolved, 4))
	g.removes("on the last day", api.RemovalCounts{})

	// The first report has nothing unresolved, but the second still has. So the first defect stays
	// for the second report, with its photo, although it was first reported in the first one.
	g.setClock(months(resolved, 4).Add(24 * time.Hour))
	g.removes("one defect settled", api.RemovalCounts{Inspections: 1})
	if g.has(first.Record.Id) || !g.has(second.Record.Id) {
		t.Error("the wrong report was removed")
	}
	if got := g.read(cracked.Id); !reflect.DeepEqual(got, certified) {
		t.Errorf("the defect is\n%+v, want\n%+v", got, certified)
	}
	check := decode[api.CertificationCheck](t, g.check(cracked.Id, certified.Certifications[0].Id), http.StatusOK)
	if !check.Matches {
		t.Error("the certification no longer matches the defect")
	}
	if len(m.content) != 4 {
		t.Errorf("%d photos in the storage, want all 4", len(m.content))
	}
	g.wantDefect("the other defect", leak.Id, "open")

	// Closing one goes through a review, which has a period of its own.
	resolved = g.clock.Now()
	g.force(leak.Id, "closed")
	g.setClock(months(resolved, 4).Add(24 * time.Hour))
	g.removes("everything settled", api.RemovalCounts{Inspections: 1, Defects: 2, ReportReviews: 1, Photos: 4})
	for _, table := range []string{
		"walkarounds", "inspections", "zone_scans", "scan_verdicts", "answers", "signatures", "defects", "defect_events", "certifications",
		"report_reviews", "report_review_defects", "photos", "removed_photos",
	} {
		if got := g.count(table); got != 0 {
			t.Errorf("%d rows left in %s", got, table)
		}
	}
	if len(m.content) != 0 {
		t.Errorf("%d photos left in the storage", len(m.content))
	}
	where := fmt.Sprintf(`audit_entries WHERE action = 'vehicle.records_removed' AND actor_kind = 'system' AND target_id = '%s'
		AND after = '{"keep_months":4,"inspections":1,"defects":2,"report_reviews":1,"expected_inspections":0,"photos":4}'`, g.truck.Id)
	if got := g.count(where); got != 1 {
		t.Errorf("%d audit entries for the last run, want 1", got)
	}
}

// A defect that a manager reported belongs to no inspection.
func TestDefectsWithoutAnInspection(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.keep(4)
	d := g.report(g.truck, "minor")
	g.setClock(months(g.clock.Now(), 12))
	g.removes("unresolved", api.RemovalCounts{})
	g.force(d.Id, "resolved")
	g.force(d.Id, "open") // a reopened defect is unresolved again
	g.setClock(months(g.clock.Now(), 12))
	g.removes("reopened", api.RemovalCounts{})
	g.force(d.Id, "resolved")
	g.setClock(months(g.clock.Now(), 5))
	g.removes("certified long ago", api.RemovalCounts{Defects: 1})
}

func TestPhonesLearnAboutRemovals(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.keep(4)
	g.signedAt(g.clock.Now())
	p := g.phone()
	p.sync()
	last := func() *api.LastReport {
		v := p.records[g.truck.Id].(api.SyncVehicle) //nolint:forcetypeassert // it is a vehicle
		return v.LastReport
	}
	if last() == nil {
		t.Fatal("the phone has no last report")
	}
	g.setClock(months(g.clock.Now(), 5))
	g.removes("later", api.RemovalCounts{Inspections: 1})
	p.sync()
	if last() != nil {
		t.Error("the phone still has the last report")
	}
}

func TestLegalHolds(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.keep(4)
	truck, other := g.truck, g.add("T-2", "")
	inspect := func(v api.Vehicle, at string) uuid.UUID {
		g.truck = v
		return g.signedAt(utc(at))
	}
	march1, march31 := inspect(truck, "2027-03-02 04:00"), inspect(truck, "2027-03-31 18:00") // it is still March 1 in Chicago
	otherMarch := inspect(other, "2027-04-01 04:00")                                          // and March 31
	april := inspect(truck, "2027-04-01 18:00")
	otherApril := inspect(other, "2027-04-02 18:00")
	g.setClock(utc("2028-01-01 18:00"))

	vehicle := g.legalHold(fmt.Sprintf(`{"vehicle_id":%q,"from_day":"2027-04-01","reason":" Claim "}`, truck.Id))
	days := g.legalHold(`{"from_day":"2027-03-02","to_day":"2027-03-31","reason":"Audit"}`)
	g.removes("two holds", api.RemovalCounts{Inspections: 2})
	for id, want := range map[uuid.UUID]bool{march1: false, march31: true, otherMarch: true, april: true, otherApril: false} {
		if g.has(id) != want {
			t.Errorf("inspection %s is there: %v, want %v", id, !want, want)
		}
	}
	whole := g.legalHold(fmt.Sprintf(`{"vehicle_id":%q,"reason":"Everything"}`, truck.Id))

	release := func(h api.LegalHold) api.LegalHold {
		t.Helper()
		return decode[api.LegalHold](t, send(t, s, g.admin, http.MethodPost, releaseLegalPath(h.Id), `{"reason":"Settled"}`), http.StatusOK)
	}
	released := release(days)
	want := days
	want.ReleasedBy, want.ReleasedAt, want.ReleaseReason = &g.admin.UserID, new(g.clock.Now()), text("Settled")
	if !reflect.DeepEqual(released, want) || vehicle.Reason != "Claim" {
		t.Errorf("released %+v, want %+v", released, want)
	}
	wantProblem(t, send(t, s, g.admin, http.MethodPost, releaseLegalPath(days.Id), `{"reason":"Again"}`), http.StatusConflict, "hold_released")
	g.removes("only the truck is held", api.RemovalCounts{Inspections: 1})
	release(vehicle)
	g.removes("one of two holds on the truck", api.RemovalCounts{})
	release(whole)
	g.removes("no holds", api.RemovalCounts{Inspections: 2})

	list := decode[api.LegalHoldList](t, send(t, s, g.admin, http.MethodGet, legalHoldsPath+"?limit=2", ""), http.StatusOK)
	if len(list.Items) != 2 || list.Items[0].Id != whole.Id || list.Items[1].Id != days.Id || list.NextCursor == nil {
		t.Fatalf("first page %+v", list)
	}
	list = decode[api.LegalHoldList](t, send(t, s, g.admin, http.MethodGet, legalHoldsPath+"?limit=2&cursor="+*list.NextCursor, ""), http.StatusOK)
	if len(list.Items) != 1 || list.Items[0].Id != vehicle.Id || list.NextCursor != nil {
		t.Errorf("second page %+v", list)
	}
	for action, want := range map[string]int{"legal_hold.placed": 3, "legal_hold.released": 3} {
		if got := g.count(fmt.Sprintf("audit_entries WHERE action = '%s' AND actor_id = '%s'", action, g.admin.UserID)); got != want {
			t.Errorf("%d audit entries for %s, want %d", got, action, want)
		}
	}
}

// A repair in the days of a legal hold keeps the defect and the report from before them.
func TestLegalHoldCoversRepairs(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.keep(4)
	g.setClock(utc("2027-03-10 18:00"))
	sub, d := g.broken("Cracked")
	g.submit(sub)
	g.setClock(utc("2027-04-20 18:00"))
	g.force(d.Id, "resolved")
	hold := g.legalHold(`{"from_day":"2027-04-20","to_day":"2027-04-20","reason":"Audit"}`)
	g.setClock(utc("2028-01-01 18:00"))
	g.removes("held", api.RemovalCounts{})
	send(t, s, g.admin, http.MethodPost, releaseLegalPath(hold.Id), `{"reason":"Done"}`)
	g.removes("released", api.RemovalCounts{Inspections: 1, Defects: 1})
}

func TestShorterRetentionNeedsConfirmation(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	start := g.clock.Now()
	g.signedAt(start)
	g.signedAt(months(start, 6))
	g.setClock(months(start, 13))
	refused := func(what string, months int, confirmed *api.RemovalCounts) {
		t.Helper()
		before := g.retention()
		wantProblem(t, g.saveRetention(api.RetentionChange{KeepMonths: &months, Confirmed: confirmed}), http.StatusConflict, "removal_not_confirmed")
		if got := g.retention(); !reflect.DeepEqual(got, before) {
			t.Errorf("%s changed %+v to %+v", what, before, got)
		}
	}
	saved := func(change api.RetentionChange, want api.RemovalCounts) {
		t.Helper()
		got := decode[api.Retention](t, g.saveRetention(change), http.StatusOK)
		if !reflect.DeepEqual(got, api.Retention{KeepMonths: change.KeepMonths, NextRemoval: want}) || !reflect.DeepEqual(got, g.retention()) {
			t.Errorf("saved %+v, want %v months and %+v", got, change.KeepMonths, want)
		}
	}
	one, two := api.RemovalCounts{Inspections: 1}, api.RemovalCounts{Inspections: 2}
	if got := g.preview(12); got != one {
		t.Errorf("12 months would remove %+v, want %+v", got, one)
	}
	if got := g.preview(4); got != two {
		t.Errorf("4 months would remove %+v, want %+v", got, two)
	}

	refused("no confirmation", 12, nil)
	refused("another number", 12, &two)
	saved(api.RetentionChange{KeepMonths: new(12), Confirmed: &one}, one)
	saved(api.RetentionChange{KeepMonths: new(12)}, one) // no change
	refused("shorter still", 4, &one)
	refused("shorter, with nothing to remove", 11, nil)
	saved(api.RetentionChange{KeepMonths: new(24)}, api.RemovalCounts{}) // longer needs nothing
	refused("from longer to shorter", 23, nil)
	saved(api.RetentionChange{KeepMonths: new(23), Confirmed: &api.RemovalCounts{}}, api.RemovalCounts{})
	saved(api.RetentionChange{}, api.RemovalCounts{})
	g.removes("everything is kept again", api.RemovalCounts{})

	for _, months := range []int{-1, 0, 3, 601} {
		wantProblem(t, g.saveRetention(api.RetentionChange{KeepMonths: &months, Confirmed: &two}), http.StatusBadRequest, "bad_request")
		wantProblem(t, send(t, s, g.admin, http.MethodGet, previewPath+fmt.Sprint(months), ""), http.StatusBadRequest, "bad_request")
	}
	if got := g.count(fmt.Sprintf("audit_entries WHERE action = 'retention.changed' AND actor_id = '%s' AND target_id = '%s'", g.admin.UserID, g.admin.OrgID)); got != 4 {
		t.Errorf("%d audit entries for 4 changes", got)
	}
	if got := g.count(`audit_entries WHERE action = 'retention.changed' AND before->>'keep_months' IS NULL AND after->>'keep_months' = '12' AND after->'confirmed'->>'inspections' = '1'`); got != 1 {
		t.Errorf("%d audit entries with what was confirmed, want 1", got)
	}
}

func TestRemovalWaitsAfterRestore(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	start := g.clock.Now()
	id := g.signedAt(start)
	g.keep(12)
	g.setClock(months(start, 13))
	due, none := api.RemovalCounts{Inspections: 1}, api.RemovalCounts{}
	resume := func(confirmed api.RemovalCounts) *httptest.ResponseRecorder {
		t.Helper()
		return send(t, s, g.admin, http.MethodPost, resumePath, asJSON(t, api.RemovalConfirmation{Confirmed: confirmed}))
	}
	confirmations := func(want int) {
		t.Helper()
		if got := g.count("audit_entries WHERE action = 'retention.confirmed'"); got != want {
			t.Errorf("%d confirmations in the audit log, want %d", got, want)
		}
	}
	running := api.Retention{KeepMonths: new(12), NextRemoval: due}
	if got := decode[api.Retention](t, resume(none), http.StatusOK); !reflect.DeepEqual(got, running) {
		t.Errorf("without a pause: %+v, want %+v", got, running)
	}
	confirmations(0)

	// Another org confirms only for itself.
	other := garage{lane: g.lane}
	other.admin = newOtherFleet(t, s)
	g.asOwner("UPDATE orgs SET restored_backup_at = '2026-12-30 03:15Z'")
	decode[api.Retention](t, send(t, s, other.admin, http.MethodPost, resumePath, asJSON(t, api.RemovalConfirmation{})), http.StatusOK)
	confirmations(1)

	paused := running
	paused.RestoredBackupAt = new(utc("2026-12-30 03:15"))
	wantPaused := func(what string) {
		t.Helper()
		if got := g.retention(); !reflect.DeepEqual(got, paused) {
			t.Errorf("%s: %+v, want %+v", what, got, paused)
		}
		if got, err := s.retention().RemoveExpired(t.Context()); err != nil || got != none {
			t.Errorf("%s: removed %+v, %v; want nothing", what, got, err)
		}
		// Not even if the function for it is called directly.
		if _, err := s.Pool.Exec(t.Context(), "SELECT remove_expired_records($1, $2, $3)", g.admin.OrgID, g.truck.Id, g.clock.Now()); err != nil {
			t.Fatal(err)
		}
		if !g.has(id) {
			t.Fatalf("%s: the inspection is gone", what)
		}
	}
	wantPaused("after a restore")
	wantProblem(t, resume(none), http.StatusConflict, "removal_not_confirmed")
	wantPaused("with other numbers")
	paused.KeepMonths = new(6)
	g.keep(6)
	wantPaused("with another setting")
	confirmations(1)

	running.KeepMonths = new(6)
	if got := decode[api.Retention](t, resume(due), http.StatusOK); !reflect.DeepEqual(got, running) {
		t.Errorf("confirmed: %+v, want %+v", got, running)
	}
	where := fmt.Sprintf(`audit_entries WHERE action = 'retention.confirmed' AND actor_id = '%s' AND target_id = '%s' AND before = '{"restored_backup_at":"2026-12-30T03:15:00Z"}'
		AND after->>'keep_months' = '6' AND after->'confirmed'->>'inspections' = '1'`, g.admin.UserID, g.admin.OrgID)
	if got := g.count(where); got != 1 {
		t.Errorf("%d audit entries for the confirmation, want 1", got)
	}
	g.removes("confirmed", due)
}

func TestFailedRunLeavesNoOrphans(t *testing.T) {
	t.Parallel()
	s, m := newPhotoServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.keep(4)
	first, second := g.truck, g.add("T-2", "")
	photo := map[uuid.UUID]uuid.UUID{} // by vehicle
	for i, v := range []api.Vehicle{first, second} {
		g.truck = v
		sub, d := g.broken("Cracked")
		wantUploaded(t, upload(t, s, g.driver, d.PhotoIds[0], picture(t, 8, byte(i+1))))
		photo[v.Id] = d.PhotoIds[0]
		g.submit(sub)
		g.force(d.Id, "resolved")
	}
	wantUploaded(t, upload(t, s, g.driver, newID(), picture(t, 8, 9))) // of no record
	g.setClock(months(g.clock.Now(), 5))
	each := api.RemovalCounts{Inspections: 1, Defects: 1, Photos: 1}
	run := func(what string, want api.RemovalCounts, fails bool) {
		t.Helper()
		got, err := s.retention().RemoveExpired(t.Context())
		if got != want || (err != nil) != fails {
			t.Errorf("%s: removed %+v, %v; want %+v", what, got, err, want)
		}
	}
	left := func(what string, objects, rows, waiting int) {
		t.Helper()
		if len(m.content) != objects || g.count("photos") != rows || g.count("removed_photos") != waiting {
			t.Errorf("%s: %d photos in the storage, %d in the database and %d to delete; want %d, %d and %d", what,
				len(m.content), g.count("photos"), g.count("removed_photos"), objects, rows, waiting)
		}
	}

	// The last statement for the second vehicle fails, and the storage is out of reach.
	g.asOwner(`CREATE FUNCTION fail() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RAISE ''no''; END'`)
	g.asOwner(fmt.Sprintf(`CREATE TRIGGER fail BEFORE INSERT ON audit_entries FOR EACH ROW WHEN (NEW.target_id = '%s') EXECUTE FUNCTION fail()`, second.Id))
	m.broken = errors.New("out of reach")
	run("both problems", each, true)
	left("both problems", 3, 2, 1)
	if got := g.count(fmt.Sprintf("defects WHERE vehicle_id = '%s'", second.Id)); got != 1 {
		t.Errorf("the second vehicle has %d defects, want 1", got)
	}
	m.broken = nil
	if rec := send(t, s, g.admin, http.MethodGet, photoPath(photo[second.Id]), ""); rec.Code != http.StatusOK {
		t.Errorf("the photo of a record that is still there: status %d", rec.Code)
	}

	run("the storage is back", api.RemovalCounts{}, true)
	left("the storage is back", 2, 2, 0)
	g.asOwner("DROP TRIGGER fail ON audit_entries")
	run("nothing is wrong", each, false)
	left("nothing is wrong", 1, 1, 0)
	run("once more", api.RemovalCounts{}, false)
	if count, err := s.photos().RemoveUnused(t.Context()); err != nil || count != 1 {
		t.Errorf("removed %d unused photos, %v; want 1", count, err)
	}
	left("at the end", 0, 0, 0)
}

// A photo that arrived days ago may belong to a record that is still on its way.
func TestRecentPhotosStayForAWeek(t *testing.T) {
	t.Parallel()
	s, m := newPhotoServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.keep(4)
	sub, d := g.broken("Cracked")
	g.submit(sub)
	g.force(d.Id, "resolved")
	g.setClock(months(g.clock.Now(), 5))
	wantUploaded(t, upload(t, s, g.driver, d.PhotoIds[0], picture(t, 8, 1)))
	if got, err := s.retention().RemoveExpired(t.Context()); err != nil || got != (retention.Counts{Inspections: 1, Defects: 1}) {
		t.Errorf("removed %+v, %v", got, err)
	}
	g.setClock(g.clock.Now().Add(8 * 24 * time.Hour))
	if count, err := s.photos().RemoveUnused(t.Context()); err != nil || count != 1 || len(m.content) != 0 {
		t.Errorf("removed %d, %v, and %d are left", count, err, len(m.content))
	}
}

func TestRemovingExpectedInspections(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	g := garage{lane: w.lane, mechanic: w.person("Max", api.RoleMechanic), manager: w.person("Mia", api.RoleManager)}
	g.keep(4)
	now := w.at("28 20:00")
	later := w.send(now)
	w.send(now.Add(-time.Hour)) // which takes the place of the other, whose name stays in the history
	w.want("two on one day", "28", "late", new(w.find("?day=2026-12-28")[0].Inspection.Id), "due>late inspection")
	now = w.at("29 20:00")
	sub, d := g.broken("Cracked")
	sub.Record.Signature.SignedAt = now
	g.submit(sub)
	w.send(now.Add(-time.Hour)) // clean, and counts for the day
	w.at("30 20:00")
	w.markMissed(1)
	rows := func() int { return g.count("expected_inspections WHERE day <= '2026-12-30'") }

	g.setClock(utc("2027-04-29 04:00")) // still April 28
	g.removes("on the last day", api.RemovalCounts{})
	g.setClock(utc("2027-04-29 05:00"))
	g.removes("the first day", api.RemovalCounts{Inspections: 2, ExpectedInspections: 1})
	if g.has(later) || rows() != 2 {
		t.Errorf("%d rows are left, want 2", rows())
	}
	// A report with an open defect also keeps the entry of its day, and what counts for that.
	g.setClock(utc("2027-05-03 05:00")) // which ends the period of the entries through January 2
	if got, err := s.retention().RemoveExpired(t.Context()); err != nil || got != (api.RemovalCounts{ExpectedInspections: 4}) {
		t.Errorf("removed %+v, %v; want the missed ones", got, err)
	}
	g.force(d.Id, "resolved")
	g.setClock(utc("2027-10-03 05:00"))
	got, err := s.retention().RemoveExpired(t.Context())
	if err != nil || got.Inspections != 2 || got.Defects != 1 || rows() != 0 {
		t.Errorf("removed %+v, %v, and %d rows are left", got, err, rows())
	}
}

func TestOpenTagProblemsKeepTheirReports(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.keep(4)
	g.reported(g.cannotScan(g.front, "tag_missing", g.clock.Now()))
	g.setClock(g.clock.Now().Add(time.Hour))
	g.reported(g.cannotScan(g.rear, "phone_no_nfc", g.clock.Now()))
	g.setClock(months(g.clock.Now(), 5))
	g.removes("an open task", api.RemovalCounts{Inspections: 1})
	g.wantReports("an open task", map[uuid.UUID]int{g.front: 1})
	task := g.repairTasks()[0]
	if rec := send(t, s, g.admin, http.MethodPost, closeTaskPath(task.Id), `{"reason":"Cleaned"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	g.removes("a closed task", api.RemovalCounts{Inspections: 1})
	if got := g.count("tag_repair_tasks"); got != 0 {
		t.Errorf("%d tasks are left", got)
	}
}

func TestUsedReadsStayUsed(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	g := garage{lane: l}
	g.keep(4)
	tap := l.tap(l.tag, 1, 7)
	l.wantVerdict(l.tapped(tap, l.clock.Now()), "strong [] []")
	g.setClock(months(g.clock.Now(), 5))
	g.removes("later", api.RemovalCounts{Inspections: 1})
	l.wantVerdict(l.tapped(tap, l.clock.Now()), "rejected [replay] []")
}

// Only the function for it can delete records, and it decides itself which ones.
func TestServerCannotDeleteOtherRecords(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.signedAt(g.clock.Now())
	for _, table := range []string{"inspections", "signatures", "defects", "certifications", "report_reviews", "legal_holds"} {
		if _, err := s.Pool.Exec(t.Context(), "DELETE FROM "+table); !isPermissionDenied(err) {
			t.Errorf("delete from %s: %v, want a refusal", table, err)
		}
	}
	remove := func(at time.Time) {
		t.Helper()
		if _, err := s.Pool.Exec(t.Context(), "SELECT remove_expired_records($1, $2, $3)", g.admin.OrgID, g.truck.Id, at); err != nil {
			t.Fatal(err)
		}
		if !g.has(id) {
			t.Error("the inspection is gone")
		}
	}
	remove(g.clock.Now().AddDate(10, 0, 0)) // everything is kept
	g.keep(4)
	remove(g.clock.Now())
}

func retentionCalls(hold uuid.UUID) [][3]string {
	return [][3]string{
		{http.MethodGet, retentionPath, ""},
		{http.MethodPut, retentionPath, `{"keep_months":null}`},
		{http.MethodGet, previewPath + "4", ""},
		{http.MethodPost, resumePath, `{"confirmed":{"inspections":0,"defects":0,"report_reviews":0,"expected_inspections":0,"photos":0}}`},
		{http.MethodGet, legalHoldsPath, ""},
		{http.MethodPost, legalHoldsPath, `{"from_day":"2027-01-01","reason":"x"}`},
		{http.MethodPost, releaseLegalPath(hold), `{"reason":"x"}`},
	}
}

func TestRetentionIsForAdmins(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	for _, actor := range []access.Actor{g.driver, g.mechanic, g.manager, g.certifier()} {
		for _, call := range retentionCalls(newID()) {
			wantProblem(t, send(t, s, actor, call[0], call[1], call[2]), http.StatusForbidden, "forbidden")
		}
	}
}

func TestRetentionStaysInTheOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.signedAt(g.clock.Now())
	hold := g.legalHold(`{"to_day":"2026-01-01","reason":"Old"}`)
	g.setClock(months(g.clock.Now(), 12))

	other := garage{lane: g.lane}
	other.admin = newOtherFleet(t, s)
	if got := other.preview(4); got != (api.RemovalCounts{}) {
		t.Errorf("the other org would remove %+v", got)
	}
	other.keep(4)
	other.removes("the other org", api.RemovalCounts{})
	if !g.has(id) || g.retention().KeepMonths != nil {
		t.Error("the other org's setting counts here")
	}
	if list := decode[api.LegalHoldList](t, send(t, s, other.admin, http.MethodGet, legalHoldsPath, ""), http.StatusOK); len(list.Items) != 0 {
		t.Errorf("the other org sees %+v", list.Items)
	}
	wantProblem(t, send(t, s, other.admin, http.MethodPost, releaseLegalPath(hold.Id), `{"reason":"x"}`), http.StatusNotFound, "not_found")
	wantProblem(t, send(t, s, other.admin, http.MethodPost, legalHoldsPath, fmt.Sprintf(`{"vehicle_id":%q,"reason":"x"}`, g.truck.Id)), http.StatusBadRequest, "bad_request")

	// A hold of one org does not keep the records of another.
	send(t, s, other.admin, http.MethodPost, legalHoldsPath, `{"from_day":"2020-01-01","reason":"x"}`)
	g.keep(4)
	g.removes("this org", api.RemovalCounts{Inspections: 1})
}

func TestLegalHoldRefusals(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	admin := newFleet(t, s)
	for _, body := range []string{
		`{"reason":"Nothing"}`, `{"from_day":"2027-01-02","to_day":"2027-01-01","reason":"Backwards"}`, `{"from_day":"2027-01-02","reason":" "}`,
		`{"from_day":"2027-02-30","reason":"No such day"}`, fmt.Sprintf(`{"from_day":"2027-01-02","reason":%q}`, strings.Repeat("x", 2001)),
		fmt.Sprintf(`{"vehicle_id":%q,"reason":"Unknown"}`, newID()),
	} {
		wantProblem(t, send(t, s, admin, http.MethodPost, legalHoldsPath, body), http.StatusBadRequest, "bad_request")
	}
	wantProblem(t, send(t, s, admin, http.MethodPost, releaseLegalPath(newID()), `{"reason":"x"}`), http.StatusNotFound, "not_found")
}
