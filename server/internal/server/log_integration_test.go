// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
)

const logPath = "/api/v1/inspection-log"

func (l lane) log(actor access.Actor, query string) api.InspectionLog {
	l.Helper()
	return decode[api.InspectionLog](l.T, send(l.T, l.s, actor, http.MethodGet, logPath+"?"+query, ""), http.StatusOK)
}

func (l lane) wantLog(query string, want ...uuid.UUID) {
	l.Helper()
	got := each(l.log(l.admin, query).Items, func(e api.InspectionLogEntry) uuid.UUID { return e.Id })
	if !slices.Equal(got, want) {
		l.Errorf("%q: %v, want %v", query, got, want)
	}
}

func TestInspectionLog(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	jo, trailer := w.person("Jo", api.RoleDriver), w.add("T-2", "")

	w.at("28 15:00")
	w.markMissed(2)
	missedOn := func(day string) uuid.UUID {
		return w.find("?day=2026-12-" + day + "&vehicle_id=" + trailer.Id.String())[0].Id
	}
	oldest := missedOn("28")
	w.wantLog("vehicle_id="+w.truck.Id.String(), w.row("28").ExpectedInspection.Id)

	// 21:30 on the 28th in Chicago is the 29th in UTC. It counts for the 28th's row.
	defect := w.finished()
	defect.Record.Signature.SignedAt = w.at("29 03:30")
	defect.Record.Answers[0].Result = "defect"
	defect.Record.Answers[0].Defect = &api.ReportedDefect{Id: newID(), Note: "Cracked", PhotoIds: []uuid.UUID{}}
	w.submit(defect)
	late := defect.Record.Id
	w.wantLog("", late, oldest) // the truck's is no longer missed

	first := w.send(w.at("29 13:00"))
	extra := w.finished() // which does not count for the row, because the first one does
	extra.Record.Signature.SignedAt, extra.Record.Signature.SignerId = w.at("30 03:30"), jo.UserID
	decode[api.Inspection](t, w.put(jo, extra), http.StatusOK)
	w.markMissed(1)
	towed := missedOn("29")
	extraID := extra.Record.Id

	want := []api.InspectionLogEntry{
		{
			Id: towed, VehicleId: trailer.Id, SiteId: w.site.Id, InspectionType: "pre_trip", Result: "missed",
			At: time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC), TimeZone: "America/Chicago",
		},
		{
			Id: late, VehicleId: w.truck.Id, SiteId: w.site.Id, InspectionType: "pre_trip", Result: "defects", Late: true,
			At: time.Date(2026, 12, 29, 3, 30, 0, 0, time.UTC), TimeZone: "America/Chicago",
			DriverId: &w.driver.UserID, VerificationLevel: new(api.ScanVerdictUnverified),
		},
	}
	all := w.log(w.admin, "").Items
	if len(all) != 5 || !reflect.DeepEqual([]api.InspectionLogEntry{all[1], all[3]}, want) {
		t.Errorf("log = %+v, want the second and fourth to be %+v", all, want)
	}

	south := decode[api.Site](t, send(t, s, w.admin, http.MethodPost, sitesPath, `{"name":"South","time_zone":"UTC"}`), http.StatusCreated)
	for query, ids := range map[string][]uuid.UUID{
		"":                                              {extraID, towed, first, late, oldest},
		"site_id=" + w.site.Id.String():                 {extraID, towed, first, late, oldest},
		"site_id=" + south.Id.String():                  {},
		"vehicle_id=" + trailer.Id.String():             {towed, oldest},
		"driver_id=" + jo.UserID.String():               {extraID}, // and no missed ones
		"inspection_type=pre_trip":                      {extraID, towed, first, late, oldest},
		"inspection_type=post_trip":                     {},
		"result=missed":                                 {towed, oldest},
		"result=defects":                                {late},
		"result=no_defects":                             {extraID, first},
		"verification_level=unverified":                 {extraID, first, late},
		"verification_level=strong":                     {},
		"late=true":                                     {late},
		"late=true&to_day=2026-12-27":                   {},
		"late=false":                                    {extraID, towed, first, late, oldest},
		"from_day=2026-12-28":                           {extraID, towed, first, late, oldest},
		"from_day=2026-12-29":                           {extraID, towed, first},
		"from_day=2026-12-30":                           {},
		"to_day=2026-12-29":                             {extraID, towed, first, late, oldest},
		"to_day=2026-12-28":                             {late, oldest},
		"to_day=2026-12-27":                             {},
		"result=missed&to_day=2026-12-28":               {oldest},
		"result=missed&from_day=2026-12-29":             {towed},
		"result=missed&driver_id=" + jo.UserID.String(): {},
	} {
		w.wantLog(query, ids...)
	}

	var paged []uuid.UUID
	query := url.Values{"limit": {"1"}}
	for len(paged) < 10 {
		page := w.log(w.admin, query.Encode())
		paged = append(paged, page.Items[0].Id)
		if page.NextCursor == nil {
			break
		}
		query.Set("cursor", *page.NextCursor)
	}
	if !slices.Equal(paged, []uuid.UUID{extraID, towed, first, late, oldest}) {
		t.Errorf("page by page: %v", paged)
	}

	// A page that ended with a missed inspection still has a next one after it arrives.
	sub := w.finished()
	sub.Record.VehicleId, sub.Record.Signature.SignedAt = trailer.Id, time.Date(2026, 12, 29, 13, 30, 0, 0, time.UTC)
	w.submit(sub)
	w.wantLog("cursor="+towed.String(), sub.Record.Id, first, late, oldest)

	// Inspections stay on their day when the site gets another time zone, also those that do not
	// count for a row. If nothing was expected, the day follows the site: 03:30 UTC is 12:30 in Tokyo.
	loose := w.finished()
	loose.Record.VehicleId, loose.Record.Signature.SignedAt = trailer.Id, time.Date(2026, 12, 28, 3, 30, 0, 0, time.UTC)
	w.submit(loose)
	w.wantLog("to_day=2026-12-27", loose.Record.Id)
	w.yard.do(http.MethodPatch, sitesPath+"/"+w.site.Id.String(), `{"time_zone":"Asia/Tokyo"}`, http.StatusOK)
	w.wantLog("to_day=2026-12-27")
	w.wantLog("to_day=2026-12-28", late, oldest, loose.Record.Id)
	w.wantLog("from_day=2026-12-30")
	for _, e := range w.log(w.admin, "").Items {
		if e.Result != api.InspectionResultMissed && w.current(e.Id).TimeZone != e.TimeZone {
			t.Errorf("the log has the time zone %s, and the detail %s", e.TimeZone, w.current(e.Id).TimeZone)
		}
	}

	// The site is the one where the vehicle is now.
	w.change(w.truck, fmt.Sprintf(`{"site_id":%q}`, south.Id))
	w.wantLog("site_id="+south.Id.String(), extraID, first, late)

	for _, query := range []string{"cursor=" + newID().String(), "inspection_type=nap", "result=ok", "verification_level=good", "limit=0", "from_day=today"} {
		wantProblem(t, send(t, s, w.admin, http.MethodGet, logPath+"?"+query, ""), http.StatusBadRequest, "bad_request")
	}
}

// The log works out the level in SQL, so that it can be a filter. It must agree with the detail.
func TestLogHasTheLevelOfTheDetail(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	now := l.clock.Now()
	rear := l.create(1)[0]
	l.do(rear, "assign", place(l.truck, l.rear, ""))
	l.setClock(now.Add(24 * time.Hour))
	now = l.clock.Now()

	const good, copied, bad, failed = "good", "copied", "bad", "failed"
	scan := func(zone uuid.UUID, kind string) api.ZoneScan {
		tag := l.tag
		if zone == l.rear {
			tag = rear
		}
		out := l.scan(zone, l.address(tag))
		switch kind {
		case bad:
			out.Raw = text("WIFI:S:Yard;;")
		case failed:
			out.Method, out.Raw, out.Reason = "none", nil, new(api.NoScanReasonTagMissing)
		}
		return out
	}
	counter := uint32(0)
	secure := func(tag api.Tag, zone uuid.UUID, uid byte) api.ZoneScan {
		counter++
		out := l.scan(zone, l.tap(tag, uid, counter))
		out.Method, out.PhoneTime = "nfc_secure", now
		return out
	}
	levels := map[string]int{}
	check := func(name, want string, scans ...api.ZoneScan) {
		t.Helper()
		sub := l.finished()
		sub.Record.Scans = scans
		l.submit(sub)
		levels[want]++
		detail, entry := l.current(sub.Record.Id).VerificationLevel, l.log(l.admin, "limit=200").Items
		at := slices.IndexFunc(entry, func(e api.InspectionLogEntry) bool { return e.Id == sub.Record.Id })
		if got := entry[at].VerificationLevel; got == nil || detail == nil || string(*got) != want || *detail != *got {
			t.Errorf("%s: the log says %v and the detail %v, want %s", name, got, detail, want)
		}
	}
	check("no scans", "unverified")
	check("one zone", "unverified", scan(l.front, copied))
	check("both zones", "basic", scan(l.front, copied), scan(l.rear, copied))
	check("a failed scan", "unverified", scan(l.front, copied), scan(l.rear, failed))
	check("a bad scan", "rejected", scan(l.front, bad), scan(l.rear, failed))
	check("a second try", "basic", scan(l.front, bad), scan(l.front, copied), scan(l.rear, failed), scan(l.rear, copied))
	l.secure(rear, 2)
	check("one secure zone", "basic", secure(l.tag, l.front, 1), scan(l.rear, good))
	check("secure zones", "strong", secure(l.tag, l.front, 1), secure(rear, l.rear, 2))
	keys := l.s.TagKeys
	l.s.TagKeys = tagcrypto.MasterKeys{}
	check("no key", "pending", secure(l.tag, l.front, 1), scan(l.rear, bad))
	check("no key, other zone missing", "pending", secure(l.tag, l.front, 1))
	l.s.TagKeys = keys

	for level, count := range levels {
		if got := l.log(l.admin, "limit=200&verification_level="+level).Items; len(got) != count {
			t.Errorf("%d inspections with the level %s, want %d", len(got), level, count)
		}
	}
	// After the scans are judged again, the latest verdict counts.
	l.recompute(true)
	if got := l.log(l.admin, "verification_level=pending").Items; len(got) != 0 {
		t.Errorf("still pending: %+v", got)
	}

	// No level if no zone needs a scan.
	open := newZone("Cab", newComponent("Horn", allItems...))
	open.RequiresScan = new(false)
	version := l.publish(l.save(l.draft(l.kind, "pre_trip", nil), zones(open)))
	sub := l.finished()
	sub.Record.TemplateVersionId, sub.Record.Scans = version.Id, nil
	sub.Record.Answers = []api.InspectionAnswer{{Id: newID(), ComponentId: version.Zones[0].Components[0].Id, Result: "ok"}}
	l.submit(sub)
	entries := l.log(l.admin, "limit=200").Items
	at := slices.IndexFunc(entries, func(e api.InspectionLogEntry) bool { return e.Id == sub.Record.Id })
	if got := entries[at].VerificationLevel; got != nil || l.current(sub.Record.Id).VerificationLevel != nil {
		t.Errorf("without scans to make, the level is %s", *got)
	}
}

func TestInspectionLogAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newWatch(t, s, newFleet(t, s))
	dana.at("28 15:00")
	dana.markMissed(1)
	missed := dana.row("28").ExpectedInspection.Id
	id := dana.send(dana.at("29 13:00"))
	for _, role := range []api.Role{api.RoleDriver, api.RoleMechanic} {
		wantProblem(t, send(t, s, dana.person("Max-"+string(role), role), http.MethodGet, logPath, ""), http.StatusForbidden, "forbidden")
	}
	if got := dana.log(dana.person("Mia", api.RoleManager), "").Items; len(got) != 2 {
		t.Errorf("a manager sees %+v", got)
	}

	// Another org sees nothing, and cannot find out which IDs exist.
	olga := newLane(t, s, newOtherFleet(t, s))
	for _, query := range []string{"", "vehicle_id=" + dana.truck.Id.String(), "site_id=" + dana.site.Id.String(), "driver_id=" + dana.driver.UserID.String()} {
		olga.wantLog(query)
	}
	for _, cursor := range []uuid.UUID{missed, id} {
		wantProblem(t, send(t, s, olga.admin, http.MethodGet, logPath+"?cursor="+cursor.String(), ""), http.StatusBadRequest, "bad_request")
	}
}
