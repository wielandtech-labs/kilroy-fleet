// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

const todayPath = "/api/v1/today"

func (g garage) today(actor access.Actor, query string) api.Today {
	g.Helper()
	return decode[api.Today](g.T, send(g.T, g.s, actor, http.MethodGet, todayPath+query, ""), http.StatusOK)
}

// length reads a whole list, page by page, and returns how many items it has.
func (g garage) length(path string, query url.Values) int {
	g.Helper()
	total := 0
	query.Set("limit", "2")
	for {
		page := decode[struct {
			Items      []struct{} `json:"items"`
			NextCursor *string    `json:"next_cursor"`
		}](g.T, send(g.T, g.s, g.manager, http.MethodGet, path+"?"+query.Encode(), ""), http.StatusOK)
		total += len(page.Items)
		if page.NextCursor == nil {
			return total
		}
		query.Set("cursor", *page.NextCursor)
	}
}

// wantToday compares the numbers of one site, or of all, with those wanted, which are in the
// order of the page: missed, late, do not operate, safety defects, unverified, rejected. It also
// compares each with the length of the list that the dashboard opens for it.
func (g garage) wantToday(what string, site *uuid.UUID, days string, want ...int) {
	g.Helper()
	query, more := "", url.Values{}
	if site != nil {
		query = "?site_id=" + site.String()
		more.Set("site_id", site.String())
	}
	n := g.today(g.manager, query)
	if got := n.FromDay.Format("01-02") + " " + n.ToDay.Format("01-02"); got != days {
		g.Errorf("%s: days %s, want %s", what, got, days)
	}
	if !n.AsOf.Equal(g.clock.Now()) {
		g.Errorf("%s: as of %s", what, n.AsOf)
	}
	list := func(path, filters string) int {
		values, err := url.ParseQuery(filters)
		if err != nil {
			g.Fatal(err)
		}
		if site != nil {
			values.Set("site_id", site.String())
		}
		return g.length(path, values)
	}
	log := func(filter string) int {
		return list(logPath, fmt.Sprintf("%s&from_day=%s&to_day=%s", filter, n.FromDay, n.ToDay))
	}
	held := 0 // the dashboard filters vehicles itself
	for _, v := range g.vehicles() {
		if v.Status == api.VehicleLifecycleActive && v.VehicleStatus == api.VehicleStatusDoNotOperate && (site == nil || v.SiteId == *site) {
			held++
		}
	}
	more.Set("severity", "safety")
	counts := decode[api.DefectCounts](g.T, send(g.T, g.s, g.manager, http.MethodGet, defectCountsPath+"?"+more.Encode(), ""), http.StatusOK)
	if counts.Pending != n.SafetyDefects {
		g.Errorf("%s: the page of defects counts %d safety defects, and Today %d", what, counts.Pending, n.SafetyDefects)
	}
	for i, number := range []struct {
		name       string
		got, lists int
	}{
		{"missed", n.MissedInspections, log("result=missed")},
		{"late", n.LateInspections, log("late=true")},
		{"do not operate", n.DoNotOperateVehicles, held},
		{"safety defects", n.SafetyDefects, list(defectsPath, "severity=safety&status=open&status=in_progress&status=waiting_parts")},
		{"unverified", n.UnverifiedInspections, log("verification_level=unverified")},
		{"rejected", n.RejectedInspections, log("verification_level=rejected")},
	} {
		if number.got != want[i] || number.lists != want[i] {
			g.Errorf("%s: %s is %d and its list has %d, want %d", what, number.name, number.got, number.lists, want[i])
		}
	}
}

func TestToday(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	g := garage{w.lane, w.person("Max", api.RoleMechanic), w.person("Mia", api.RoleManager)}
	north := w.site.Id
	trucks := []api.Vehicle{w.truck, w.add("T-2", ""), w.add("T-3", ""), w.add("T-4", "")}
	west := decode[api.Site](t, send(t, s, w.admin, http.MethodPost, sitesPath, `{"name":"West","time_zone":"America/Los_Angeles"}`), http.StatusCreated)

	w.at("28 13:00")
	g.wantToday("before anything is due", nil, "12-28 12-28", 0, 0, 0, 0, 0, 0) // West has no vehicles yet

	w.setSchedule(siteSchedulePath(west.Id), everyDay, preTrip8)
	far := w.add("W-1", "")
	w.change(far, fmt.Sprintf(`{"site_id":%q}`, west.Id))
	// Everything of the 28th is over on the 29th, apart from defects and holds.
	w.at("28 18:00")
	w.markMissed(4) // the change of site leaves the row of today, which is not there yet
	g.wantToday("all missed", nil, "12-28 12-28", 4, 0, 0, 0, 0, 0)

	w.at("29 07:30") // 01:30 in Chicago, 23:30 on the 28th in Los Angeles
	g.wantToday("two days", nil, "12-28 12-29", 4, 0, 0, 0, 0, 0)
	g.wantToday("the later day", &north, "12-29 12-29", 0, 0, 0, 0, 0, 0)
	g.wantToday("the earlier day", &west.Id, "12-28 12-28", 0, 0, 0, 0, 0, 0)

	inspect := func(v api.Vehicle, signed time.Time, scans ...api.ZoneScan) {
		t.Helper()
		sub := w.finished()
		sub.Record.VehicleId, sub.Record.Signature.SignedAt, sub.Record.Scans = v.Id, signed, scans
		w.submit(sub)
	}
	rejected := func() api.ZoneScan { return w.scan(w.front, text("WIFI:S:Yard;;")) }
	early := w.at("29 13:00")
	inspect(trucks[0], early) // no scans
	late := w.at("29 14:30")
	inspect(trucks[1], late, rejected())
	inspect(trucks[1], late.Add(time.Minute), rejected()) // an extra one does not count as late
	inspect(trucks[2], late)
	w.at("29 17:00") // 09:00 in Los Angeles
	w.markMissed(2)
	g.wantToday("everything", nil, "12-29 12-29", 2, 2, 0, 0, 2, 2)
	g.wantToday("north", &north, "12-29 12-29", 1, 2, 0, 0, 2, 2)
	g.wantToday("west", &west.Id, "12-29 12-29", 1, 0, 0, 0, 0, 0)

	// The number of vehicles differs from that of defects.
	g.report(trucks[0], "safety")
	second := g.report(trucks[0], "safety")
	g.report(trucks[1], "minor")
	decode[api.VehicleHold](t, g.hold(trucks[1], "Insurance claim"), http.StatusCreated)
	g.report(far, "safety")
	g.wantToday("defects and holds", nil, "12-29 12-29", 2, 2, 3, 3, 2, 2)
	g.wantToday("defects and holds in the north", &north, "12-29 12-29", 1, 2, 2, 2, 2, 2)
	g.apply(g.mechanic, second.Id, "status", `,"status":"in_progress"`)
	g.wantToday("in progress", &north, "12-29 12-29", 1, 2, 2, 2, 2, 2)
	g.apply(g.certifier(), second.Id, "certifications", repaired)
	g.wantToday("one certified", &north, "12-29 12-29", 1, 2, 2, 1, 2, 2)

	// A missed inspection that arrives is no longer missed, and an excused one is not late.
	inspect(trucks[3], early)
	g.wantToday("arrived", &north, "12-29 12-29", 0, 2, 2, 1, 3, 2)
	row := w.find("?day=2026-12-29&vehicle_id=" + trucks[2].Id.String())[0]
	decode[api.ExpectedInspectionDetail](t, w.excuse(row.Id, "Flat battery"), http.StatusOK)
	g.wantToday("excused", &north, "12-29 12-29", 0, 1, 2, 1, 3, 2)

	// A retired vehicle needs no attention, but its defects still have to be dealt with.
	w.change(far, `{"status":"retired"}`)
	g.wantToday("retired", &west.Id, "12-29 12-29", 1, 0, 0, 1, 0, 0)

	w.at("30 13:00")
	g.wantToday("the next day", nil, "12-30 12-30", 0, 0, 2, 2, 0, 0)
}

func TestTodayAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newGarage(t, s, newFleet(t, s))
	dana.report(dana.truck, "safety")
	for _, actor := range []access.Actor{dana.driver, dana.mechanic, dana.certifier()} {
		wantProblem(t, send(t, s, actor, http.MethodGet, todayPath, ""), http.StatusForbidden, "forbidden")
	}
	if got := dana.today(dana.admin, ""); got.SafetyDefects != 1 || got.DoNotOperateVehicles != 1 {
		t.Errorf("an admin sees %+v", got)
	}

	// Another org counts nothing of this one, and cannot find out which sites exist.
	olga := newGarage(t, s, newOtherFleet(t, s))
	olga.wantToday("another org", nil, "12-27 12-27", 0, 0, 0, 0, 0, 0)
	for _, id := range []uuid.UUID{dana.site.Id, newID()} {
		wantProblem(t, send(t, s, olga.admin, http.MethodGet, todayPath+"?site_id="+id.String(), ""), http.StatusNotFound, "not_found")
	}
	wantProblem(t, send(t, s, olga.admin, http.MethodGet, todayPath+"?site_id=north", ""), http.StatusBadRequest, "bad_request")
}
