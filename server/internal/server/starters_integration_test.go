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

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/starters"
)

const startersPath = "/api/v1/starter-templates/import"

func importStarter(t *testing.T, s *Server, actor access.Actor, name string) api.StarterImportResult {
	t.Helper()
	rec := send(t, s, actor, http.MethodPost, startersPath, fmt.Sprintf(`{"starter":%q}`, name))
	return decode[api.StarterImportResult](t, rec, http.StatusOK)
}

func listDrafts(t *testing.T, s *Server, actor access.Actor) []api.TemplateDraftSummary {
	t.Helper()
	return decode[api.TemplateDraftList](t, send(t, s, actor, http.MethodGet, draftsPath, ""), http.StatusOK).Items
}

func listTypes(t *testing.T, s *Server, actor access.Actor) []api.VehicleType {
	t.Helper()
	return decode[api.VehicleTypeList](t, send(t, s, actor, http.MethodGet, typesPath, ""), http.StatusOK).Items
}

// zoneIDs maps the name of each zone, and of each component in it, to its ID.
func zoneIDs(z []api.TemplateZone) map[string]uuid.UUID {
	ids := map[string]uuid.UUID{}
	for _, zone := range z {
		ids[zone.Name] = zone.Id
		for _, c := range zone.Components {
			ids[zone.Name+": "+c.Name] = c.Id
		}
	}
	return ids
}

func TestLoadingStartersTwice(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	count := func() (counts [5]int) {
		t.Helper()
		err := s.Pool.QueryRow(t.Context(), `
			SELECT (SELECT count(*) FROM vehicle_types), (SELECT count(*) FROM template_drafts), (SELECT count(*) FROM zones),
			  (SELECT count(*) FROM components), (SELECT count(*) FROM audit_entries)`).
			Scan(&counts[0], &counts[1], &counts[2], &counts[3], &counts[4])
		if err != nil {
			t.Fatal(err)
		}
		return counts
	}
	load := func() {
		t.Helper()
		setUp := starters.New(s.Pool, s.Clock).ImportAll(t.Context())
		if err := pgx.BeginFunc(t.Context(), s.Pool, func(tx pgx.Tx) error { return setUp(tx, dana.OrgID) }); err != nil {
			t.Fatal(err)
		}
	}
	load()
	first, drafts := count(), listDrafts(t, s, dana)
	// The zones are those of the spec: pre-trip and post-trip share them.
	if first[0] != 5 || first[1] != 10 || first[2] != 5+4+5+6+8 {
		t.Errorf("types, drafts and zones = %v, want 5, 10 and 28", first[:3])
	}
	load()
	for _, name := range []string{"tractor", "trailer", "straight_truck", "bus", "concrete_mixer"} {
		if got := importStarter(t, s, dana, name); len(got.Drafts) != 0 {
			t.Errorf("importing %s again added %+v", name, got.Drafts)
		}
	}
	if got := count(); got != first {
		t.Errorf("types, drafts, zones, components and audit entries = %v after loading again, want %v", got, first)
	}
	if got := listDrafts(t, s, dana); !reflect.DeepEqual(got, drafts) {
		t.Errorf("drafts = %+v, want %+v", got, drafts)
	}
}

func TestImportedStartersCanBePublished(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := yard{T: t, s: s, admin: newFleet(t, s)}
	for _, name := range []string{"tractor", "trailer", "straight_truck", "bus", "concrete_mixer"} {
		got := importStarter(t, s, y.admin, name)
		if len(got.Drafts) != 2 || got.Drafts[0].InspectionType != "pre_trip" || got.Drafts[1].InspectionType != "post_trip" {
			t.Fatalf("%s: drafts = %+v, want pre-trip and post-trip", name, got.Drafts)
		}
		ids := map[string]uuid.UUID{}
		for _, summary := range got.Drafts {
			d := decode[api.TemplateDraft](t, send(t, s, y.admin, http.MethodGet, draftPath(summary.Id), ""), http.StatusOK)
			if d.VehicleTypeId != got.VehicleType.Id {
				t.Errorf("%s: the draft is for type %s, want %s", name, d.VehicleTypeId, got.VehicleType.Id)
			}
			for part, id := range zoneIDs(d.Zones) {
				if known, ok := ids[part]; ok && known != id {
					t.Errorf("%s: %s has two IDs", name, part)
				}
				ids[part] = id
			}
			// Nothing is confirmed, so this also shows that every item is covered.
			if v := y.publish(d); v.Number != 1 || v.RuleSet != api.RuleSetFmcsa396 {
				t.Errorf("%s: published %+v", name, v)
			}
		}
		unique := map[uuid.UUID]bool{}
		for _, id := range ids {
			unique[id] = true
		}
		if len(unique) != len(ids) {
			t.Errorf("%s: %d names share %d IDs", name, len(ids), len(unique))
		}
	}

	// Published versions count as existing templates.
	if got := importStarter(t, s, y.admin, "bus"); len(got.Drafts) != 0 {
		t.Errorf("importing after publishing added %+v", got.Drafts)
	}
}

func TestStarterJoinsAnExistingType(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	kind := addType(t, s, y.admin, "TRAILER")
	mine := y.publish(y.save(y.draft(kind, "pre_trip", nil), zones(
		newZone("rear", newComponent("Mud flaps"), newComponent("Camera")),
		newZone("Roof", newComponent("Hatch")),
	)), allItems...)

	got := importStarter(t, s, y.admin, "trailer")
	if !reflect.DeepEqual(got.VehicleType, kind) || len(got.Drafts) != 1 || got.Drafts[0].InspectionType != "post_trip" {
		t.Fatalf("imported %+v, want a post-trip draft for %+v", got, kind)
	}
	d := decode[api.TemplateDraft](t, send(t, s, y.admin, http.MethodGet, draftPath(got.Drafts[0].Id), ""), http.StatusOK)
	ids, before := zoneIDs(d.Zones), zoneIDs(mine.Zones)
	if ids["Rear"] != before["rear"] || ids["Rear: Mud flaps"] != before["rear: Mud flaps"] {
		t.Errorf("IDs = %v, want those of the zone and component in %v", ids, before)
	}
	if len(d.Zones) != 4 {
		t.Errorf("zones = %+v, want only those of the starter", d.Zones)
	}
	if v := y.version(mine.Id); !reflect.DeepEqual(v, mine) {
		t.Errorf("version = %+v, want it unchanged: %+v", v, mine)
	}

	// A draft with changes stays too, and inspections that the type does not have are left out.
	tractor := y.save(y.draft(y.kind, "post_trip", nil), zones(newZone("Front", newComponent("Horn"))))
	decode[api.VehicleType](t, send(t, s, y.admin, http.MethodPatch, typesPath+"/"+y.kind.Id.String(), `{"inspection_types":["post_trip","pre_shift"]}`), http.StatusOK)
	if got := importStarter(t, s, y.admin, "tractor"); len(got.Drafts) != 0 {
		t.Errorf("added %+v, want nothing", got.Drafts)
	}
	if got := decode[api.TemplateDraft](t, send(t, s, y.admin, http.MethodGet, draftPath(tractor.Id), ""), http.StatusOK); !reflect.DeepEqual(got, tractor) {
		t.Errorf("draft = %+v, want it unchanged: %+v", got, tractor)
	}
}

// A draft that moves a component gives its ID another meaning, so the starter must not use it
// for the old one. The zones kept their names, so their IDs are fine.
func TestStarterAfterAMovedComponent(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	kind := addType(t, s, y.admin, "Trailer")
	v := y.publish(y.save(y.draft(kind, "pre_trip", nil), zones(newZone("Left side", newComponent("Tires")), newZone("Right side", newComponent("Paint")))), allItems...)
	next := y.draft(kind, "pre_trip", &v.Id)
	c := edited(t, next)
	left, right := &c.Zones[0], &c.Zones[1]
	left.Components, right.Components = right.Components, left.Components
	y.save(next, c)

	got := importStarter(t, s, y.admin, "trailer")
	if len(got.Drafts) != 1 {
		t.Fatalf("drafts = %+v, want one", got.Drafts)
	}
	d := decode[api.TemplateDraft](t, send(t, s, y.admin, http.MethodGet, draftPath(got.Drafts[0].Id), ""), http.StatusOK)
	ids, tires := zoneIDs(d.Zones), v.Zones[0].Components[0].Id
	if ids["Left side: Tires"] == tires || ids["Right side: Tires"] == tires {
		t.Errorf("tires have the IDs %s and %s, want new ones instead of %s", ids["Left side: Tires"], ids["Right side: Tires"], tires)
	}
	if ids["Left side"] != v.Zones[0].Id || ids["Right side"] != v.Zones[1].Id {
		t.Errorf("IDs = %v, want the zones of %+v", ids, v.Zones)
	}
	y.save(d, edited(t, d)) // which refuses an ID that is used twice
}

func TestStarterImportIsAudited(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	got := importStarter(t, s, dana, "bus")
	rows, _ := s.Pool.Query(t.Context(), `
		SELECT action || ' ' || target_id || ' ' || after::text FROM audit_entries WHERE actor_id = $1 ORDER BY id`, dana.UserID)
	entries, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{fmt.Sprintf(`vehicle_type.created %s {"name": "Bus", "can_tow": false, "rule_set": "fmcsa_396", "can_be_towed": false, "inspection_types": ["post_trip", "pre_trip"]}`, got.VehicleType.Id)}
	for _, d := range got.Drafts {
		want = append(want, fmt.Sprintf(`template_draft.created %s {"starter": "bus", "inspection_type": %q, "starter_version": 2, "vehicle_type_id": %q}`, d.Id, d.InspectionType, got.VehicleType.Id))
	}
	if !slices.Equal(entries, want) {
		t.Errorf("entries:\n%s\nwant:\n%s", strings.Join(entries, "\n"), strings.Join(want, "\n"))
	}
}

func TestStarterAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newFleet(t, s), newOtherFleet(t, s)
	for _, role := range []api.Role{api.RoleManager, api.RoleMechanic, api.RoleDriver} {
		actor := access.Actor{OrgID: dana.OrgID, UserID: dana.UserID, Roles: []api.Role{role}}
		wantProblem(t, send(t, s, actor, http.MethodPost, startersPath, `{"starter":"bus"}`), http.StatusForbidden, "forbidden")
	}
	for _, body := range []string{`{}`, `{"starter":"boat"}`, `{"starter":"../files/bus"}`} {
		wantProblem(t, send(t, s, dana, http.MethodPost, startersPath, body), http.StatusBadRequest, "bad_request")
	}

	// The request names no record of an org, so there is nothing to answer 404 for. Each org
	// gets its own copy, which the other cannot read.
	hers := importStarter(t, s, olga, "bus")
	if got := listTypes(t, s, dana); len(got) != 0 {
		t.Errorf("Dana sees %+v", got)
	}
	wantProblem(t, send(t, s, dana, http.MethodGet, draftPath(hers.Drafts[0].Id), ""), http.StatusNotFound, "not_found")
	mine := importStarter(t, s, dana, "bus")
	if len(mine.Drafts) != 2 || mine.VehicleType.Id == hers.VehicleType.Id {
		t.Errorf("Dana got %+v, want her own copy of %+v", mine, hers)
	}
	if got := listDrafts(t, s, olga); !reflect.DeepEqual(got, hers.Drafts) {
		t.Errorf("Olga has %+v, want %+v", got, hers.Drafts)
	}
}

// A mixer from start to finish: the starter is published as it is, every zone gets a tag, and a
// driver scans all of them and finds a cracked chute.
func TestInspectingAConcreteMixer(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	starter := importStarter(t, s, g.admin, "concrete_mixer")
	draft := decode[api.TemplateDraft](t, send(t, s, g.admin, http.MethodGet, draftPath(starter.Drafts[0].Id), ""), http.StatusOK)
	g.version = g.publish(draft)
	if g.version.InspectionType != "pre_trip" {
		t.Fatalf("published %s, want the pre-trip", g.version.InspectionType)
	}
	g.kind = starter.VehicleType
	g.truck = g.add("M-1", "")
	tags := g.create(len(g.version.Zones))
	for i, zone := range g.version.Zones {
		tags[i] = g.do(tags[i], "assign", place(g.truck, zone.Id, ""))
	}
	g.setClock(g.clock.Now().Add(24 * time.Hour))

	sub := g.finished()
	sub.Record.Scans = nil
	for i, zone := range g.version.Zones {
		sub.Record.Scans = append(sub.Record.Scans, g.scan(zone.Id, g.address(tags[i])))
	}
	chute, ok := zoneIDs(g.version.Zones)["Chutes: Main chute and pivot"]
	if !ok {
		t.Fatalf("zones = %+v, want a main chute", g.version.Zones)
	}
	found := &api.ReportedDefect{Id: newID(), Note: "Crack next to the pivot", PhotoIds: []uuid.UUID{}}
	for i := range sub.Record.Answers {
		if sub.Record.Answers[i].ComponentId == chute {
			sub.Record.Answers[i].Result, sub.Record.Answers[i].Defect = api.AnswerResultDefect, found
		}
	}
	// The template asks for a photo of a broken chute.
	wantProblem(t, g.put(g.driver, sub), http.StatusUnprocessableEntity, "inspection_unfinished")
	found.PhotoIds = []uuid.UUID{newID()}

	got := g.submit(sub)
	if len(got.UnscannedZoneIds) != 0 || got.VerificationLevel == nil || *got.VerificationLevel != api.ScanVerdictBasic {
		t.Errorf("zones without a scan = %v and level = %v, want none and basic", got.UnscannedZoneIds, got.VerificationLevel)
	}
	d := g.read(found.Id).Defect
	if d.VehicleId != g.truck.Id || *d.ZoneName != "Chutes" || *d.ComponentName != "Main chute and pivot" || d.Severity != api.DefectSeveritySafety || d.Note != found.Note {
		t.Errorf("defect = %+v, want the cracked chute of M-1", d)
	}
	if queue := g.queue(""); !slices.Equal(queue, []uuid.UUID{found.Id}) {
		t.Errorf("the mechanic sees %v, want only %s", queue, found.Id)
	}
	if status := g.vehicle(g.driver, g.truck.Id).VehicleStatus; status != api.VehicleStatusDoNotOperate {
		t.Errorf("status = %s, want do_not_operate", status)
	}
}
