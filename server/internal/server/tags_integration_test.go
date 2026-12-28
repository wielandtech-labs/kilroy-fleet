// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
)

const (
	tagsPath         = "/api/v1/tags"
	lookupPath       = tagsPath + "/lookup"
	assignmentsPath  = "/api/v1/tag-assignments"
	labelsPath       = "/api/v1/tag-labels"
	vehicleZonesPath = "/api/v1/vehicle-zones"
)

// tagged is a yard whose tractors have the zones Front and Rear, with a clock to move.
type tagged struct {
	yard
	clock       *clock.Fake
	front, rear uuid.UUID
}

func newTagged(t *testing.T, s *Server, admin access.Actor) tagged {
	t.Helper()
	y := newYard(t, s, admin)
	d := y.save(y.draft(y.kind, "pre_trip", nil), zones(newZone("Front", newComponent("Truck", allItems...)), newZone("Rear", newComponent("Doors"))))
	v := y.publish(d)
	return tagged{y, s.Clock.(*clock.Fake), v.Zones[0].Id, v.Zones[1].Id}
}

func (y tagged) setClock(to time.Time) { y.clock.Advance(to.Sub(y.clock.Now())) }

func (y tagged) create(count int) []api.Tag {
	y.Helper()
	rec := send(y.T, y.s, y.admin, http.MethodPost, tagsPath, fmt.Sprintf(`{"count":%d}`, count))
	return decode[api.TagBatch](y.T, rec, http.StatusCreated).Items
}

func place(v api.Vehicle, zone uuid.UUID, more string) string {
	return fmt.Sprintf(`{"vehicle_id":%q,"zone_id":%q%s}`, v.Id, zone, more)
}

func replacement(tag api.Tag, more string) string {
	return fmt.Sprintf(`{"new_tag_id":%q,"reason":"Cracked"%s}`, tag.Id, more)
}

func tagPath(tag api.Tag, action string) string {
	return tagsPath + "/" + tag.Id.String() + "/" + action
}

func (y tagged) do(tag api.Tag, action, body string) api.Tag {
	y.Helper()
	return decode[api.Tag](y.T, send(y.T, y.s, y.admin, http.MethodPost, tagPath(tag, action), body), http.StatusOK)
}

func (y tagged) refused(tag api.Tag, action, body string, status int, code string) {
	y.Helper()
	wantProblem(y.T, send(y.T, y.s, y.admin, http.MethodPost, tagPath(tag, action), body), status, code)
}

func (y tagged) assignments(query url.Values) []api.TagAssignment {
	y.Helper()
	return decode[api.TagAssignmentList](y.T, send(y.T, y.s, y.admin, http.MethodGet, assignmentsPath+"?"+query.Encode(), ""), http.StatusOK).Items
}

// holder returns the tag that a zone had at a time, or the zero ID.
func (y tagged) holder(v api.Vehicle, zone uuid.UUID, at time.Time) uuid.UUID {
	y.Helper()
	found := y.assignments(url.Values{"vehicle_id": {v.Id.String()}, "zone_id": {zone.String()}, "at": {at.Format(time.RFC3339Nano)}})
	if len(found) > 1 {
		y.Fatalf("%d tags held one zone at %s: %+v", len(found), at, found)
	}
	if len(found) == 0 {
		return uuid.Nil
	}
	return found[0].TagId
}

func (y tagged) zonesOf(v api.Vehicle) []api.VehicleZone {
	y.Helper()
	page := decode[api.VehicleZonesList](y.T, send(y.T, y.s, y.admin, http.MethodGet, vehicleZonesPath+"?vehicle_id="+v.Id.String(), ""), http.StatusOK)
	if len(page.Items) != 1 || page.Items[0].VehicleId != v.Id {
		y.Fatalf("zones of %s = %+v", v.UnitNumber, page)
	}
	return page.Items[0].Zones
}

func TestCreateAndLookUpTags(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	created := y.create(3)
	if len(created) != 3 || created[0].PublicId == created[1].PublicId {
		t.Fatalf("created %+v", created)
	}
	want := api.Tag{Id: created[1].Id, PublicId: created[1].PublicId, Status: api.TagStatusUnassigned, CreatedAt: testTime}
	if !reflect.DeepEqual(created[1], want) {
		t.Errorf("created %+v, want %+v", created[1], want)
	}

	// The host and the tap values of a secure tag do not matter.
	for _, address := range []string{s.PublicURL + "/t/" + want.PublicId, "https://old.example/t/" + want.PublicId + "?u=04DE5F1EACC040&n=00003D&c=94EED9EE65337086"} {
		got := decode[api.Tag](t, send(t, s, y.admin, http.MethodPost, lookupPath, fmt.Sprintf(`{"address":%q}`, address)), http.StatusOK)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s is %+v, want %+v", address, got, want)
		}
	}
	wantProblem(t, send(t, s, y.admin, http.MethodPost, lookupPath, `{"address":"https://kilroy.example.com/t/aebagbafaydqqcikbmga2dqpca"}`), http.StatusNotFound, "not_found")
	wantProblem(t, send(t, s, y.admin, http.MethodPost, lookupPath, `{"address":"https://example.com/menu"}`), http.StatusBadRequest, "bad_request")

	for _, count := range []string{"0", "-1", "201"} {
		wantProblem(t, send(t, s, y.admin, http.MethodPost, tagsPath, `{"count":`+count+`}`), http.StatusBadRequest, "bad_request")
	}

	first := decode[api.TagList](t, send(t, s, y.admin, http.MethodGet, tagsPath+"?limit=2", ""), http.StatusOK)
	if !reflect.DeepEqual(first.Items, created[:2]) || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	y.do(created[2], "retire", `{"reason":"Misprint"}`)
	second := decode[api.TagList](t, send(t, s, y.admin, http.MethodGet, tagsPath+"?status=unassigned&cursor="+*first.NextCursor, ""), http.StatusOK)
	if len(second.Items) != 0 || second.NextCursor != nil {
		t.Errorf("unassigned tags after the first page = %+v, want none", second)
	}
	wantProblem(t, send(t, s, y.admin, http.MethodGet, tagsPath+"?status=lost", ""), http.StatusBadRequest, "bad_request")
}

func TestTagHistory(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	truck, other := y.add("T-1", ""), y.add("T-2", "")
	tags := y.create(2)
	old, spare := tags[0], tags[1]
	tick := time.Microsecond // the smallest step that Postgres keeps

	assigned := testTime.Add(time.Hour)
	y.setClock(assigned)
	got := y.do(old, "assign", place(truck, y.front, ""))
	if got.Status != api.TagStatusActive || got.Assignment == nil || !got.Assignment.StartedAt.Equal(assigned) || got.Assignment.EndedAt != nil {
		t.Errorf("assigned %+v", got)
	}
	y.setClock(assigned.Add(time.Minute))
	if again := y.do(old, "assign", place(truck, y.front, "")); !reflect.DeepEqual(again, got) {
		t.Errorf("assigning it again gives %+v, want no change", again)
	}

	replaced := assigned.Add(time.Hour)
	y.setClock(replaced)
	if got := y.do(old, "replace", replacement(spare, "")); got.Id != spare.Id || got.Status != api.TagStatusActive {
		t.Errorf("replaced with %+v, want the new tag", got)
	}
	moved := replaced.Add(time.Hour)
	y.setClock(moved)
	y.do(spare, "assign", place(other, y.rear, `,"move":true`))

	for _, tt := range []struct {
		vehicle api.Vehicle
		zone    uuid.UUID
		at      time.Time
		want    uuid.UUID
	}{
		{truck, y.front, assigned.Add(-tick), uuid.Nil},
		{truck, y.front, assigned, old.Id},
		{truck, y.front, replaced.Add(-tick), old.Id},
		{truck, y.front, replaced, spare.Id},
		{truck, y.front, moved.Add(-tick), spare.Id},
		{truck, y.front, moved, uuid.Nil},
		{truck, y.rear, replaced, uuid.Nil},
		{other, y.rear, moved.Add(-tick), uuid.Nil},
		{other, y.rear, moved, spare.Id},
		{other, y.rear, moved.Add(1000 * time.Hour), spare.Id},
	} {
		if got := y.holder(tt.vehicle, tt.zone, tt.at); got != tt.want {
			t.Errorf("%s at %s was held by %s, want %s", tt.vehicle.UnitNumber, tt.at, got, tt.want)
		}
	}

	history := y.assignments(url.Values{"tag_id": {spare.Id.String()}})
	if len(history) != 2 || history[0].VehicleId != truck.Id || history[0].EndedAt == nil || !history[0].EndedAt.Equal(history[1].StartedAt) {
		t.Errorf("history of the new tag = %+v, want two that meet", history)
	}
	retired := decode[api.TagList](t, send(t, s, y.admin, http.MethodGet, tagsPath+"?status=retired", ""), http.StatusOK).Items
	if len(retired) != 1 || retired[0].Id != old.Id || !retired[0].RetiredAt.Equal(replaced) || *retired[0].RetiredReason != "Cracked" || retired[0].Assignment != nil {
		t.Errorf("retired tags = %+v, want the old one", retired)
	}
}

// The history must not overlap, even if someone sets the server's clock back.
func TestTagChangesWithTheClockSetBack(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	truck := y.add("T-1", "")
	tags := y.create(3)
	y.do(tags[0], "assign", place(truck, y.front, ""))
	y.setClock(testTime.Add(-time.Hour))
	y.do(tags[0], "replace", replacement(tags[1], ""))
	y.do(tags[1], "replace", replacement(tags[2], ""))
	for at, want := range map[time.Time]uuid.UUID{testTime.Add(-time.Microsecond): uuid.Nil, testTime: tags[2].Id} {
		if got := y.holder(truck, y.front, at); got != want {
			t.Errorf("at %s the zone was held by %s, want %s", at, got, want)
		}
	}
}

func TestRefusedTagChanges(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	truck, sold := y.add("T-1", ""), y.add("T-2", "")
	y.change(sold, `{"status":"retired"}`)
	tags := y.create(4)
	front, rear, spare, retired := tags[0], tags[1], tags[2], tags[3]
	y.do(front, "assign", place(truck, y.front, ""))
	y.do(rear, "assign", place(truck, y.rear, ""))
	y.do(retired, "retire", `{"reason":" Lost "}`)
	before := y.zonesOf(truck)

	unknown := api.Tag{Id: uuid.MustParse("01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3")}
	y.refused(spare, "assign", place(truck, y.front, ""), http.StatusConflict, "zone_has_tag")
	y.refused(rear, "assign", place(truck, y.front, `,"move":true`), http.StatusConflict, "zone_has_tag")
	y.refused(front, "assign", place(sold, y.front, ""), http.StatusConflict, "tag_in_use")
	y.refused(spare, "assign", place(sold, y.front, ""), http.StatusConflict, "vehicle_retired")
	y.refused(spare, "assign", place(truck, unknown.Id, ""), http.StatusBadRequest, "bad_request")
	y.refused(spare, "assign", place(api.Vehicle{Id: unknown.Id}, y.front, ""), http.StatusBadRequest, "bad_request")
	y.refused(spare, "assign", `{}`, http.StatusBadRequest, "bad_request")
	y.refused(front, "replace", replacement(rear, ""), http.StatusConflict, "tag_in_use")
	y.refused(front, "replace", replacement(retired, ""), http.StatusConflict, "tag_unusable")
	y.refused(front, "replace", replacement(front, ""), http.StatusBadRequest, "bad_request")
	y.refused(front, "replace", replacement(unknown, ""), http.StatusBadRequest, "bad_request")
	y.refused(front, "replace", fmt.Sprintf(`{"new_tag_id":%q,"reason":" "}`, spare.Id), http.StatusBadRequest, "bad_request")
	y.refused(spare, "replace", replacement(front, ""), http.StatusConflict, "tag_unassigned")
	y.refused(front, "retire", `{"reason":""}`, http.StatusBadRequest, "bad_request")
	for _, action := range []string{"assign", "replace", "retire"} {
		body := map[string]string{"assign": place(truck, y.front, ""), "replace": replacement(spare, ""), "retire": `{"reason":"Lost"}`}[action]
		y.refused(unknown, action, body, http.StatusNotFound, "not_found")
	}
	if after := y.zonesOf(truck); !reflect.DeepEqual(after, before) {
		t.Errorf("zones = %+v, want them unchanged: %+v", after, before)
	}

	// Retiring twice keeps the first reason.
	if got := y.do(retired, "retire", `{"reason":"Other"}`); *got.RetiredReason != "Lost" {
		t.Errorf("reason = %q, want the first one", *got.RetiredReason)
	}
	// A tag can take the place of another one from its own vehicle.
	if got := y.do(front, "replace", replacement(rear, `,"move":true`)); got.Assignment.ZoneId != y.front {
		t.Errorf("moved to %+v", got)
	}
	if got := y.zonesOf(truck); got[0].Tag.Id != rear.Id || got[1].Tag != nil {
		t.Errorf("zones = %+v, want only the front to have a tag", got)
	}
}

// Two requests at once, and SQL that goes around the server's own checks.
func TestDatabaseKeepsOneTagPerZone(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	truck := y.add("T-1", "")
	tags := y.create(8)
	codes := make(chan int, len(tags))
	for _, tag := range tags {
		go func() {
			codes <- send(t, s, y.admin, http.MethodPost, tagPath(tag, "assign"), place(truck, y.front, "")).Code
		}()
	}
	var got []int
	for range tags {
		got = append(got, <-codes)
	}
	slices.Sort(got)
	if got[0] != http.StatusOK || got[1] != http.StatusConflict || got[len(got)-1] != http.StatusConflict {
		t.Errorf("statuses = %v, want one 200 and then only 409", got)
	}

	holder := y.holder(truck, y.front, testTime)
	insert := func(tag, zone uuid.UUID) string {
		_, err := s.Pool.Exec(t.Context(), `INSERT INTO tag_assignments (id, org_id, tag_id, vehicle_id, zone_id, started_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			uuid.Must(uuid.NewV7()), y.admin.OrgID, tag, truck.Id, zone, testTime)
		if pgErr, ok := err.(*pgconn.PgError); ok { //nolint:errorlint // Exec returns it as it is
			return pgErr.ConstraintName
		}
		return fmt.Sprint(err)
	}
	spare := tags[slices.IndexFunc(tags, func(tag api.Tag) bool { return tag.Id != holder })].Id
	if got := insert(spare, y.front); got != "tag_assignments_one_tag_per_zone" {
		t.Errorf("a second tag in a zone: %s", got)
	}
	if got := insert(holder, y.rear); got != "tag_assignments_one_zone_per_tag" {
		t.Errorf("a tag in a second zone: %s", got)
	}
	for _, statement := range []string{
		"DELETE FROM tags", "DELETE FROM tag_assignments", "TRUNCATE tag_assignments",
		"UPDATE tag_assignments SET started_at = started_at", "UPDATE tag_assignments SET zone_id = zone_id", "UPDATE tags SET public_id = public_id",
	} {
		if _, err := s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
			t.Errorf("%s: %v, want permission denied", statement, err)
		}
	}
}

func TestVehicleZones(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	truck, sold := y.add("T-1", ""), y.add("T-2", "")
	y.change(sold, `{"status":"retired"}`)
	bus := addType(t, s, y.admin, "Bus") // has no template
	coach := y.add("B-1", "")
	y.change(coach, fmt.Sprintf(`{"type_id":%q}`, bus.Id))
	tag := y.create(1)[0]
	tag = y.do(tag, "assign", place(truck, y.rear, ""))

	want := []api.VehicleZones{
		{VehicleId: truck.Id, Zones: []api.VehicleZone{
			{ZoneId: y.front, Name: "Front", InUse: true, RequiresScan: true},
			{ZoneId: y.rear, Name: "Rear", InUse: true, RequiresScan: true, Tag: &tag},
		}},
		{VehicleId: coach.Id, Zones: []api.VehicleZone{}},
	}
	got := decode[api.VehicleZonesList](t, send(t, s, y.admin, http.MethodGet, vehicleZonesPath, ""), http.StatusOK)
	if !reflect.DeepEqual(got.Items, want) {
		t.Errorf("zones = %+v, want %+v", got.Items, want)
	}
	first := decode[api.VehicleZonesList](t, send(t, s, y.admin, http.MethodGet, vehicleZonesPath+"?limit=1", ""), http.StatusOK)
	if len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := decode[api.VehicleZonesList](t, send(t, s, y.admin, http.MethodGet, vehicleZonesPath+"?limit=1&cursor="+*first.NextCursor, ""), http.StatusOK)
	if !reflect.DeepEqual(second.Items, want[1:]) || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}

	// A retired vehicle is listed for as long as it holds tags, so that they are not forgotten.
	old := y.add("T-9", "")
	left := y.do(y.create(1)[0], "assign", place(old, y.front, ""))
	y.change(old, `{"status":"retired"}`)
	if got := y.zonesOf(old); !reflect.DeepEqual(got, []api.VehicleZone{{ZoneId: y.front, Name: "Front", Tag: &left}}) {
		t.Errorf("zones of a retired vehicle = %+v, want only the one with a tag", got)
	}
	y.do(left, "retire", `{"reason":"Sold"}`)
	got = decode[api.VehicleZonesList](t, send(t, s, y.admin, http.MethodGet, vehicleZonesPath, ""), http.StatusOK)
	if !reflect.DeepEqual(got.Items, want) {
		t.Errorf("after retiring its tag, zones = %+v, want %+v", got.Items, want)
	}

	// The post-trip shares the front, does not need a scan there, and adds the cab. The new
	// pre-trip drops the rear and renames the front, but only once it is published.
	front, cab := newZone("Front", newComponent("Lights")), newZone("Cab", newComponent("Horn"))
	front.Id, front.RequiresScan, cab.RequiresScan = &y.front, new(bool), new(bool)
	y.publish(y.save(y.draft(y.kind, "post_trip", nil), zones(cab, front)), allItems...)
	front.Name, front.RequiresScan = "Nose", nil
	d := y.save(y.draft(y.kind, "pre_trip", nil), zones(front))
	if got := y.zonesOf(truck); got[0].Name != "Front" || len(got) != 3 || !got[1].InUse {
		t.Errorf("before publishing, zones = %+v", got)
	}
	y.setClock(testTime.Add(time.Hour))
	y.publish(d, allItems...)
	after := y.zonesOf(truck)
	cabID := after[min(1, len(after)-1)].ZoneId
	want[0].Zones = []api.VehicleZone{
		{ZoneId: y.front, Name: "Nose", InUse: true, RequiresScan: true},
		{ZoneId: cabID, Name: "Cab", InUse: true},
		{ZoneId: y.rear, Name: "Rear", Tag: &tag},
	}
	if !reflect.DeepEqual(after, want[0].Zones) {
		t.Errorf("after publishing, zones = %+v, want %+v", after, want[0].Zones)
	}
	y.refused(y.create(1)[0], "assign", place(y.add("T-3", ""), y.rear, ""), http.StatusBadRequest, "bad_request")

	// Without post-trips, nobody needs the cab.
	send(t, s, y.admin, http.MethodPatch, typesPath+"/"+y.kind.Id.String(), `{"inspection_types":["pre_trip"]}`)
	if got := y.zonesOf(truck); len(got) != 2 || got[1].ZoneId != y.rear {
		t.Errorf("without post-trips, zones = %+v", got)
	}
}

func TestTagLabels(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	truck := y.add("T-1", "")
	tags := y.create(2)
	y.do(tags[0], "assign", place(truck, y.front, ""))
	for _, size := range []string{"square_2in", "wide_2x4in"} {
		rec := send(t, s, y.admin, http.MethodPost, labelsPath, fmt.Sprintf(`{"size":%q,"tag_ids":[%q,%q]}`, size, tags[0].Id, tags[1].Id))
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(rec.Body.Bytes(), []byte("%PDF-")) {
			t.Errorf("%s: %d %v", size, rec.Code, rec.Header())
		}
	}
	printed, err := s.tags().Labels(t.Context(), y.admin.OrgID, s.PublicURL, []uuid.UUID{tags[1].Id, tags[0].Id})
	if err != nil {
		t.Fatal(err)
	}
	if printed[0].Unit != "" || printed[0].Zone != "" || printed[1].Unit != "T-1" || printed[1].Zone != "Front" || printed[1].Address != "https://kilroy.example.com/t/"+tags[0].PublicId {
		t.Errorf("labels = %+v", printed)
	}

	for _, body := range []string{`{"size":"square_2in","tag_ids":[]}`, fmt.Sprintf(`{"size":"tiny","tag_ids":[%q]}`, tags[0].Id)} {
		wantProblem(t, send(t, s, y.admin, http.MethodPost, labelsPath, body), http.StatusBadRequest, "bad_request")
	}
	y.do(tags[1], "retire", `{"reason":"Lost"}`)
	wantProblem(t, send(t, s, y.admin, http.MethodPost, labelsPath, fmt.Sprintf(`{"size":"square_2in","tag_ids":[%q]}`, tags[1].Id)), http.StatusConflict, "tag_unusable")
}

func TestTagAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	truck := y.add("T-1", "")
	tag := y.create(1)[0]
	lookup := fmt.Sprintf(`{"address":"https://x.example/t/%s"}`, tag.PublicId)
	requests := []struct {
		method, path, body string
		managers           bool
	}{
		{http.MethodGet, tagsPath, "", true},
		{http.MethodPost, lookupPath, lookup, true},
		{http.MethodGet, assignmentsPath, "", true},
		{http.MethodGet, vehicleZonesPath, "", true},
		{http.MethodPost, tagsPath, `{"count":1}`, false},
		{http.MethodPost, tagPath(tag, "assign"), place(truck, y.front, ""), false},
		{http.MethodPost, tagPath(tag, "replace"), replacement(tag, ""), false},
		{http.MethodPost, tagPath(tag, "retire"), `{"reason":"Lost"}`, false},
		{http.MethodPost, labelsPath, fmt.Sprintf(`{"size":"square_2in","tag_ids":[%q]}`, tag.Id), false},
	}
	for _, role := range []api.Role{api.RoleManager, api.RoleMechanic, api.RoleDriver} {
		actor := y.admin
		actor.Roles = []api.Role{role}
		for _, r := range requests {
			rec := send(t, s, actor, r.method, r.path, r.body)
			if !r.managers || role != api.RoleManager {
				wantProblem(t, rec, http.StatusForbidden, "forbidden")
			} else if rec.Code != http.StatusOK {
				t.Errorf("%s: %s %s = %d, want 200", role, r.method, r.path, rec.Code)
			}
		}
	}
}

func TestTagsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newTagged(t, s, newFleet(t, s))
	olga := newTagged(t, s, newOtherFleet(t, s))
	truck, hers := dana.add("T-1", ""), olga.add("T-1", "")
	tag, own := dana.create(1)[0], olga.create(1)[0]
	dana.do(tag, "assign", place(truck, dana.front, ""))

	olga.refused(tag, "assign", place(hers, olga.front, `,"move":true`), http.StatusNotFound, "not_found")
	olga.refused(tag, "replace", replacement(own, ""), http.StatusNotFound, "not_found")
	olga.refused(tag, "retire", `{"reason":"Lost"}`, http.StatusNotFound, "not_found")
	wantProblem(t, send(t, s, olga.admin, http.MethodPost, lookupPath, fmt.Sprintf(`{"address":"https://x.example/t/%s"}`, tag.PublicId)), http.StatusNotFound, "not_found")
	wantProblem(t, send(t, s, olga.admin, http.MethodPost, labelsPath, fmt.Sprintf(`{"size":"square_2in","tag_ids":[%q]}`, tag.Id)), http.StatusNotFound, "not_found")

	// Nor can she use Dana's vehicle, zone or tag with her own.
	olga.refused(own, "assign", place(truck, dana.front, ""), http.StatusBadRequest, "bad_request")
	olga.refused(own, "assign", place(hers, dana.front, ""), http.StatusBadRequest, "bad_request")
	olga.do(own, "assign", place(hers, olga.front, ""))
	olga.refused(own, "replace", replacement(tag, `,"move":true`), http.StatusBadRequest, "bad_request")

	for path, want := range map[string]int{
		tagsPath: 1, assignmentsPath: 1, vehicleZonesPath: 1,
		assignmentsPath + "?vehicle_id=" + truck.Id.String():  0,
		vehicleZonesPath + "?vehicle_id=" + truck.Id.String(): 0,
	} {
		rec := send(t, s, olga.admin, http.MethodGet, path, "")
		if got := decode[struct{ Items []any }](t, rec, http.StatusOK); len(got.Items) != want || strings.Contains(rec.Body.String(), tag.Id.String()) {
			t.Errorf("Olga sees %s at %s, want %d of her own", rec.Body, path, want)
		}
	}
}

func TestTagChangesAreAudited(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newTagged(t, s, newFleet(t, s))
	truck := y.add("T-1", "")
	tags := y.create(2)
	y.do(tags[0], "assign", place(truck, y.front, ""))
	y.do(tags[0], "assign", place(truck, y.front, "")) // no change
	y.do(tags[0], "replace", replacement(tags[1], ""))

	rows, _ := s.Pool.Query(t.Context(), `SELECT action || ' ' || target_id || ' ' || coalesce(before->>'zone_id', '-') || ' ' || coalesce(after->>'zone_id', '-') || ' ' || coalesce(after->>'reason', '-') || ' ' || coalesce(after->>'replaced_by_tag_id', '-')
		FROM audit_entries WHERE action LIKE 'tag.%' AND org_id = $1 AND actor_id = $2 ORDER BY id`, y.admin.OrgID, y.admin.UserID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		fmt.Sprintf("tag.created %s - - - -", tags[0].Id),
		fmt.Sprintf("tag.created %s - - - -", tags[1].Id),
		fmt.Sprintf("tag.assigned %s - %s - -", tags[0].Id, y.front),
		fmt.Sprintf("tag.retired %s %s - Cracked %s", tags[0].Id, y.front, tags[1].Id),
		fmt.Sprintf("tag.assigned %s - %s - -", tags[1].Id, y.front),
	}
	if !slices.Equal(got, want) {
		t.Errorf("audit log:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
