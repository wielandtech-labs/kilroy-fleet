// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/jobs"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/schedules"
)

const expectedPath = "/api/v1/expected-inspections"

func expectedItem(id uuid.UUID) string { return expectedPath + "/" + id.String() }
func excusePath(id uuid.UUID) string   { return expectedItem(id) + "/excuse" }

// watch is a lane whose truck needs a pre-trip every day by 08:00 in Chicago, which is 14:00
// UTC, with an hour of grace. The first one is on Monday, December 28.
type watch struct{ lane }

func newWatch(t *testing.T, s *Server, admin access.Actor) watch {
	t.Helper()
	l := newLane(t, s, admin)
	l.setSchedule(siteSchedulePath(l.site.Id), everyDay, preTrip8)
	return watch{l}
}

// at moves the clock, as in "28 14:30" for a UTC time in December.
func (w watch) at(when string) time.Time {
	w.Helper()
	to, err := time.Parse("2006-01-02 15:04", "2026-12-"+when)
	if err != nil {
		w.Fatal(err)
	}
	w.setClock(to)
	return to
}

// send submits an inspection now that was signed at another time.
func (w watch) send(signed time.Time) uuid.UUID {
	w.Helper()
	sub := w.finished()
	sub.Record.Signature.SignedAt = signed
	w.submit(sub)
	return sub.Record.Id
}

func (w watch) markMissed(want int64) {
	w.Helper()
	if got, err := w.s.schedules().MarkMissed(w.Context()); err != nil || got != want {
		w.Fatalf("the job found %d missed inspections, %v, want %d", got, err, want)
	}
}

func (w watch) find(query string) []api.ExpectedInspection {
	w.Helper()
	return decode[api.ExpectedInspectionList](w.T, send(w.T, w.s, w.admin, http.MethodGet, expectedPath+query, ""), http.StatusOK).Items
}

// row returns the truck's row on a day in December.
func (w watch) row(day string) api.ExpectedInspectionDetail {
	w.Helper()
	found := w.find("?day=2026-12-" + day + "&vehicle_id=" + w.truck.Id.String())
	if len(found) != 1 {
		w.Fatalf("rows on December %s = %+v, want 1", day, found)
	}
	return decode[api.ExpectedInspectionDetail](w.T, send(w.T, w.s, w.admin, http.MethodGet, expectedItem(found[0].Id), ""), http.StatusOK)
}

// want compares the status of the row on a day, the inspection it has, and its history, as in
// "due>missed grace_ended".
func (w watch) want(what, day string, status api.ExpectedStatus, inspection *uuid.UUID, history ...string) {
	w.Helper()
	got := w.row(day)
	var changes []string
	for i, c := range got.Changes {
		changes = append(changes, fmt.Sprintf("%s>%s %s", c.From, c.To, c.Cause))
		if c.Number != i+1 {
			w.Errorf("%s: change %d has the number %d", what, i+1, c.Number)
		}
	}
	var id *uuid.UUID
	if i := got.ExpectedInspection.Inspection; i != nil {
		id = &i.Id
	}
	if got.ExpectedInspection.Status != status || !reflect.DeepEqual(id, inspection) || !slices.Equal(changes, history) {
		w.Errorf("%s: %s with inspection %v after %q, want %s with %v after %q", what, got.ExpectedInspection.Status, id, changes, status, inspection, history)
	}
}

func (w watch) excuse(id uuid.UUID, reason string) *httptest.ResponseRecorder {
	w.Helper()
	return send(w.T, w.s, w.admin, http.MethodPost, excusePath(id), fmt.Sprintf(`{"reason":%q}`, reason))
}

func TestStatusFollowsTheClock(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	w.at("28 14:59")
	w.markMissed(0)
	w.want("in the grace period", "28", "due", nil)
	now := w.at("28 15:00")
	w.markMissed(1)
	w.want("after it", "28", "missed", nil, "due>missed grace_ended")
	if c := w.row("28").Changes[0]; !c.At.Equal(now) || c.ActorId != nil || c.InspectionId != nil || c.Reason != nil {
		t.Errorf("change = %+v", c)
	}
	w.markMissed(0)
	w.want("after another run", "28", "missed", nil, "due>missed grace_ended")
	w.want("the next day", "29", "due", nil)

	id := w.send(w.at("29 14:00"))
	w.want("completed at the deadline", "29", "done", &id, "due>done inspection")
	id = w.send(w.at("30 14:30"))
	w.want("completed in the grace period", "30", "late", &id, "due>late inspection")
	w.at("31 16:00")
	w.markMissed(1)
	id = w.send(w.clock.Now())
	w.want("completed after the grace period", "31", "late", &id, "due>missed grace_ended", "missed>late inspection")
	w.markMissed(0)
}

func TestInspectionThatSyncsTheNextDay(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	signed := w.at("28 13:30")
	w.at("28 15:00")
	w.markMissed(1)
	received := w.at("29 13:31")
	id := w.send(signed)
	w.want("after the sync", "28", "done", &id, "due>missed grace_ended", "missed>done inspection")
	w.want("the day of the sync", "29", "due", nil)
	got := w.row("28")
	want := &api.MatchedInspection{Id: id, CompletedAt: signed, ReceivedAt: received, SyncDelaySeconds: 24*3600 + 60}
	if !reflect.DeepEqual(got.ExpectedInspection.Inspection, want) {
		t.Errorf("inspection = %+v, want %+v", got.ExpectedInspection.Inspection, want)
	}
	if c := got.Changes[1]; !c.At.Equal(received) || c.InspectionId == nil || *c.InspectionId != id {
		t.Errorf("change = %+v, want the inspection as the cause", c)
	}
	// The list shows the delay too.
	if found := w.find("?status=done"); len(found) != 1 || !reflect.DeepEqual(found[0], got.ExpectedInspection) {
		t.Errorf("list = %+v", found)
	}

	// Completed after the deadline, and synced a day later.
	signed = w.at("29 14:10")
	w.at("30 16:00")
	w.markMissed(2)
	id = w.send(signed)
	w.want("late and synced later", "29", "late", &id, "due>missed grace_ended", "missed>late inspection")
}

func TestExtraInspections(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	early := w.at("28 13:00")
	first := w.send(early.Add(-30 * time.Minute))
	w.at("28 20:00")
	w.send(w.clock.Now())
	w.send(early)
	w.want("later ones", "28", "done", &first, "due>done inspection")

	// They arrive in another order than they were completed in.
	at := func(clock string) time.Time { return w.at("29 " + clock) }
	onTime, late, later := at("13:00"), at("14:20"), at("18:00")
	id := w.send(later)
	w.want("the last one", "29", "late", &id, "due>late inspection")
	id = w.send(late)
	w.want("an earlier one that is late too", "29", "late", &id, "due>late inspection")
	id = w.send(onTime)
	w.want("one that was on time", "29", "done", &id, "due>late inspection", "late>done inspection")

	// No row expects one of a day before the schedule began.
	w.send(w.clock.Now().Add(-72 * time.Hour))
	if got := w.list(w.admin, nil); len(got.Items) != 7 {
		t.Errorf("%d inspections are kept, want all 7", len(got.Items))
	}
	w.wantDays("rows", "T-1", "12-28 12-29 12-30 12-31 01-01 01-02 01-03")
}

func TestLocalDayDecides(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	// Midnight in Chicago is 06:00 UTC.
	before, after := w.at("29 05:59"), w.at("29 06:00")
	first, second := w.send(before), w.send(after)
	w.want("just before midnight", "28", "late", &first, "due>late inspection")
	w.want("at midnight", "29", "done", &second, "due>done inspection")

	// A row keeps the time zone that its day began with, wherever the site's clocks are now.
	w.at("30 03:00") // still the 29th in Chicago
	w.yard.do(http.MethodPatch, sitesPath+"/"+w.site.Id.String(), `{"time_zone":"Asia/Tokyo"}`, http.StatusOK)
	id := w.send(w.at("30 14:00")) // 23:00 in Tokyo and 08:00 in Chicago
	if zone := w.row("30").ExpectedInspection.TimeZone; zone != "America/Chicago" {
		t.Fatalf("time zone = %s", zone)
	}
	w.want("after a change of the time zone", "30", "done", &id, "due>done inspection")
	w.want("the next day in Tokyo", "31", "due", nil)
	w.send(w.at("30 16:00")) // the 30th in Chicago, and already the 31st in Tokyo
	w.want("an inspection that is on both days", "31", "due", nil)
}

func TestOnlyTheSameTypeAndVehicleCount(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	other := w.add("T-2", "")
	w.setSchedule(vehicleSchedulePath(w.truck.Id), everyDay, `[{"inspection_type":"post_trip","deadline":"08:00","grace_minutes":60}]`)
	w.at("28 13:30")
	w.send(w.clock.Now())
	w.want("a pre-trip for a post-trip", "28", "due", nil)
	w.at("28 15:00")
	w.markMissed(2)
	w.want("the post-trip", "28", "missed", nil, "due>missed grace_ended")
	if got := w.find("?day=2026-12-28&vehicle_id=" + other.Id.String()); len(got) != 1 || got[0].Status != "missed" || got[0].Inspection != nil {
		t.Errorf("the other vehicle has %+v", got)
	}
}

func TestSendingAgainChangesNothing(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	w.at("28 13:30")
	sub := w.finished()
	w.submit(sub)
	w.at("29 13:30")
	w.submit(sub)
	w.want("after a retry", "28", "done", &sub.Record.Id, "due>done inspection")
}

func TestExcuse(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	signed := w.at("28 13:30")
	now := w.at("28 16:00")
	w.markMissed(1)
	row := w.row("28").ExpectedInspection

	for _, reason := range []string{"", " ", strings.Repeat("a", 201)} {
		wantProblem(t, w.excuse(row.Id, reason), http.StatusBadRequest, "bad_request")
	}
	wantProblem(t, send(t, s, w.admin, http.MethodDelete, excusePath(row.Id), ""), http.StatusConflict, "not_excused")
	got := decode[api.ExpectedInspectionDetail](t, w.excuse(row.Id, " In the shop "), http.StatusOK)
	want := api.ExpectedInspectionChange{
		Number: 2, From: "missed", To: "excused", Cause: "excused", ActorId: &w.admin.UserID, Reason: text("In the shop"), At: now,
	}
	if got.ExpectedInspection.Status != "excused" || len(got.Changes) != 2 || !reflect.DeepEqual(got.Changes[1], want) {
		t.Errorf("excused %+v, want the change %+v", got, want)
	}
	wantProblem(t, w.excuse(row.Id, "Again"), http.StatusConflict, "already_excused")

	w.yard.do(http.MethodDelete, excusePath(row.Id), "", http.StatusNoContent)
	history := []string{"due>missed grace_ended", "missed>excused excused", "excused>missed excuse_undone"}
	w.want("undone", "28", "missed", nil, history...)
	if c := w.row("28").Changes[2]; c.ActorId == nil || *c.ActorId != w.admin.UserID || c.Reason != nil {
		t.Errorf("undone by %+v", c)
	}

	// An inspection that arrives later does not end the excuse, but shows, and counts once the
	// excuse is undone.
	decode[api.ExpectedInspectionDetail](t, w.excuse(row.Id, "Phone was broken"), http.StatusOK)
	id := w.send(signed)
	history = append(history, "missed>excused excused")
	w.want("excused with an inspection", "28", "excused", &id, history...)
	w.yard.do(http.MethodDelete, excusePath(row.Id), "", http.StatusNoContent)
	history = append(history, "excused>done excuse_undone")
	w.want("undone with an inspection", "28", "done", &id, history...)
	wantProblem(t, w.excuse(row.Id, "Too late"), http.StatusConflict, "inspection_done")

	// The job leaves an excused row alone. A late one can be excused too.
	w.at("29 14:30")
	decode[api.ExpectedInspectionDetail](t, w.excuse(w.row("29").ExpectedInspection.Id, "Snow"), http.StatusOK)
	id = w.send(w.at("30 14:30"))
	decode[api.ExpectedInspectionDetail](t, w.excuse(w.row("30").ExpectedInspection.Id, "Snow"), http.StatusOK)
	w.markMissed(0)
	w.want("excused before the grace period ended", "29", "excused", nil, "due>excused excused")
	w.want("excused though late", "30", "excused", &id, "due>late inspection", "late>excused excused")
}

func TestExcuseOfADayAhead(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	path := siteSchedulePath(w.site.Id)
	id := w.row("31").ExpectedInspection.Id
	decode[api.ExpectedInspectionDetail](t, w.excuse(id, "Trade show"), http.StatusOK)
	w.yard.do(http.MethodDelete, excusePath(id), "", http.StatusNoContent)
	w.want("undone while the schedule asks for it", "31", "due", nil, "due>excused excused", "excused>due excuse_undone")

	// It outlives the schedule while it is excused, and goes once it is not.
	decode[api.ExpectedInspectionDetail](t, w.excuse(id, "Trade show"), http.StatusOK)
	w.yard.do(http.MethodDelete, path, "", http.StatusNoContent)
	w.wantDays("without a schedule", "T-1", "12-31")
	w.yard.do(http.MethodDelete, excusePath(id), "", http.StatusNoContent)
	w.wantDays("without the excuse", "T-1", "")
	wantProblem(t, send(t, s, w.admin, http.MethodGet, expectedItem(id), ""), http.StatusNotFound, "not_found")

	rows, _ := s.Pool.Query(t.Context(), `
		SELECT action || ' ' || coalesce(before::text, '-') || ' ' || coalesce(after::text, '-')
		FROM audit_entries WHERE target_id = $1 AND actor_id = $2 ORDER BY id`, id, w.admin.UserID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	entry := func(status, more string) string {
		return fmt.Sprintf(`{"day": "2026-12-31", %s"status": %q, "vehicle_id": %q, "inspection_type": "pre_trip"}`, more, status, w.truck.Id)
	}
	due, excused := entry("due", ""), entry("excused", "")
	added := "expected_inspection.excused " + due + " " + entry("excused", `"reason": "Trade show", `)
	undone := "expected_inspection.excuse_undone " + excused + " " + due
	wantRows(t, "audit entries", got, []string{added, undone, added, undone})
}

// Nobody knows after the day began whether the schedule still asked for the inspection.
func TestExcuseGivenAheadStaysOnceTheDayStarts(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	id := w.row("31").ExpectedInspection.Id
	decode[api.ExpectedInspectionDetail](t, w.excuse(id, "Trade show"), http.StatusOK)
	w.yard.do(http.MethodPost, holidaysPath, fmt.Sprintf(`{"site_id":%q,"day":"2026-12-31","name":"Closed"}`, w.site.Id), http.StatusCreated)
	w.at("31 18:00")
	wantProblem(t, send(t, s, w.admin, http.MethodDelete, excusePath(id), ""), http.StatusConflict, "day_started")
	w.want("on the holiday", "31", "excused", nil, "due>excused excused")
}

func TestJobSkipsABusyOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newWatch(t, s, newFleet(t, s)), newWatch(t, s, newOtherFleet(t, s))
	olga.at("28 15:00")
	tx, err := s.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context()) //nolint:errcheck // it is over already, unless the test failed
	if err := db.New(tx).LockOrg(t.Context(), dana.admin.OrgID); err != nil {
		t.Fatal(err)
	}
	olga.markMissed(1)
	olga.want("the other org", "28", "missed", nil, "due>missed grace_ended")
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	dana.markMissed(1)
}

func TestListExpectedInspections(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	other := addSite(t, s, w.admin, "South")
	w.change(w.add("T-2", ""), fmt.Sprintf(`{"site_id":%q}`, other.Id))
	w.setSchedule(siteSchedulePath(other.Id), `["monday"]`, preTrip8)
	w.at("28 15:00")
	w.markMissed(2)
	for query, want := range map[string]int{
		"": 8, "?day=2026-12-28": 2, "?day=2026-12-27": 0, "?site_id=" + other.Id.String(): 1, "?vehicle_id=" + w.truck.Id.String(): 7,
		"?status=missed": 2, "?status=due": 6, "?status=missed&site_id=" + w.site.Id.String(): 1,
	} {
		if got := w.find(query); len(got) != want {
			t.Errorf("list%s has %d rows, want %d", query, len(got), want)
		}
	}
	all := w.find("")
	var paged []api.ExpectedInspection
	for query := "?limit=3"; query != ""; {
		got := decode[api.ExpectedInspectionList](t, send(t, s, w.admin, http.MethodGet, expectedPath+query, ""), http.StatusOK)
		paged = append(paged, got.Items...)
		query = ""
		if got.NextCursor != nil {
			query = "?limit=3&cursor=" + *got.NextCursor
		}
	}
	if !reflect.DeepEqual(paged, all) {
		t.Errorf("pages give %+v, want %+v", paged, all)
	}
	for _, query := range []string{"?status=lost", "?day=soon", "?limit=0", "?cursor=x"} {
		wantProblem(t, send(t, s, w.admin, http.MethodGet, expectedPath+query, ""), http.StatusBadRequest, "bad_request")
	}
}

func expectedCalls(id uuid.UUID) [][3]string {
	return [][3]string{
		{http.MethodGet, expectedItem(id), ""},
		{http.MethodPost, excusePath(id), `{"reason":"Snow"}`},
		{http.MethodDelete, excusePath(id), ""},
	}
}

func TestExpectedInspectionAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	calls := append(expectedCalls(w.row("28").ExpectedInspection.Id), [3]string{http.MethodGet, expectedPath, ""})
	manager := w.person("Mia", api.RoleManager)
	for _, c := range calls {
		for _, role := range []api.Role{api.RoleMechanic, api.RoleDriver} {
			actor := w.admin
			actor.Roles = []api.Role{role}
			wantProblem(t, send(t, s, actor, c[0], c[1], c[2]), http.StatusForbidden, "forbidden")
		}
		if rec := send(t, s, manager, c[0], c[1], c[2]); rec.Code >= 300 {
			t.Errorf("a manager gets %d for %s %s: %s", rec.Code, c[0], c[1], rec.Body)
		}
	}
}

func TestExpectedInspectionsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newWatch(t, s, newFleet(t, s))
	olga := newYard(t, s, newOtherFleet(t, s))
	before := dana.row("28")
	for _, c := range expectedCalls(before.ExpectedInspection.Id) {
		wantProblem(t, send(t, s, olga.admin, c[0], c[1], c[2]), http.StatusNotFound, "not_found")
	}
	for _, query := range []string{"", "?vehicle_id=" + dana.truck.Id.String(), "?site_id=" + dana.site.Id.String()} {
		got := decode[api.ExpectedInspectionList](t, send(t, s, olga.admin, http.MethodGet, expectedPath+query, ""), http.StatusOK)
		if len(got.Items) != 0 {
			t.Errorf("Olga sees %+v", got.Items)
		}
	}
	if after := dana.row("28"); !reflect.DeepEqual(after, before) {
		t.Errorf("Dana's row is now %+v, want %+v", after, before)
	}
}

func TestStatusHistoryIsLocked(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	w := newWatch(t, s, newFleet(t, s))
	w.at("28 15:00")
	w.markMissed(1)
	for _, statement := range []string{
		"UPDATE expected_inspection_changes SET cause = cause", "DELETE FROM expected_inspection_changes", "TRUNCATE expected_inspection_changes",
		"UPDATE expected_inspections SET deadline_at = deadline_at", "UPDATE expected_inspections SET day = day",
	} {
		if _, err := s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
			t.Errorf("%s: %v, want permission denied", statement, err)
		}
	}
}

// Runs the real queue. The job starts with the server, without anyone adding it.
func TestMissedJobRunsAtStart(t *testing.T) {
	t.Parallel()
	setup := newUserServer(t)
	w := newWatch(t, setup, newFleet(t, setup))
	w.at("28 15:00")
	startServer(t, setup.Pool, jobs.Every(time.Minute, schedules.MissedWorker{Store: setup.schedules(), Logger: setup.Logger}, schedules.MissedArgs{}))
	deadline := time.After(30 * time.Second)
	for w.row("28").ExpectedInspection.Status != "missed" {
		select {
		case <-deadline:
			t.Fatal("the row is not missed")
		case <-time.After(50 * time.Millisecond):
		}
	}
}
