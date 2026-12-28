// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"fmt"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/migrate"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

const (
	schedulesPath  = "/api/v1/schedules"
	holidaysPath   = "/api/v1/site-holidays"
	unusedDaysPath = "/api/v1/unused-days"

	everyDay = `["monday","tuesday","wednesday","thursday","friday","saturday","sunday"]`
	preTrip8 = `[{"inspection_type":"pre_trip","deadline":"08:00","grace_minutes":60}]`
)

func siteSchedulePath(id uuid.UUID) string    { return sitesPath + "/" + id.String() + "/schedule" }
func vehicleSchedulePath(id uuid.UUID) string { return vehiclePath(id) + "/schedule" }

func scheduleBody(weekdays, inspections string) string {
	return fmt.Sprintf(`{"weekdays":%s,"inspections":%s}`, weekdays, inspections)
}

func (y yard) setSchedule(path, weekdays, inspections string) api.Schedule {
	y.Helper()
	return decode[api.Schedule](y.T, send(y.T, y.s, y.admin, http.MethodPut, path, scheduleBody(weekdays, inspections)), http.StatusOK)
}

func (y yard) do(method, path, body string, status int) {
	y.Helper()
	if rec := send(y.T, y.s, y.admin, method, path, body); rec.Code != status {
		y.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, status, rec.Body)
	}
}

// clockAt gives the server a clock that is stopped at a time.
func (y yard) clockAt(at string) *clock.Fake {
	y.Helper()
	now, err := time.Parse(time.RFC3339, at)
	if err != nil {
		y.Fatal(err)
	}
	fake := clock.NewFake(now)
	y.s.Clock = fake
	return fake
}

func (y yard) runJob() {
	y.Helper()
	if err := y.s.schedules().RefreshAll(y.Context()); err != nil {
		y.Fatal(err)
	}
}

// expected lists the expected inspections of the yard's org in order, without their IDs.
func (y yard) expected() []string {
	y.Helper()
	return y.query("")
}

// withIDs is expected with the ID of each row, so that a replaced row shows.
func (y yard) withIDs(condition string) []string {
	y.Helper()
	return y.query("e.id || ' ' ||", condition)
}

func (y yard) query(prefix string, condition ...string) []string {
	y.Helper()
	where := strings.Join(append([]string{""}, condition...), " AND ")
	rows, _ := y.s.Pool.Query(y.Context(), `
		SELECT `+prefix+` v.unit_number || ' ' || e.day || ' ' || e.inspection_type || ' ' ||
			to_char(e.deadline_at AT TIME ZONE 'UTC', 'MM-DD HH24:MI') || ' +' ||
			extract(epoch FROM e.grace_ends_at - e.deadline_at)::int / 60 || ' ' || e.time_zone || ' ' || e.status
		FROM expected_inspections e JOIN vehicles v ON v.id = e.vehicle_id
		WHERE e.org_id = $1`+where+`
		ORDER BY v.unit_number, e.day, e.deadline_at`, y.admin.OrgID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		y.Fatal(err)
	}
	return got
}

// days lists the days on which a vehicle is expected to have an inspection, without the year.
func (y yard) days(unit string) string {
	y.Helper()
	var days []string
	for _, row := range y.expected() {
		if fields := strings.Fields(row); fields[0] == unit {
			days = append(days, strings.TrimPrefix(fields[1], "20")[3:])
		}
	}
	return strings.Join(slices.Compact(days), " ")
}

func wantRows(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n%s\nwant:\n%s", what, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func (y yard) wantDays(what, unit, want string) {
	y.Helper()
	if got := y.days(unit); got != want {
		y.Errorf("%s: %s is expected on %q, want %q", what, unit, got, want)
	}
}

func TestExpectedInspections(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	y.add("T-1", "")
	// It is Saturday, December 26. The type uses no pre-shift inspection.
	y.setSchedule(siteSchedulePath(y.site.Id), `["monday","friday"]`, `[
		{"inspection_type":"post_trip","deadline":"18:30","grace_minutes":0},
		{"inspection_type":"pre_shift","deadline":"06:00","grace_minutes":0},
		{"inspection_type":"pre_trip","deadline":"08:00","grace_minutes":60}]`)
	want := []string{
		"T-1 2026-12-28 pre_trip 12-28 14:00 +60 America/Chicago due",
		"T-1 2026-12-28 post_trip 12-29 00:30 +0 America/Chicago due",
		"T-1 2027-01-01 pre_trip 01-01 14:00 +60 America/Chicago due",
		"T-1 2027-01-01 post_trip 01-02 00:30 +0 America/Chicago due",
	}
	wantRows(t, "expected", y.expected(), want)

	y.setSchedule(siteSchedulePath(y.site.Id), `["monday"]`, `[{"inspection_type":"pre_trip","deadline":"09:00","grace_minutes":15}]`)
	wantRows(t, "after a change", y.expected(), []string{"T-1 2026-12-28 pre_trip 12-28 15:00 +15 America/Chicago due"})
	y.do(http.MethodDelete, siteSchedulePath(y.site.Id), "", http.StatusNoContent)
	wantRows(t, "without a schedule", y.expected(), nil)
}

func TestExpectedInspectionsJobCanRepeat(t *testing.T) {
	t.Parallel()
	var results [][]string
	for _, runs := range [][]int{
		{1, 1, 1, 1}, // each day
		{0, 0, 0, 3}, // after missed days
	} {
		s := newUserServer(t)
		y := newYard(t, s, newFleet(t, s))
		now := y.clockAt("2026-12-26T08:00:00Z")
		y.add("T-1", "")
		y.setSchedule(siteSchedulePath(y.site.Id), everyDay, preTrip8)
		for _, times := range runs {
			for range times {
				y.runJob()
			}
			now.Advance(24 * time.Hour)
		}
		once := y.withIDs("true")
		now.Advance(-24 * time.Hour)
		y.runJob()
		wantRows(t, "rows after one more run", y.withIDs("true"), once)
		y.wantDays("after three days", "T-1", "12-27 12-28 12-29 12-30 12-31 01-01 01-02 01-03 01-04 01-05")
		results = append(results, y.expected())
	}
	wantRows(t, "rows after missed days", results[1], results[0])
}

func TestExpectedInspectionsInTwoTimeZones(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, now string
		want      []string
	}{
		{"clocks go forward", "2027-03-13T02:00:00Z", []string{
			// Still Friday in Chicago, where the clocks change on Sunday.
			"T-1 2027-03-13 pre_trip 03-13 14:00 +60 America/Chicago due",
			"T-1 2027-03-14 pre_trip 03-14 13:00 +60 America/Chicago due",
			"T-1 2027-03-15 pre_trip 03-15 13:00 +60 America/Chicago due",
			// Already Saturday in Berlin, where they change two weeks later.
			"T-2 2027-03-14 pre_trip 03-14 07:00 +60 Europe/Berlin due",
			"T-2 2027-03-15 pre_trip 03-15 07:00 +60 Europe/Berlin due",
		}},
		{"clocks go back", "2027-10-30T02:00:00Z", []string{
			"T-1 2027-10-30 pre_trip 10-30 13:00 +60 America/Chicago due",
			"T-1 2027-10-31 pre_trip 10-31 13:00 +60 America/Chicago due",
			"T-1 2027-11-01 pre_trip 11-01 13:00 +60 America/Chicago due",
			"T-2 2027-10-31 pre_trip 10-31 07:00 +60 Europe/Berlin due",
			"T-2 2027-11-01 pre_trip 11-01 07:00 +60 Europe/Berlin due",
		}},
		{"clocks go back in Chicago", "2027-11-06T02:00:00Z", []string{
			"T-1 2027-11-06 pre_trip 11-06 13:00 +60 America/Chicago due",
			"T-1 2027-11-07 pre_trip 11-07 14:00 +60 America/Chicago due",
			"T-1 2027-11-08 pre_trip 11-08 14:00 +60 America/Chicago due",
			"T-2 2027-11-07 pre_trip 11-07 07:00 +60 Europe/Berlin due",
			"T-2 2027-11-08 pre_trip 11-08 07:00 +60 Europe/Berlin due",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := newUserServer(t)
			y := newYard(t, s, newFleet(t, s))
			y.clockAt(tt.now)
			berlin := decode[api.Site](t, send(t, s, y.admin, http.MethodPost, sitesPath, `{"name":"Berlin","time_zone":"Europe/Berlin"}`), http.StatusCreated)
			y.add("T-1", "")
			y.change(y.add("T-2", ""), fmt.Sprintf(`{"site_id":%q}`, berlin.Id))
			for _, site := range []uuid.UUID{y.site.Id, berlin.Id} {
				y.setSchedule(siteSchedulePath(site), `["saturday","sunday","monday"]`, preTrip8)
			}
			// The 7 days also reach the next weekend, which shows nothing new.
			var got []string
			for _, row := range y.expected() {
				if day, _ := time.Parse(time.DateOnly, strings.Fields(row)[1]); day.Sub(s.Clock.Now()) < 4*24*time.Hour {
					got = append(got, row)
				}
			}
			wantRows(t, "expected", got, tt.want)
		})
	}
}

func TestStartedDaysStayAsTheyWere(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	now := y.clockAt("2026-12-26T18:00:00Z")
	v := y.add("T-1", "")
	path := siteSchedulePath(y.site.Id)
	y.setSchedule(path, everyDay, preTrip8)
	now.Advance(48 * time.Hour) // to noon on December 28
	y.runJob()
	const started = "e.day <= '2026-12-28'"
	kept := y.withIDs(started)
	if len(kept) != 2 {
		t.Fatalf("started rows = %v, want 2", kept)
	}
	for _, change := range []struct {
		what   string
		do     func()
		future string
	}{
		{"other deadline", func() {
			y.setSchedule(path, everyDay, `[{"inspection_type":"pre_trip","deadline":"10:00","grace_minutes":0}]`)
		}, "12-29 12-30 12-31 01-01 01-02 01-03 01-04"},
		{"other type of inspection", func() {
			y.setSchedule(path, everyDay, `[{"inspection_type":"post_trip","deadline":"10:00","grace_minutes":0}]`)
		}, "12-29 12-30 12-31 01-01 01-02 01-03 01-04"},
		{"other weekdays", func() { y.setSchedule(path, `["friday"]`, preTrip8) }, "01-01"},
		{"vehicle schedule", func() { y.setSchedule(vehicleSchedulePath(v.Id), `["sunday"]`, preTrip8) }, "01-03"},
		{"no vehicle schedule", func() { y.do(http.MethodDelete, vehicleSchedulePath(v.Id), "", http.StatusNoContent) }, "01-01"},
		{"no site schedule", func() { y.do(http.MethodDelete, path, "", http.StatusNoContent) }, ""},
		{"new site schedule", func() { y.setSchedule(path, everyDay, preTrip8) }, "12-29 12-30 12-31 01-01 01-02 01-03 01-04"},
		{"retired vehicle", func() { y.change(v, `{"status":"retired"}`) }, ""},
		{"active again", func() { y.change(v, `{"status":"active"}`) }, "12-29 12-30 12-31 01-01 01-02 01-03 01-04"},
		{"vehicle type without pre-trip", func() {
			y.do(http.MethodPatch, typesPath+"/"+y.kind.Id.String(), `{"inspection_types":["post_trip"]}`, http.StatusOK)
		}, ""},
		{"vehicle type with pre-trip", func() {
			y.do(http.MethodPatch, typesPath+"/"+y.kind.Id.String(), `{"inspection_types":["pre_trip"]}`, http.StatusOK)
		}, "12-29 12-30 12-31 01-01 01-02 01-03 01-04"},
		{"import", func() { y.importCSV("", csvHeaders+"T-1,Tractor,North,,SN-1,NEW,mi\n") }, "12-29 12-30 12-31 01-01 01-02 01-03 01-04"},
	} {
		change.do()
		wantRows(t, change.what+": started rows", y.withIDs(started), kept)
		y.wantDays(change.what, "T-1", strings.TrimSpace("12-27 12-28 "+change.future))
		all := y.withIDs("true")
		y.runJob()
		wantRows(t, change.what+": rows after the job", y.withIDs("true"), all)
	}
}

func TestTimeZoneChangeKeepsStartedDays(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	// Noon on Saturday in Chicago, and already Sunday in Auckland.
	y.clockAt("2026-12-26T18:00:00Z")
	v := y.add("T-1", "")
	y.setSchedule(siteSchedulePath(y.site.Id), everyDay, preTrip8)
	zone := func(name string) {
		y.do(http.MethodPatch, sitesPath+"/"+y.site.Id.String(), fmt.Sprintf(`{"time_zone":%q}`, name), http.StatusOK)
	}
	zone("Pacific/Auckland")
	got := y.expected()
	// The row for Sunday was there first, and Sunday has started.
	if len(got) != 8 || got[0] != "T-1 2026-12-27 pre_trip 12-27 14:00 +60 America/Chicago due" ||
		got[1] != "T-1 2026-12-28 pre_trip 12-27 19:00 +60 Pacific/Auckland due" {
		t.Errorf("after moving ahead:\n%s", strings.Join(got, "\n"))
	}

	y.clockAt("2026-12-27T18:00:00Z") // Monday in Auckland, Sunday in Chicago
	y.runJob()
	zone("America/Chicago")
	got = y.expected()
	if len(got) != 8 || got[1] != "T-1 2026-12-28 pre_trip 12-27 19:00 +60 Pacific/Auckland due" ||
		got[2] != "T-1 2026-12-29 pre_trip 12-29 14:00 +60 America/Chicago due" {
		t.Errorf("after moving back:\n%s", strings.Join(got, "\n"))
	}
	// Monday is ahead in Chicago, but its row has started and stays, so no entry may deny it.
	holiday := fmt.Sprintf(`{"site_id":%q,"day":"2026-12-28","name":"Closed"}`, y.site.Id)
	unused := fmt.Sprintf(`{"vehicle_id":%q,"day":"2026-12-28","reason":"Shop"}`, v.Id)
	wantProblem(t, send(t, s, y.admin, http.MethodPost, holidaysPath, holiday), http.StatusConflict, "day_started")
	wantProblem(t, send(t, s, y.admin, http.MethodPost, unusedDaysPath, unused), http.StatusConflict, "day_started")
}

func TestRetiredVehiclesGetNoRows(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	now := y.clockAt("2026-12-26T18:00:00Z")
	v := y.add("T-1", "")
	y.setSchedule(siteSchedulePath(y.site.Id), everyDay, preTrip8)
	y.setSchedule(vehicleSchedulePath(v.Id), everyDay, preTrip8)
	y.change(v, `{"status":"retired"}`)
	for range 3 {
		now.Advance(24 * time.Hour)
		y.runJob()
	}
	y.add("T-2", "") // expected from the day after it was added
	wantRows(t, "rows of the retired vehicle", y.withIDs("v.unit_number = 'T-1'"), nil)
	y.wantDays("new vehicle", "T-2", "12-30 12-31 01-01 01-02 01-03 01-04 01-05")
}

func TestVehicleScheduleOverridesSite(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	y.add("T-1", "")
	own, idle := y.add("T-2", ""), y.add("T-3", "")
	y.setSchedule(siteSchedulePath(y.site.Id), `["monday","tuesday"]`, preTrip8)
	y.setSchedule(vehicleSchedulePath(own.Id), `["tuesday","wednesday"]`, `[{"inspection_type":"post_trip","deadline":"20:00","grace_minutes":0}]`)
	y.setSchedule(vehicleSchedulePath(idle.Id), `[]`, `[]`)
	want := []string{
		"T-1 2026-12-28 pre_trip 12-28 14:00 +60 America/Chicago due",
		"T-1 2026-12-29 pre_trip 12-29 14:00 +60 America/Chicago due",
		"T-2 2026-12-29 post_trip 12-30 02:00 +0 America/Chicago due",
		"T-2 2026-12-30 post_trip 12-31 02:00 +0 America/Chicago due",
	}
	wantRows(t, "expected", y.expected(), want)
	// A change of the site's schedule does not touch them.
	y.setSchedule(siteSchedulePath(y.site.Id), `["monday"]`, preTrip8)
	wantRows(t, "after a change at the site", y.expected(), slices.Delete(want, 1, 2))
}

func TestHolidaysAndUnusedDays(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	now := y.clockAt("2026-12-26T18:00:00Z")
	first, own := y.add("T-1", ""), y.add("T-2", "")
	y.setSchedule(siteSchedulePath(y.site.Id), everyDay, preTrip8)
	y.setSchedule(vehicleSchedulePath(own.Id), everyDay, preTrip8)

	holiday := func(day string) string {
		return fmt.Sprintf(`{"site_id":%q,"day":%q,"name":" New Year "}`, y.site.Id, day)
	}
	unused := func(day string) string {
		return fmt.Sprintf(`{"vehicle_id":%q,"day":%q,"reason":"Body shop"}`, first.Id, day)
	}
	h := decode[api.SiteHoliday](t, send(t, s, y.admin, http.MethodPost, holidaysPath, holiday("2027-01-01")), http.StatusCreated)
	if h.SiteId != y.site.Id || h.Name != "New Year" || h.Day.String() != "2027-01-01" {
		t.Errorf("created %+v", h)
	}
	u := decode[api.UnusedDay](t, send(t, s, y.admin, http.MethodPost, unusedDaysPath, unused("2026-12-28")), http.StatusCreated)
	if u.VehicleId != first.Id || u.Reason != "Body shop" || u.Day.String() != "2026-12-28" {
		t.Errorf("created %+v", u)
	}
	y.wantDays("with both", "T-1", "12-27 12-29 12-30 12-31 01-02")
	y.wantDays("holiday despite its own schedule", "T-2", "12-27 12-28 12-29 12-30 12-31 01-02")

	if got := decode[api.SiteHolidayList](t, send(t, s, y.admin, http.MethodGet, holidaysPath+"?site_id="+y.site.Id.String(), ""), http.StatusOK); !reflect.DeepEqual(got.Items, []api.SiteHoliday{h}) {
		t.Errorf("holidays = %+v", got)
	}
	if got := decode[api.UnusedDayList](t, send(t, s, y.admin, http.MethodGet, unusedDaysPath+"?vehicle_id="+first.Id.String(), ""), http.StatusOK); !reflect.DeepEqual(got.Items, []api.UnusedDay{u}) {
		t.Errorf("unused days = %+v", got)
	}
	if got := decode[api.UnusedDayList](t, send(t, s, y.admin, http.MethodGet, unusedDaysPath+"?vehicle_id="+own.Id.String(), ""), http.StatusOK); len(got.Items) != 0 {
		t.Errorf("unused days of the other vehicle = %+v", got)
	}

	wantProblem(t, send(t, s, y.admin, http.MethodPost, holidaysPath, holiday("2027-01-01")), http.StatusConflict, "day_taken")
	wantProblem(t, send(t, s, y.admin, http.MethodPost, unusedDaysPath, unused("2026-12-28")), http.StatusConflict, "day_taken")
	for _, day := range []string{"2026-12-26", "2026-12-25"} {
		wantProblem(t, send(t, s, y.admin, http.MethodPost, holidaysPath, holiday(day)), http.StatusConflict, "day_started")
		wantProblem(t, send(t, s, y.admin, http.MethodPost, unusedDaysPath, unused(day)), http.StatusConflict, "day_started")
	}
	for _, body := range []string{`{}`, fmt.Sprintf(`{"site_id":%q,"name":"New Year"}`, y.site.Id), strings.Replace(holiday("2027-02-01"), " New Year ", " ", 1), holiday("2027-02-30"), holiday("soon")} {
		if rec := send(t, s, y.admin, http.MethodPost, holidaysPath, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", body, rec.Code)
		}
	}
	wantProblem(t, send(t, s, y.admin, http.MethodPost, unusedDaysPath, strings.Replace(unused("2027-02-01"), "Body shop", "", 1)), http.StatusBadRequest, "bad_request")

	// Once the day has started, the entry stays as a record.
	now.Advance(48 * time.Hour)
	wantProblem(t, send(t, s, y.admin, http.MethodDelete, unusedDaysPath+"/"+u.Id.String(), ""), http.StatusConflict, "day_started")
	y.do(http.MethodDelete, holidaysPath+"/"+h.Id.String(), "", http.StatusNoContent)
	y.wantDays("without the holiday", "T-1", "12-27 12-29 12-30 12-31 01-01 01-02 01-03 01-04")
	later := decode[api.UnusedDay](t, send(t, s, y.admin, http.MethodPost, unusedDaysPath, unused("2027-01-03")), http.StatusCreated)
	y.wantDays("with another unused day", "T-1", "12-27 12-29 12-30 12-31 01-01 01-02 01-04")
	y.do(http.MethodDelete, unusedDaysPath+"/"+later.Id.String(), "", http.StatusNoContent)
	y.wantDays("used after all", "T-1", "12-27 12-29 12-30 12-31 01-01 01-02 01-03 01-04")
}

func TestSchedules(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	v := y.add("T-1", "")
	site := y.setSchedule(siteSchedulePath(y.site.Id), `["friday","monday","friday"]`, `[
		{"inspection_type":"post_trip","deadline":"18:00","grace_minutes":1440},
		{"inspection_type":"pre_trip","deadline":"08:00","grace_minutes":0}]`)
	want := api.Schedule{
		Id: site.Id, SiteId: &y.site.Id, Weekdays: []api.Weekday{api.WeekdayMonday, api.WeekdayFriday},
		Inspections: []api.ScheduledInspection{
			{InspectionType: api.InspectionTypePreTrip, Deadline: "08:00", GraceMinutes: new(0)},
			{InspectionType: api.InspectionTypePostTrip, Deadline: "18:00", GraceMinutes: new(1440)},
		},
	}
	if !reflect.DeepEqual(site, want) {
		t.Errorf("set %+v, want %+v", site, want)
	}
	own := y.setSchedule(vehicleSchedulePath(v.Id), `[]`, `[]`)
	if own.VehicleId == nil || *own.VehicleId != v.Id || own.SiteId != nil {
		t.Errorf("set %+v, want the vehicle's", own)
	}
	if again := y.setSchedule(vehicleSchedulePath(v.Id), `[]`, `[]`); !reflect.DeepEqual(again, own) {
		t.Errorf("set again %+v, want %+v", again, own)
	}
	for query, want := range map[string][]api.Schedule{
		"": {site, own}, "?limit=1": {site}, "?limit=1&cursor=" + site.Id.String(): {own},
		"?site_id=" + y.site.Id.String(): {site}, "?vehicle_id=" + v.Id.String(): {own},
	} {
		got := decode[api.ScheduleList](t, send(t, s, y.admin, http.MethodGet, schedulesPath+query, ""), http.StatusOK)
		if !reflect.DeepEqual(got.Items, want) || (got.NextCursor != nil) != (query == "?limit=1") {
			t.Errorf("list%s = %+v, want %+v", query, got, want)
		}
	}

	inspection := func(kind, deadline string, grace int) string {
		return fmt.Sprintf(`{"inspection_type":%q,"deadline":%q,"grace_minutes":%d}`, kind, deadline, grace)
	}
	good := inspection("pre_trip", "08:00", 0)
	for _, body := range []string{
		`{}`,
		`{"weekdays":["monday"]}`,
		scheduleBody(`["monday"]`, `[]`),
		scheduleBody(`[]`, `[`+good+`]`),
		scheduleBody(`["Mon"]`, `[`+good+`]`),
		scheduleBody(`["monday"]`, `[`+good+`,`+good+`]`),
		scheduleBody(`["monday"]`, `[`+inspection("weekly", "08:00", 0)+`]`),
		scheduleBody(`["monday"]`, `[`+inspection("pre_trip", "8:00", 0)+`]`),
		scheduleBody(`["monday"]`, `[`+inspection("pre_trip", "24:00", 0)+`]`),
		scheduleBody(`["monday"]`, `[`+inspection("pre_trip", "08:00", -1)+`]`),
		scheduleBody(`["monday"]`, `[`+inspection("pre_trip", "08:00", 1441)+`]`),
		scheduleBody(`["monday"]`, `[{"inspection_type":"pre_trip","deadline":"08:00"}]`),
	} {
		wantProblem(t, send(t, s, y.admin, http.MethodPut, siteSchedulePath(y.site.Id), body), http.StatusBadRequest, "bad_request")
	}
	y.do(http.MethodDelete, vehicleSchedulePath(v.Id), "", http.StatusNoContent)
	wantProblem(t, send(t, s, y.admin, http.MethodDelete, vehicleSchedulePath(v.Id), ""), http.StatusNotFound, "not_found")
}

func TestScheduleAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	v := y.add("T-1", "")
	missing := "/" + uuid.Must(uuid.NewV7()).String()
	holiday := fmt.Sprintf(`{"site_id":%q,"day":"2027-01-01","name":"New Year"}`, y.site.Id)
	unused := fmt.Sprintf(`{"vehicle_id":%q,"day":"2027-01-01","reason":"Shop"}`, v.Id)
	for _, role := range []api.Role{api.RoleManager, api.RoleMechanic, api.RoleDriver} {
		actor := y.admin
		actor.Roles = []api.Role{role}
		for _, op := range [][3]string{
			{http.MethodPut, siteSchedulePath(y.site.Id), scheduleBody(`[]`, `[]`)},
			{http.MethodDelete, siteSchedulePath(y.site.Id), ""},
			{http.MethodPut, vehicleSchedulePath(v.Id), scheduleBody(`[]`, `[]`)},
			{http.MethodDelete, vehicleSchedulePath(v.Id), ""},
			{http.MethodPost, holidaysPath, holiday},
			{http.MethodDelete, holidaysPath + missing, ""},
		} {
			wantProblem(t, send(t, s, actor, op[0], op[1], op[2]), http.StatusForbidden, "forbidden")
		}
		for _, op := range [][3]string{
			{http.MethodGet, schedulesPath, ""},
			{http.MethodGet, holidaysPath, ""},
			{http.MethodGet, unusedDaysPath, ""},
			{http.MethodPost, unusedDaysPath, unused},
			{http.MethodDelete, unusedDaysPath + missing, ""},
		} {
			if rec := send(t, s, actor, op[0], op[1], op[2]); (rec.Code == http.StatusForbidden) != (role != api.RoleManager) {
				t.Errorf("%s: %s %s = %d", role, op[0], op[1], rec.Code)
			}
		}
	}
}

func TestSchedulesOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newYard(t, s, newFleet(t, s)), newYard(t, s, newOtherFleet(t, s))
	v := dana.add("T-1", "")
	olga.add("T-9", "")
	holiday := fmt.Sprintf(`{"site_id":%q,"day":"2027-01-01","name":"New Year"}`, dana.site.Id)
	unused := fmt.Sprintf(`{"vehicle_id":%q,"day":"2027-01-01","reason":"Shop"}`, v.Id)
	dana.setSchedule(siteSchedulePath(dana.site.Id), everyDay, preTrip8)
	dana.setSchedule(vehicleSchedulePath(v.Id), everyDay, preTrip8)
	h := decode[api.SiteHoliday](t, send(t, s, dana.admin, http.MethodPost, holidaysPath, holiday), http.StatusCreated)
	u := decode[api.UnusedDay](t, send(t, s, dana.admin, http.MethodPost, unusedDaysPath, unused), http.StatusCreated)
	before := dana.withIDs("true")

	for _, op := range [][3]string{
		{http.MethodPut, siteSchedulePath(dana.site.Id), scheduleBody(`[]`, `[]`)},
		{http.MethodDelete, siteSchedulePath(dana.site.Id), ""},
		{http.MethodPut, vehicleSchedulePath(v.Id), scheduleBody(`[]`, `[]`)},
		{http.MethodDelete, vehicleSchedulePath(v.Id), ""},
		{http.MethodPost, holidaysPath, holiday},
		{http.MethodDelete, holidaysPath + "/" + h.Id.String(), ""},
		{http.MethodPost, unusedDaysPath, unused},
		{http.MethodDelete, unusedDaysPath + "/" + u.Id.String(), ""},
	} {
		wantProblem(t, send(t, s, olga.admin, op[0], op[1], op[2]), http.StatusNotFound, "not_found")
	}
	for _, path := range []string{
		schedulesPath, holidaysPath, unusedDaysPath,
		schedulesPath + "?site_id=" + dana.site.Id.String(), holidaysPath + "?site_id=" + dana.site.Id.String(),
	} {
		if got := decode[struct{ Items []any }](t, send(t, s, olga.admin, http.MethodGet, path, ""), http.StatusOK); len(got.Items) != 0 {
			t.Errorf("Olga sees %v at %s", got.Items, path)
		}
	}
	olga.setSchedule(siteSchedulePath(olga.site.Id), `["monday"]`, preTrip8)
	olga.wantDays("her own", "T-9", "12-28")
	olga.runJob()
	wantRows(t, "Dana's rows", dana.withIDs("true"), before)
}

func TestScheduleChangesAreAudited(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	v := y.add("T-1", "")
	path := siteSchedulePath(y.site.Id)
	y.setSchedule(path, `["monday"]`, preTrip8)
	y.setSchedule(path, `["monday"]`, preTrip8) // no change
	y.setSchedule(path, `[]`, `[]`)
	y.do(http.MethodDelete, path, "", http.StatusNoContent)
	h := decode[api.SiteHoliday](t, send(t, s, y.admin, http.MethodPost, holidaysPath, fmt.Sprintf(`{"site_id":%q,"day":"2027-01-01","name":"New Year"}`, y.site.Id)), http.StatusCreated)
	y.do(http.MethodDelete, holidaysPath+"/"+h.Id.String(), "", http.StatusNoContent)
	u := decode[api.UnusedDay](t, send(t, s, y.admin, http.MethodPost, unusedDaysPath, fmt.Sprintf(`{"vehicle_id":%q,"day":"2027-01-01","reason":"Shop"}`, v.Id)), http.StatusCreated)
	y.do(http.MethodDelete, unusedDaysPath+"/"+u.Id.String(), "", http.StatusNoContent)

	rows, _ := s.Pool.Query(t.Context(), `
		SELECT action || ' ' || coalesce(before::text, '-') || ' ' || coalesce(after::text, '-')
		FROM audit_entries WHERE target_kind IN ('schedule', 'site_holiday', 'unused_day') AND actor_id = $1 ORDER BY id`, y.admin.UserID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	full := fmt.Sprintf(`{"site_id": %q, "weekdays": ["monday"], "inspections": [{"deadline": "08:00", "grace_minutes": 60, "inspection_type": "pre_trip"}]}`, y.site.Id)
	empty := fmt.Sprintf(`{"site_id": %q, "weekdays": [], "inspections": []}`, y.site.Id)
	holiday := fmt.Sprintf(`{"day": "2027-01-01", "name": "New Year", "site_id": %q}`, y.site.Id)
	unused := fmt.Sprintf(`{"day": "2027-01-01", "reason": "Shop", "vehicle_id": %q}`, v.Id)
	wantRows(t, "audit entries", got, []string{
		"schedule.created - " + full, "schedule.updated " + full + " " + empty, "schedule.deleted " + empty + " -",
		"site_holiday.created - " + holiday, "site_holiday.deleted " + holiday + " -",
		"unused_day.created - " + unused, "unused_day.deleted " + unused + " -",
	})
}

// Only rows that are still due follow the schedule, so an excuse for a day ahead stays.
func TestRowsWithAnotherStatusAreKept(t *testing.T) {
	t.Parallel()
	owner := testdb.NewEmpty(t)
	if err := migrate.Up(t.Context(), owner, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t.Output())
	s.Pool = testdb.AsApp(t, owner)
	y := newYard(t, s, newFleet(t, s))
	y.add("T-1", "")
	path := siteSchedulePath(y.site.Id)
	y.setSchedule(path, `["monday","tuesday"]`, preTrip8)
	if _, err := owner.Exec(t.Context(), "UPDATE expected_inspections SET status = 'excused' WHERE day = '2026-12-28'"); err != nil {
		t.Fatal(err)
	}
	kept := y.withIDs("e.status = 'excused'")
	for _, weekdays := range []string{`["wednesday"]`, everyDay} {
		y.setSchedule(path, weekdays, preTrip8)
		wantRows(t, "excused rows", y.withIDs("e.day = '2026-12-28'"), kept)
	}
}

// Runs the real queue. The job starts with the server, without anyone adding it.
func TestDailyJobRunsAtStart(t *testing.T) {
	t.Parallel()
	setup := newUserServer(t)
	y := newYard(t, setup, newFleet(t, setup))
	now := y.clockAt("2026-12-26T18:00:00Z")
	y.add("T-1", "")
	y.setSchedule(siteSchedulePath(y.site.Id), everyDay, preTrip8)
	now.Advance(24 * time.Hour)
	startServer(t, setup.Pool, jobs.Daily(schedules.Worker{Store: setup.schedules(), Logger: setup.Logger}, schedules.Args{}))
	const want = "12-27 12-28 12-29 12-30 12-31 01-01 01-02 01-03"
	deadline := time.After(30 * time.Second)
	for y.days("T-1") != want {
		select {
		case <-deadline:
			t.Fatalf("expected on %s, want %s", y.days("T-1"), want)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
