// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/devices"
)

const (
	appPhonesPath    = "/api/v1/phones"
	crashReportsPath = "/api/v1/crash-reports"
)

func newPhoneGarage(t *testing.T) garage {
	t.Helper()
	s := newUserServer(t)
	return newGarage(t, s, newFleet(t, s))
}

func (g garage) encode(v any) string {
	g.Helper()
	text, err := json.Marshal(v)
	if err != nil {
		g.Fatal(err)
	}
	return string(text)
}

// reportPhone lets a phone say that it holds these reports.
func (g garage) reportPhone(actor access.Actor, phone uuid.UUID, unsent ...api.UnsentReport) {
	g.Helper()
	for i := range unsent {
		unsent[i].PhotoIds = append([]uuid.UUID{}, unsent[i].PhotoIds...)
	}
	body := g.encode(api.PhoneReport{
		Name: "Yard phone", AppVersion: "1.4.0", Platform: "android 36", PhoneTimeAtSync: g.clock.Now(), Unsent: append([]api.UnsentReport{}, unsent...),
	})
	if rec := send(g.T, g.s, actor, http.MethodPut, appPhonesPath+"/"+phone.String(), body); rec.Code != http.StatusNoContent {
		g.Fatalf("report phone = %d %s", rec.Code, rec.Body)
	}
}

func (g garage) reportCrash(actor access.Actor, id uuid.UUID, r api.NewCrashReport) {
	g.Helper()
	if r.Source == "" {
		r.Source = api.CrashSourceApp
	}
	r.Version, r.Platform, r.PhoneTimeAtSync = "1.4.0", "android 36", g.clock.Now()
	if r.HappenedAt.IsZero() {
		r.HappenedAt = g.clock.Now()
	}
	if rec := send(g.T, g.s, actor, http.MethodPut, crashReportsPath+"/"+id.String(), g.encode(r)); rec.Code != http.StatusNoContent {
		g.Fatalf("report crash = %d %s", rec.Code, rec.Body)
	}
}

func (g garage) appPhones() []api.Phone {
	g.Helper()
	return decode[api.PhoneList](g.T, send(g.T, g.s, g.manager, http.MethodGet, appPhonesPath, ""), http.StatusOK).Items
}

func (g garage) crashes(query string) api.CrashReportList {
	g.Helper()
	return decode[api.CrashReportList](g.T, send(g.T, g.s, g.admin, http.MethodGet, crashReportsPath+query, ""), http.StatusOK)
}

func (g garage) unsent(id uuid.UUID, signedAgo time.Duration) api.UnsentReport {
	return api.UnsentReport{Id: id, Kind: api.UnsentKindInspection, DriverId: g.driver.UserID, UnitNumber: "T-1", SignedAt: g.clock.Now().Add(-signedAgo)}
}

func TestPhonesSayWhatTheyHold(t *testing.T) {
	t.Parallel()
	g := newPhoneGarage(t)
	phone, refusal := newID(), "vehicle_not_found"
	refused, late, fresh := g.unsent(newID(), time.Hour), g.unsent(newID(), 25*time.Hour), g.unsent(newID(), time.Minute)
	refused.Refusal, fresh.Kind = &refusal, api.UnsentKindReview
	// Another user's session sends it, as on a shared phone.
	g.reportPhone(g.mechanic, phone, refused, late, fresh)

	phones := g.appPhones()
	if len(phones) != 1 || phones[0].Id != phone || phones[0].ReportedBy != g.mechanic.UserID || !phones[0].ReportedAt.Equal(g.clock.Now()) {
		t.Fatalf("phones = %+v", phones)
	}
	held := phones[0].Held
	if len(held) != 3 || held[0].Id != late.Id || held[1].Id != refused.Id || held[2].Id != fresh.Id {
		t.Fatalf("held = %+v, want the earliest first", held)
	}
	if !held[0].NeedsAttention || !held[1].NeedsAttention || held[2].NeedsAttention {
		t.Errorf("held = %+v, want the late and the refused one to need attention", held)
	}
	if held[1].DriverId != g.driver.UserID || held[1].UnitNumber != "T-1" || held[1].Refusal == nil || *held[1].Refusal != refusal {
		t.Errorf("held = %+v", held[1])
	}
	if n := g.today(g.manager, "").PhonesNeedingAttention; n != 1 {
		t.Errorf("phones on Today = %d, want 1", n)
	}

	// A new report replaces the last one.
	g.reportPhone(g.driver, phone, fresh)
	if phones = g.appPhones(); len(phones) != 1 || len(phones[0].Held) != 1 || g.today(g.manager, "").PhonesNeedingAttention != 0 {
		t.Errorf("phones = %+v, want one report that needs no attention", phones)
	}
	g.reportPhone(g.driver, phone)
	if phones = g.appPhones(); len(phones) != 1 || len(phones[0].Held) != 0 {
		t.Errorf("phones = %+v, want one that holds nothing", phones)
	}
}

// The phone may have no chance to say that something arrived.
func TestArrivedReportsAreNotHeld(t *testing.T) {
	t.Parallel()
	s, _ := newPhotoServer(t)
	g := newGarage(t, s, newFleet(t, s))
	sub, d := g.broken("Leak")
	photo := newID()
	d.PhotoIds = []uuid.UUID{photo}
	held := g.unsent(sub.Record.Id, 0)
	held.PhotoIds = []uuid.UUID{photo}
	g.reportPhone(g.driver, newID(), held)
	count := func() int { return len(g.appPhones()[0].Held) }

	g.submit(sub)
	if count() != 1 {
		t.Error("the report counts as complete without its photo")
	}
	wantUploaded(t, upload(t, s, g.driver, photo, []byte(testPhoto)))
	if count() != 0 {
		t.Error("the report is still held, although the server has all of it")
	}
}

func TestPhoneClockIsCorrected(t *testing.T) {
	t.Parallel()
	g := newPhoneGarage(t)
	ahead := g.clock.Now().Add(48 * time.Hour)
	u := g.unsent(newID(), 0)
	u.SignedAt, u.PhotoIds = ahead.Add(-30*time.Hour), []uuid.UUID{}
	body := g.encode(api.PhoneReport{Name: "Phone", AppVersion: "1", Platform: "ios 26", PhoneTimeAtSync: ahead, Unsent: []api.UnsentReport{u}})
	send(t, g.s, g.driver, http.MethodPut, appPhonesPath+"/"+newID().String(), body)
	if held := g.appPhones()[0].Held[0]; !held.SignedAt.Equal(g.clock.Now().Add(-30*time.Hour)) || !held.NeedsAttention {
		t.Errorf("held = %+v, want it signed 30 hours ago", held)
	}
}

func TestForgetPhone(t *testing.T) {
	t.Parallel()
	g := newPhoneGarage(t)
	phone, report := newID(), g.unsent(newID(), time.Hour)
	g.reportPhone(g.driver, phone, report)
	path := appPhonesPath + "/" + phone.String()
	for _, actor := range []access.Actor{g.driver, g.mechanic, g.manager} {
		wantProblem(t, send(t, g.s, actor, http.MethodDelete, path, ""), http.StatusForbidden, "forbidden")
	}
	if rec := send(t, g.s, g.admin, http.MethodDelete, path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("forget = %d %s", rec.Code, rec.Body)
	}
	wantProblem(t, send(t, g.s, g.admin, http.MethodDelete, path, ""), http.StatusNotFound, "not_found")
	if phones := g.appPhones(); len(phones) != 0 {
		t.Errorf("phones = %+v, want none", phones)
	}
	var before string
	err := g.s.Pool.QueryRow(t.Context(), "SELECT before FROM audit_entries WHERE action = 'phone.forgotten' AND target_id = $1 AND actor_id = $2", phone, g.admin.UserID).Scan(&before)
	if err != nil || !strings.Contains(before, report.Id.String()) || !strings.Contains(before, "T-1") {
		t.Errorf("the audit log has %s (%v), want what the phone held", before, err)
	}
	g.reportPhone(g.driver, phone, report)
	if len(g.appPhones()) != 1 {
		t.Error("a phone that reports again is not back")
	}
}

func TestPhoneReportsAreChecked(t *testing.T) {
	t.Parallel()
	g := newPhoneGarage(t)
	valid := g.unsent(newID(), 0)
	valid.PhotoIds = []uuid.UUID{}
	for what, change := range map[string]func(*api.PhoneReport){
		"no name":      func(r *api.PhoneReport) { r.Name = " " },
		"no version":   func(r *api.PhoneReport) { r.AppVersion = "" },
		"no platform":  func(r *api.PhoneReport) { r.Platform = "" },
		"unknown kind": func(r *api.PhoneReport) { r.Unsent[0].Kind = "defect" },
		"no unit":      func(r *api.PhoneReport) { r.Unsent[0].UnitNumber = "" },
		"no refusal":   func(r *api.PhoneReport) { r.Unsent[0].Refusal = new(string) },
		"too many": func(r *api.PhoneReport) {
			for len(r.Unsent) <= 200 {
				r.Unsent = append(r.Unsent, valid)
			}
		},
	} {
		r := api.PhoneReport{Name: "Phone", AppVersion: "1", Platform: "ios 26", PhoneTimeAtSync: g.clock.Now(), Unsent: []api.UnsentReport{valid}}
		change(&r)
		rec := send(t, g.s, g.driver, http.MethodPut, appPhonesPath+"/"+newID().String(), g.encode(r))
		if rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("%s = %d %s", what, rec.Code, rec.Body)
		}
	}
	if phones := g.appPhones(); len(phones) != 0 {
		t.Errorf("phones = %+v, want none", phones)
	}
}

func TestCrashReports(t *testing.T) {
	t.Parallel()
	g := newPhoneGarage(t)
	phone, first := newID(), newID()
	g.reportPhone(g.driver, phone)
	screen := "/zone"
	crash := api.NewCrashReport{Message: "Cannot read https://kilroy.example.com/t/abcdefghijklmnopqrstuvwxyz", Stack: "at Zone\npassword=hunter22", Screen: &screen, PhoneId: &phone}
	g.reportCrash(g.driver, first, crash)
	crash.Message = "Something else"
	g.reportCrash(g.driver, first, crash)

	found := g.crashes("").Items
	if len(found) != 1 || found[0].UserId != g.driver.UserID || found[0].PhoneName == nil || *found[0].PhoneName != "Yard phone" || *found[0].Screen != screen {
		t.Fatalf("crash reports = %+v, want the first one only", found)
	}
	if text := found[0].Message + found[0].Stack; strings.Contains(text, "abcdefgh") || strings.Contains(text, "hunter22") || !strings.Contains(text, "at Zone") {
		t.Errorf("the report has %q", text)
	}

	g.setClock(g.clock.Now().Add(time.Minute))
	second := newID()
	g.reportCrash(g.manager, second, api.NewCrashReport{Source: api.CrashSourceDashboard, Message: "Later"})
	page := g.crashes("?limit=1")
	if len(page.Items) != 1 || page.Items[0].Id != second || page.NextCursor == nil {
		t.Fatalf("first page = %+v, want the latest", page)
	}
	if page = g.crashes("?limit=1&cursor=" + *page.NextCursor); len(page.Items) != 1 || page.Items[0].Id != first || page.NextCursor != nil {
		t.Errorf("second page = %+v", page)
	}
	wantProblem(t, send(t, g.s, g.admin, http.MethodGet, crashReportsPath+"?cursor="+newID().String(), ""), http.StatusBadRequest, "bad_request")
	for _, actor := range []access.Actor{g.driver, g.mechanic, g.manager} {
		wantProblem(t, send(t, g.s, actor, http.MethodGet, crashReportsPath, ""), http.StatusForbidden, "forbidden")
	}
}

func TestCrashReportsAreLimited(t *testing.T) {
	t.Parallel()
	g := newPhoneGarage(t)
	last := uuid.Nil
	for range 50 {
		last = newID()
		g.reportCrash(g.driver, last, api.NewCrashReport{Message: "Again"})
	}
	body := fmt.Sprintf(`{"source":"app","version":"1","platform":"x","message":"Again","stack":"","happened_at":%[1]q,"phone_time_at_sync":%[1]q}`, g.clock.Now().Format(time.RFC3339))
	wantProblem(t, send(t, g.s, g.driver, http.MethodPut, crashReportsPath+"/"+newID().String(), body), http.StatusTooManyRequests, "too_many_crash_reports")
	g.reportCrash(g.driver, last, api.NewCrashReport{Message: "Again"}) // whose answer got lost
	g.reportCrash(g.mechanic, newID(), api.NewCrashReport{Message: "Someone else"})
	g.setClock(g.clock.Now().Add(24*time.Hour + time.Second))
	g.reportCrash(g.driver, newID(), api.NewCrashReport{Message: "Next day"})
}

func TestOldDeviceReportsAreRemoved(t *testing.T) {
	t.Parallel()
	g := newPhoneGarage(t)
	empty, holding, recent := newID(), newID(), newID()
	g.reportPhone(g.driver, empty)
	g.reportPhone(g.driver, holding, g.unsent(newID(), 0))
	g.reportCrash(g.driver, newID(), api.NewCrashReport{Message: "Old"})
	g.setClock(g.clock.Now().Add(91 * 24 * time.Hour))
	g.reportPhone(g.driver, recent)
	g.reportCrash(g.driver, newID(), api.NewCrashReport{Message: "New"})
	if err := (devices.Cleaner{Store: g.s.devices(), Logger: g.s.Logger}).Work(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if phones := g.appPhones(); len(phones) != 2 || phones[0].Id != holding || phones[1].Id != recent {
		t.Errorf("phones = %+v, want the one that holds something and the recent one", phones)
	}
	if left := g.crashes("").Items; len(left) != 1 || left[0].Message != "New" {
		t.Errorf("crash reports = %+v, want the new one", left)
	}
}
