// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

const (
	repairTasksPath     = "/api/v1/tag-repair-tasks"
	unverifiedZonesPath = "/api/v1/unverified-zones"
)

func closeTaskPath(id uuid.UUID) string { return repairTasksPath + "/" + id.String() + "/close" }

func (y tagged) repairTasks() []api.TagRepairTask {
	y.Helper()
	return decode[api.TagRepairTaskList](y.T, send(y.T, y.s, y.admin, http.MethodGet, repairTasksPath, ""), http.StatusOK).Items
}

// cannotScan returns a scan that failed at a time, with a photo.
func (l lane) cannotScan(zone uuid.UUID, reason api.NoScanReason, at time.Time) api.ZoneScan {
	return api.ZoneScan{Id: newID(), ZoneId: zone, Method: api.ScanMethodNone, Reason: &reason, PhoneTime: at, PhotoIds: []uuid.UUID{newID()}}
}

// reported submits an inspection of the truck with these scans.
func (l lane) reported(scans ...api.ZoneScan) api.Inspection {
	l.Helper()
	sub := l.finished()
	sub.Record.Scans = scans
	return l.submit(sub)
}

// wantReports checks how many reports each open task has.
func (l lane) wantReports(what string, want map[uuid.UUID]int) {
	l.Helper()
	got := map[uuid.UUID]int{}
	for _, task := range l.repairTasks() {
		got[task.ZoneId] = task.ReportCount
	}
	if !reflect.DeepEqual(got, want) {
		l.Errorf("%s: open tasks have %v reports by zone, want %v", what, got, want)
	}
}

func TestFiveReportsMakeOneTask(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	other := l.add("T-2", "")
	start := l.clock.Now()
	drivers := []string{"Ann", "Ben", "Cam", "Dee", "Eli"}
	var last api.Inspection
	for i, name := range drivers {
		l.setClock(start.Add(time.Duration(i+1) * 24 * time.Hour))
		l.driver = l.person(name, api.RoleDriver)
		reason := api.NoScanReasonTagMissing
		if i == len(drivers)-1 {
			reason = api.NoScanReasonTagUnreadable
		}
		sub := l.finished()
		sub.Record.Scans = []api.ZoneScan{l.cannotScan(l.front, reason, l.clock.Now().Add(-time.Hour))}
		if i == len(drivers)-1 {
			sub.Record.Scans[0].PhotoIds = []uuid.UUID{} // so the photo of the report before it is shown
		}
		before := last
		last = l.submit(sub)
		l.submit(sub) // a retry is not another report
		if i == len(drivers)-1 {
			tasks := l.repairTasks()
			if len(tasks) != 1 {
				t.Fatalf("%d tasks, want 1: %+v", len(tasks), tasks)
			}
			want := api.TagRepairTask{
				Id: tasks[0].Id, VehicleId: l.truck.Id, ZoneId: l.front, ZoneName: "Front", ReportCount: 5,
				FirstReportedAt: start.Add(23 * time.Hour), LastReportedAt: l.clock.Now().Add(-time.Hour), LastReason: "tag_unreadable",
				LastInspectionId: last.Record.Id, PhotoIds: before.Record.Scans[0].PhotoIds,
			}
			if !reflect.DeepEqual(tasks[0], want) {
				t.Errorf("task %+v, want %+v", tasks[0], want)
			}
		}
	}

	// Another zone and another vehicle have tasks of their own.
	l.reported(l.cannotScan(l.rear, "tag_missing", l.clock.Now()))
	l.wantReports("another zone", map[uuid.UUID]int{l.front: 5, l.rear: 1})
	l.truck = other
	l.reported(l.cannotScan(l.front, "tag_missing", l.clock.Now()))
	if got := l.repairTasks(); len(got) != 3 || got[2].VehicleId != other.Id || got[2].ReportCount != 1 {
		t.Errorf("tasks with another vehicle = %+v", got)
	}
}

func TestReportsAtTheSameTimeMakeOneTask(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	const count = 5
	codes := make(chan int, count)
	for range count {
		sub := l.finished()
		sub.Record.Scans = []api.ZoneScan{l.cannotScan(l.front, "tag_missing", l.clock.Now())}
		go func() { codes <- l.put(l.driver, sub).Code }()
	}
	for range count {
		if code := <-codes; code != http.StatusOK {
			t.Errorf("status %d, want 200", code)
		}
	}
	l.wantReports("at once", map[uuid.UUID]int{l.front: count})
}

func TestWhatCountsAsAReport(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	at := l.clock.Now().Add(-time.Hour)
	works := l.scan(l.front, l.address(l.tag))
	for _, tt := range []struct {
		name  string
		scans []api.ZoneScan
		want  int // reports so far
	}{
		{"no scan", nil, 0},
		{"no NFC", []api.ZoneScan{l.cannotScan(l.front, "phone_no_nfc", at)}, 0},
		{"another reason", []api.ZoneScan{l.cannotScan(l.front, "other", at)}, 0},
		{"scanned after all", []api.ZoneScan{l.cannotScan(l.front, "tag_unreadable", works.PhoneTime.Add(-time.Minute)), works}, 0},
		{"reason corrected", []api.ZoneScan{l.cannotScan(l.front, "tag_missing", at), l.cannotScan(l.front, "other", at.Add(time.Minute))}, 0},
		{"said twice", []api.ZoneScan{l.cannotScan(l.front, "tag_missing", at), l.cannotScan(l.front, "tag_unreadable", at.Add(time.Minute))}, 1},
		{"reason given last", []api.ZoneScan{l.cannotScan(l.front, "tag_missing", at.Add(time.Minute)), l.cannotScan(l.front, "other", at)}, 2},
	} {
		l.reported(tt.scans...)
		want := map[uuid.UUID]int{}
		if tt.want > 0 {
			want[l.front] = tt.want
		}
		l.wantReports(tt.name, want)
	}
}

func TestNewTagClosesTheTask(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	report := func() {
		l.Helper()
		l.reported(l.cannotScan(l.front, "tag_unreadable", l.clock.Now()), l.cannotScan(l.rear, "tag_missing", l.clock.Now()))
		l.setClock(l.clock.Now().Add(time.Hour))
	}
	report()
	spare := l.create(4)
	l.do(l.tag, "replace", replacement(spare[0], ""))
	l.wantReports("replaced the front", map[uuid.UUID]int{l.rear: 1})
	l.do(spare[1], "assign", place(l.truck, l.rear, ""))
	l.wantReports("assigned one to the rear", map[uuid.UUID]int{})

	// The next report opens a new task. Taking the tag away does not close it, and neither does
	// a refused change.
	report()
	l.wantReports("reported again", map[uuid.UUID]int{l.front: 1, l.rear: 1})
	l.refused(spare[2], "assign", place(l.truck, l.front, ""), http.StatusConflict, "zone_has_tag")
	l.do(spare[0], "assign", place(l.truck, l.front, "")) // it is there already
	l.do(spare[0], "retire", `{"reason":"Lost"}`)
	l.wantReports("retired the tag", map[uuid.UUID]int{l.front: 1, l.rear: 1})

	// Moving a tag fixes the zone that it comes to, not the one that it leaves.
	l.do(spare[1], "assign", place(l.truck, l.front, `,"move":true`))
	l.wantReports("moved the rear tag to the front", map[uuid.UUID]int{l.rear: 1})
}

func TestCloseTaskByHand(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.reported(g.cannotScan(g.front, "tag_unreadable", g.clock.Now()))
	id := g.repairTasks()[0].Id
	for _, reason := range []string{"", "  ", strings.Repeat("x", 201)} {
		rec := send(t, s, g.manager, http.MethodPost, closeTaskPath(id), fmt.Sprintf(`{"reason":%q}`, reason))
		wantProblem(t, rec, http.StatusBadRequest, "bad_request")
	}
	g.wantReports("without a reason", map[uuid.UUID]int{g.front: 1})
	for range 2 { // the second one changes nothing
		if rec := send(t, s, g.manager, http.MethodPost, closeTaskPath(id), `{"reason":" Cleaned it "}`); rec.Code != http.StatusNoContent {
			t.Fatalf("closing = %d: %s", rec.Code, rec.Body)
		}
	}
	g.wantReports("closed", map[uuid.UUID]int{})
	g.setClock(g.clock.Now().Add(time.Hour))
	g.reported(g.cannotScan(g.front, "tag_unreadable", g.clock.Now()))
	g.setClock(g.clock.Now().Add(time.Hour))
	second := g.repairTasks()[0]
	if second.Id == id || second.ReportCount != 1 {
		t.Errorf("after closing, a report made %+v, want a new task", second)
	}
	spare := g.create(1)[0]
	g.do(g.tag, "replace", replacement(spare, ""))

	rows, _ := s.Pool.Query(t.Context(), `SELECT action || ' ' || target_id || ' ' || actor_id || ' ' || (after - 'vehicle_id' - 'zone_id')::text
		FROM audit_entries WHERE target_kind = 'tag_repair_task' AND org_id = $1 ORDER BY id`, g.admin.OrgID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		fmt.Sprintf(`tag_repair_task.closed %s %s {"reason": "Cleaned it"}`, id, g.manager.UserID),
		fmt.Sprintf(`tag_repair_task.closed %s %s {"new_tag_id": "%s"}`, second.Id, g.admin.UserID, spare.Id),
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit log:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Phones can be offline for days, so a report can arrive after its problem was dealt with.
func TestLateReports(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	start := l.clock.Now()
	day := func(n float64) time.Time { return start.Add(time.Duration(n * 24 * float64(time.Hour))) }
	reportsOf := func(id uuid.UUID) int {
		t.Helper()
		var count int
		if err := s.Pool.QueryRow(t.Context(), "SELECT count(*) FROM tag_reports WHERE org_id = $1 AND task_id = $2", l.admin.OrgID, id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}

	// The tag is replaced on day 1 without a task, and again on day 3 because of one. The task of
	// day 5 is closed by hand on day 6.
	spare := l.create(2)
	l.setClock(day(1))
	l.do(l.tag, "replace", replacement(spare[0], ""))
	l.setClock(day(2))
	l.reported(l.cannotScan(l.front, "tag_missing", day(2)))
	replaced := l.repairTasks()[0].Id
	l.setClock(day(3))
	l.do(spare[0], "replace", replacement(spare[1], ""))
	l.setClock(day(5))
	l.reported(l.cannotScan(l.front, "tag_missing", day(5)))
	checked := l.repairTasks()[0].Id
	l.setClock(day(6))
	if rec := send(t, s, l.admin, http.MethodPost, closeTaskPath(checked), `{"reason":"It is there"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("closing = %d: %s", rec.Code, rec.Body)
	}

	l.setClock(day(7))
	for _, tt := range []struct {
		name             string
		at               time.Time
		replaced, checks int
	}{
		{"about the first tag", day(0.5), 1, 1},
		{"during the first task", day(2.5), 2, 1},
		{"just before the second tag", day(3).Add(-time.Microsecond), 3, 1},
		{"during the second task", day(5.5), 3, 2},
	} {
		l.reported(l.cannotScan(l.front, "tag_missing", tt.at))
		l.wantReports(tt.name, map[uuid.UUID]int{})
		if got := [2]int{reportsOf(replaced), reportsOf(checked)}; got != [2]int{tt.replaced, tt.checks} {
			t.Errorf("%s: the closed tasks have %v reports, want %d and %d", tt.name, got, tt.replaced, tt.checks)
		}
	}
	l.reported(l.cannotScan(l.front, "tag_missing", day(6)))
	l.wantReports("at the moment that the second task closed", map[uuid.UUID]int{l.front: 1})
	l.reported(l.cannotScan(l.front, "tag_missing", day(2.5)))
	l.wantReports("an old one while a task is open", map[uuid.UUID]int{l.front: 1})
	l.reported(l.cannotScan(l.front, "tag_missing", day(0.5)))
	l.wantReports("about the first tag while a task is open", map[uuid.UUID]int{l.front: 1})

	// The phone's clock is a day behind.
	sub := l.finished()
	sub.PhoneTimeAtSync = day(6)
	sub.Record.Scans = []api.ZoneScan{l.cannotScan(l.front, "tag_missing", day(6))}
	l.submit(sub)
	if got := l.repairTasks()[0]; got.ReportCount != 2 || !got.LastReportedAt.Equal(day(7)) {
		t.Errorf("with a wrong clock: %+v, want a second report on day 7", got)
	}
}

func TestTagProblemsNeverChangeTheVehicleStatus(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	p := g.phone()
	defect := uuid.Nil
	for _, status := range []api.VehicleStatus{"ok", "open_defects", "do_not_operate"} {
		var pending []uuid.UUID
		switch status {
		case "open_defects":
			defect = g.report(g.truck, "minor").Id
		case "do_not_operate":
			g.apply(g.mechanic, defect, "severity", `,"severity":"safety"`)
		}
		if defect != uuid.Nil {
			pending = []uuid.UUID{defect}
		}
		g.wantStatus(p, "before", status, false, pending...)
		for range 5 {
			g.reported(g.cannotScan(g.front, "tag_missing", g.clock.Now()), g.cannotScan(g.rear, "tag_unreadable", g.clock.Now()))
		}
		g.wantStatus(p, "with tasks", status, false, pending...)
		if got := g.zonesOf(g.truck)[0].Tag.Status; got != "active" {
			t.Errorf("the reported tag is %s, want it still active", got)
		}
		g.setClock(g.clock.Now().Add(time.Hour))
		spare := g.create(1)[0]
		g.do(*g.zonesOf(g.truck)[0].Tag, "replace", replacement(spare, ""))
		for _, task := range g.repairTasks() {
			send(t, s, g.manager, http.MethodPost, closeTaskPath(task.Id), `{"reason":"Fixed"}`)
		}
		g.wantReports("closed", map[uuid.UUID]int{})
		g.wantStatus(p, "after closing them", status, false, pending...)
		g.setClock(g.clock.Now().Add(time.Hour))
	}
}

func TestTasksOfRetiredVehicles(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	l.reported(l.cannotScan(l.front, "tag_missing", l.clock.Now()))
	l.change(l.truck, `{"status":"retired"}`)
	l.wantReports("retired", map[uuid.UUID]int{})
	l.reported(l.cannotScan(l.front, "tag_missing", l.clock.Now())) // from a phone that was offline
	if got := decode[api.UnverifiedZonesList](t, send(t, s, l.admin, http.MethodGet, unverifiedZonesPath, ""), http.StatusOK); len(got.Items) != 0 {
		t.Errorf("unverified zones of a retired vehicle: %+v", got)
	}
	l.change(l.truck, `{"status":"active"}`)
	l.wantReports("reactivated", map[uuid.UUID]int{l.front: 2})
}

func TestUnverifiedZones(t *testing.T) {
	t.Parallel()
	l := newSecureLane(t)
	quiet := l.add("T-2", "")
	start := l.clock.Now()
	want := func(what string, zones, unverified int) {
		t.Helper()
		got := decode[api.UnverifiedZonesList](t, send(t, l.s, l.admin, http.MethodGet, unverifiedZonesPath, ""), http.StatusOK).Items
		expected := []api.UnverifiedZones{{VehicleId: l.truck.Id, ZoneCount: zones, UnverifiedCount: unverified}}
		if zones == 0 {
			expected = []api.UnverifiedZones{}
		}
		if !reflect.DeepEqual(got, expected) {
			t.Errorf("%s: %+v, want %+v and nothing for %s", what, got, expected, quiet.UnitNumber)
		}
	}
	want("no inspections", 0, 0)
	now := l.clock.Now()
	qr := func(zone uuid.UUID, raw *string) api.ZoneScan { s := l.scan(zone, raw); s.PhoneTime = now; return s }

	l.reported()
	want("no scans", 2, 2)
	l.reported(qr(l.front, l.address(l.tag)), l.cannotScan(l.rear, "phone_no_nfc", now))
	want("one basic, one with a reason", 4, 3)
	l.reported(qr(l.front, text("WIFI:")), qr(l.rear, text("WIFI:")))
	want("both rejected", 6, 3)
	l.reported(l.cannotScan(l.front, "other", now), qr(l.front, l.address(l.tag)), qr(l.rear, text("WIFI:")), l.cannotScan(l.rear, "other", now))
	want("the best scan of each counts", 8, 4)

	// The server has lost the key of the front tag, so nobody knows yet what its scan is worth.
	l.s.TagKeys = masterKeys(t, 2)
	l.submit(l.tapped(l.tap(l.tag, 1, 1), now))
	want("the front is pending", 9, 5)

	l.setClock(start.Add(30 * 24 * time.Hour))
	l.reported()
	want("30 days later", 2, 2) // the others were signed a minute before the start
}

func TestTagRepairPages(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	l.reported(l.cannotScan(l.front, "tag_missing", l.clock.Now()), l.cannotScan(l.rear, "tag_missing", l.clock.Now()))
	l.truck = l.add("T-2", "")
	l.reported()
	for _, path := range []string{repairTasksPath, unverifiedZonesPath} {
		type page struct {
			Items      []map[string]any `json:"items"`
			NextCursor *string          `json:"next_cursor"`
		}
		first := decode[page](t, send(t, s, l.admin, http.MethodGet, path+"?limit=1", ""), http.StatusOK)
		if len(first.Items) != 1 || first.NextCursor == nil {
			t.Fatalf("%s: first page %+v", path, first)
		}
		second := decode[page](t, send(t, s, l.admin, http.MethodGet, path+"?limit=1&cursor="+*first.NextCursor, ""), http.StatusOK)
		if len(second.Items) != 1 || second.NextCursor != nil || reflect.DeepEqual(first.Items, second.Items) {
			t.Errorf("%s: second page %+v", path, second)
		}
	}
}

func TestTagRepairAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	l.reported(l.cannotScan(l.front, "tag_missing", l.clock.Now()))
	id := l.repairTasks()[0].Id
	requests := []struct {
		method, path, body string
		status             int
	}{
		{http.MethodGet, repairTasksPath, "", http.StatusOK},
		{http.MethodGet, unverifiedZonesPath, "", http.StatusOK},
		{http.MethodPost, closeTaskPath(id), `{"reason":"Fixed"}`, http.StatusNoContent},
	}
	for _, role := range []api.Role{api.RoleMechanic, api.RoleDriver, api.RoleManager} {
		actor := l.admin
		actor.Roles = []api.Role{role}
		for _, r := range requests {
			rec := send(t, s, actor, r.method, r.path, r.body)
			if role != api.RoleManager {
				wantProblem(t, rec, http.StatusForbidden, "forbidden")
			} else if rec.Code != r.status {
				t.Errorf("%s: %s %s = %d, want %d", role, r.method, r.path, rec.Code, r.status)
			}
		}
	}
}

func TestTagRepairsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newLane(t, s, newFleet(t, s))
	olga := newLane(t, s, newOtherFleet(t, s))
	dana.reported(dana.cannotScan(dana.front, "tag_missing", dana.clock.Now()))
	id := dana.repairTasks()[0].Id
	wantProblem(t, send(t, s, olga.admin, http.MethodPost, closeTaskPath(id), `{"reason":"Fixed"}`), http.StatusNotFound, "not_found")
	wantProblem(t, send(t, s, olga.admin, http.MethodPost, closeTaskPath(newID()), `{"reason":"Fixed"}`), http.StatusNotFound, "not_found")
	for _, path := range []string{repairTasksPath, unverifiedZonesPath} {
		if got := decode[struct{ Items []any }](t, send(t, s, olga.admin, http.MethodGet, path, ""), http.StatusOK); len(got.Items) != 0 {
			t.Errorf("Olga sees %+v at %s, want nothing", got.Items, path)
		}
	}
	dana.wantReports("after Olga tried", map[uuid.UUID]int{dana.front: 1})
}
