// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

const (
	draftsPath   = "/api/v1/template-drafts"
	versionsPath = "/api/v1/template-versions"
)

var allItems = []api.FmcsaItem{
	"service_brakes", "parking_brake", "steering", "lights_reflectors", "tires", "horn", "wipers", "mirrors",
	"coupling_devices", "wheels_rims", "emergency_equipment",
}

func (y yard) draft(kind api.VehicleType, inspection api.InspectionType, from *uuid.UUID) api.TemplateDraft {
	y.Helper()
	body := asJSON(y.T, api.NewTemplateDraft{VehicleTypeId: kind.Id, InspectionType: inspection, FromVersionId: from})
	return decode[api.TemplateDraft](y.T, send(y.T, y.s, y.admin, http.MethodPost, draftsPath, body), http.StatusCreated)
}

func (y yard) save(d api.TemplateDraft, c api.TemplateDraftContent) api.TemplateDraft {
	y.Helper()
	c.Revision = d.Revision
	return decode[api.TemplateDraft](y.T, send(y.T, y.s, y.admin, http.MethodPut, draftPath(d.Id), asJSON(y.T, c)), http.StatusOK)
}

func (y yard) publish(d api.TemplateDraft, confirmed ...api.FmcsaItem) api.TemplateVersion {
	y.Helper()
	body := asJSON(y.T, api.TemplatePublication{Revision: d.Revision, ConfirmedUncoveredItems: &confirmed})
	return decode[api.TemplateVersion](y.T, send(y.T, y.s, y.admin, http.MethodPost, draftPath(d.Id)+"/publish", body), http.StatusCreated)
}

func (y yard) version(id uuid.UUID) api.TemplateVersion {
	y.Helper()
	return decode[api.TemplateVersion](y.T, send(y.T, y.s, y.admin, http.MethodGet, versionPath(id), ""), http.StatusOK)
}

func draftPath(id uuid.UUID) string   { return draftsPath + "/" + id.String() }
func versionPath(id uuid.UUID) string { return versionsPath + "/" + id.String() }

func asJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func newZone(name string, components ...api.TemplateComponentInput) api.TemplateZoneInput {
	return api.TemplateZoneInput{Name: name, Components: append([]api.TemplateComponentInput{}, components...)}
}

func newComponent(name string, items ...api.FmcsaItem) api.TemplateComponentInput {
	return api.TemplateComponentInput{
		Name: name, AllowedAnswers: []api.AnswerResult{"ok", "defect"}, DefaultSeverity: api.DefectSeveritySafety, FmcsaItems: &items,
	}
}

func zones(z ...api.TemplateZoneInput) api.TemplateDraftContent {
	return api.TemplateDraftContent{Zones: z}
}

// edited returns a draft's content as the client would send it back.
func edited(t *testing.T, d api.TemplateDraft) api.TemplateDraftContent {
	t.Helper()
	var c api.TemplateDraftContent
	if err := json.Unmarshal([]byte(asJSON(t, d)), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDraftContent(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	d := y.draft(y.kind, api.InspectionTypePreTrip, nil)
	want := api.TemplateDraft{
		Id: d.Id, VehicleTypeId: y.kind.Id, InspectionType: api.InspectionTypePreTrip, Revision: 1, UpdatedAt: d.UpdatedAt,
		Zones: []api.TemplateZone{},
	}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("created %+v, want %+v", d, want)
	}

	body := `{"revision":1,"zones":[
		{"name":" Rear ","requires_scan":false,"components":[]},
		{"name":"Front","components":[
			{"name":"Wipers","allowed_answers":["ok","defect"],"default_severity":"minor"},
			{"name":"Lights","instructions":"Turn them on.","allowed_answers":["ok","defect","not_applicable"],
			 "defect_needs_photo":true,"default_severity":"safety","fmcsa_items":["lights_reflectors","horn"]}]}],
		"not_applicable_items":[{"item":"coupling_devices","reason":"Tows nothing"}]}`
	d = decode[api.TemplateDraft](t, send(t, s, y.admin, http.MethodPut, draftPath(d.Id), body), http.StatusOK)
	if len(d.Zones) != 2 || len(d.Zones[1].Components) != 2 {
		t.Fatalf("saved %+v, want two zones and two components", d)
	}
	front := d.Zones[1]
	want.Revision, want.UpdatedAt = 2, d.UpdatedAt
	want.Zones = []api.TemplateZone{
		{Id: d.Zones[0].Id, Name: "Rear", Components: []api.TemplateComponent{}},
		{Id: front.Id, Name: "Front", RequiresScan: true, Components: []api.TemplateComponent{
			{Id: front.Components[0].Id, Name: "Wipers", AllowedAnswers: []api.AnswerResult{"defect", "ok"}, DefaultSeverity: "minor"},
			{
				Id: front.Components[1].Id, Name: "Lights", Instructions: "Turn them on.",
				AllowedAnswers:   []api.AnswerResult{"defect", "not_applicable", "ok"},
				DefectNeedsPhoto: true, DefaultSeverity: "safety", FmcsaItems: &[]api.FmcsaItem{"horn", "lights_reflectors"},
			},
		}},
	}
	want.NotApplicableItems = &[]api.NotApplicableItem{{Item: "coupling_devices", Reason: "Tows nothing"}}
	if !reflect.DeepEqual(d, want) {
		t.Errorf("saved %+v, want %+v", d, want)
	}
	if got := decode[api.TemplateDraft](t, send(t, s, y.admin, http.MethodGet, draftPath(d.Id), ""), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v, want %+v", got, want)
	}
	if got := y.save(d, edited(t, d)); !reflect.DeepEqual(got, want) {
		t.Errorf("saving it unchanged gives %+v, want the same revision", got)
	}
}

func TestInvalidDraftsAreRefused(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	bus := addType(t, s, y.admin, "Bus")
	busVersion := y.publish(y.save(y.draft(bus, "pre_trip", nil), zones(newZone("Front", newComponent("Horn")))), allItems...)
	d := y.draft(y.kind, "pre_trip", nil)

	unknown := "01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3"
	for _, body := range []string{
		`{"revision":1}`,
		`{"revision":1,"zones":[{"name":"Front"}]}`,
		`{"revision":1,"zones":[{"name":"","components":[]}]}`,
		fmt.Sprintf(`{"revision":1,"zones":[{"id":%q,"name":"Front","components":[]}]}`, unknown),
		fmt.Sprintf(`{"revision":1,"zones":[{"id":%q,"name":"Front","components":[]}]}`, busVersion.Zones[0].Id),
		fmt.Sprintf(`{"revision":1,"zones":[{"name":"Front","components":[{"id":%q,"name":"Horn","allowed_answers":["ok","defect"],"default_severity":"minor"}]}]}`,
			busVersion.Zones[0].Components[0].Id),
	} {
		wantProblem(t, send(t, s, y.admin, http.MethodPut, draftPath(d.Id), body), http.StatusBadRequest, "bad_request")
	}
	if got := decode[api.TemplateDraft](t, send(t, s, y.admin, http.MethodGet, draftPath(d.Id), ""), http.StatusOK); !reflect.DeepEqual(got, d) {
		t.Errorf("draft = %+v, want it unchanged", got)
	}

	for _, tt := range []struct {
		body, code string
		status     int
	}{
		{fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"pre_trip"}`, y.kind.Id), "draft_exists", http.StatusConflict},
		{fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"pre_shift"}`, y.kind.Id), "inspection_type_not_used", http.StatusConflict},
		{fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"weekly"}`, y.kind.Id), "bad_request", http.StatusBadRequest},
		{fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"pre_trip"}`, unknown), "bad_request", http.StatusBadRequest},
		{fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"post_trip","from_version_id":%q}`, y.kind.Id, unknown), "bad_request", http.StatusBadRequest},
		{fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"post_trip","from_version_id":%q}`, y.kind.Id, busVersion.Id), "bad_request", http.StatusBadRequest},
	} {
		wantProblem(t, send(t, s, y.admin, http.MethodPost, draftsPath, tt.body), tt.status, tt.code)
	}
	for _, path := range []string{draftsPath, versionsPath} {
		wantProblem(t, send(t, s, y.admin, http.MethodGet, path+"?inspection_type=weekly", ""), http.StatusBadRequest, "bad_request")
	}
}

func TestPublishedVersionsNeverChange(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	d := y.save(y.draft(y.kind, "pre_trip", nil), zones(newZone("Front", newComponent("Truck", allItems...))))
	first := y.publish(d)
	if first.Number != 1 || first.RuleSet != api.RuleSetFmcsa396 || !reflect.DeepEqual(first.Zones, d.Zones) {
		t.Errorf("published %+v, want version 1 of %+v", first, d)
	}

	// The draft is gone, so nothing can be saved or published through it.
	wantProblem(t, send(t, s, y.admin, http.MethodPut, draftPath(d.Id), asJSON(t, edited(t, d))), http.StatusNotFound, "not_found")
	wantProblem(t, send(t, s, y.admin, http.MethodPost, draftPath(d.Id)+"/publish", `{"revision":2}`), http.StatusNotFound, "not_found")
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodPost, http.MethodDelete} {
		wantProblem(t, send(t, s, y.admin, method, versionPath(first.Id), `{}`), http.StatusMethodNotAllowed, "method_not_allowed")
	}

	// Changes to a copy, or to the vehicle type, stay out of it.
	next := y.draft(y.kind, "pre_trip", &first.Id)
	c := edited(t, next)
	c.Zones[0].Name = "Nose"
	second := y.publish(y.save(next, c))
	if second.Number != 2 || second.Zones[0].Name != "Nose" {
		t.Errorf("published %+v, want version 2 with the new name", second)
	}
	decode[api.VehicleType](t, send(t, s, y.admin, http.MethodPatch, typesPath+"/"+y.kind.Id.String(), `{"rule_set":"none"}`), http.StatusOK)

	for _, statement := range []string{
		`UPDATE template_versions SET content = '{"zones":[]}'`,
		`INSERT INTO template_versions SELECT * FROM template_versions ON CONFLICT (id) DO UPDATE SET content = '{"zones":[]}'`,
		"DELETE FROM template_versions", "TRUNCATE template_versions",
		"UPDATE zones SET type_id = id", "DELETE FROM zones", "TRUNCATE zones",
		"UPDATE components SET type_id = id", "DELETE FROM components", "TRUNCATE components",
	} {
		if _, err := s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
			t.Errorf("%s: %v, want permission denied", statement, err)
		}
	}
	for _, want := range []api.TemplateVersion{first, second} {
		if got := y.version(want.Id); !reflect.DeepEqual(got, want) {
			t.Errorf("version %d = %+v, want %+v", want.Number, got, want)
		}
	}
}

func TestZonesAndComponentsKeepTheirIDs(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	first := y.publish(y.save(y.draft(y.kind, "pre_trip", nil), zones(
		newZone("Front", newComponent("Lights"), newComponent("Wipers")),
		newZone("Rear", newComponent("Doors")),
	)), allItems...)
	front, rear := first.Zones[0], first.Zones[1]
	lights, wipers := front.Components[0], front.Components[1]

	// Reorder the zones, rename one, move a component to the other, and add one.
	d := y.draft(y.kind, "pre_trip", &first.Id)
	if !reflect.DeepEqual(d.Zones, first.Zones) {
		t.Fatalf("copied %+v, want %+v", d.Zones, first.Zones)
	}
	c := edited(t, d)
	frontIn, rearIn := c.Zones[0], c.Zones[1]
	frontIn.Name = "Nose"
	rearIn.Components = []api.TemplateComponentInput{frontIn.Components[1], newComponent("Bumper")}
	frontIn.Components = frontIn.Components[:1]
	second := y.publish(y.save(d, zones(rearIn, frontIn)), allItems...)
	ids := func(v []api.TemplateZone) (out []string) {
		for _, z := range v {
			out = append(out, z.Name+" "+z.Id.String())
			for _, component := range z.Components {
				out = append(out, component.Name+" "+component.Id.String())
			}
		}
		return out
	}
	bumper := second.Zones[0].Components[1].Id
	want := []string{
		"Rear " + rear.Id.String(), "Wipers " + wipers.Id.String(), "Bumper " + bumper.String(),
		"Nose " + front.Id.String(), "Lights " + lights.Id.String(),
	}
	if got := ids(second.Zones); !slices.Equal(got, want) {
		t.Errorf("second version has %v, want %v", got, want)
	}
	if slices.Contains([]uuid.UUID{lights.Id, wipers.Id, rear.Components[0].Id}, bumper) {
		t.Error("the new component took the ID of another one")
	}

	// A component that was left out can come back, and another inspection type can share them.
	post := y.draft(y.kind, "post_trip", &first.Id)
	if got, want := ids(post.Zones), ids(first.Zones); !slices.Equal(got, want) {
		t.Errorf("post-trip has %v, want %v", got, want)
	}
	if v := y.publish(post, allItems...); v.Number != 1 || v.InspectionType != api.InspectionTypePostTrip {
		t.Errorf("published %+v, want post-trip version 1", v)
	}
	third := y.draft(y.kind, "pre_trip", &second.Id)
	c = edited(t, third)
	doors := newComponent("Doors")
	doors.Id = &rear.Components[0].Id
	c.Zones[0].Components = append(c.Zones[0].Components, doors)
	if got := y.save(third, c).Zones[0].Components[2].Id; got != *doors.Id {
		t.Errorf("Doors came back as %s, want %s", got, *doors.Id)
	}
}

func TestTypeWithoutRulesHasNoFMCSACheck(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	c := zones(newZone("Front", newComponent("Horn", "horn")))
	c.NotApplicableItems = &[]api.NotApplicableItem{{Item: "wipers", Reason: "None"}}
	d := y.save(y.draft(y.kind, "pre_trip", nil), c)
	wantProblem(t, send(t, s, y.admin, http.MethodPost, draftPath(d.Id)+"/publish", `{"revision":2}`), http.StatusUnprocessableEntity, "items_uncovered")

	decode[api.VehicleType](t, send(t, s, y.admin, http.MethodPatch, typesPath+"/"+y.kind.Id.String(), `{"rule_set":"none"}`), http.StatusOK)
	rec := send(t, s, y.admin, http.MethodGet, draftPath(d.Id)+"/coverage", "")
	if got := strings.TrimSpace(rec.Body.String()); got != `{"checked":false,"uncovered_items":[]}` {
		t.Errorf("coverage = %s, want none", got)
	}
	rec = send(t, s, y.admin, http.MethodPost, draftPath(d.Id)+"/publish", `{"revision":2,"confirmed_uncovered_items":["tires"]}`)
	v := decode[api.TemplateVersion](t, rec, http.StatusCreated)
	if v.RuleSet != api.RuleSetNone {
		t.Errorf("rule set = %s, want none", v.RuleSet)
	}
	var logged string
	if err := s.Pool.QueryRow(t.Context(), "SELECT after::text FROM audit_entries WHERE target_id = $1", v.Id).Scan(&logged); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{rec.Body.String(), send(t, s, y.admin, http.MethodGet, versionPath(v.Id), "").Body.String(), logged} {
		for _, word := range []string{"fmcsa", "not_applicable_items", "uncovered"} {
			if strings.Contains(strings.ToLower(text), word) {
				t.Errorf("%s mentions %q", text, word)
			}
		}
	}
}

func TestUncoveredItemsNeedConfirmation(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	d := y.draft(y.kind, "post_trip", nil)
	wantProblem(t, send(t, s, y.admin, http.MethodPost, draftPath(d.Id)+"/publish", `{"revision":1}`), http.StatusConflict, "draft_incomplete")
	d = y.save(d, zones(newZone("Front", newComponent("Horn")), newZone("Rear")))
	wantProblem(t, send(t, s, y.admin, http.MethodPost, draftPath(d.Id)+"/publish", `{"revision":2}`), http.StatusConflict, "draft_incomplete")

	c := zones(newZone("Front", newComponent("Truck", allItems[:8]...)))
	c.NotApplicableItems = &[]api.NotApplicableItem{{Item: "coupling_devices", Reason: "Tows nothing"}}
	d = y.save(d, c)
	missing := []api.FmcsaItem{"wheels_rims", "emergency_equipment"}
	want := api.TemplateCoverage{Checked: true, UncoveredItems: missing}
	if got := decode[api.TemplateCoverage](t, send(t, s, y.admin, http.MethodGet, draftPath(d.Id)+"/coverage", ""), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("coverage = %+v, want %+v", got, want)
	}
	for _, body := range []string{`{"revision":3}`, `{"revision":3,"confirmed_uncovered_items":["wheels_rims"]}`} {
		rec := send(t, s, y.admin, http.MethodPost, draftPath(d.Id)+"/publish", body)
		wantProblem(t, rec, http.StatusUnprocessableEntity, "items_uncovered")
		if got := decode[api.TemplateCoverageProblem](t, rec, http.StatusUnprocessableEntity).UncoveredItems; !slices.Equal(got, missing) {
			t.Errorf("uncovered = %v, want %v", got, missing)
		}
	}
	v := y.publish(d, missing...)

	rows, _ := s.Pool.Query(t.Context(), `
		SELECT action || ' ' || target_id || ' ' || coalesce(before::text, '-') || ' ' || coalesce(after::text, '-')
		FROM audit_entries WHERE target_kind LIKE 'template%' AND actor_id = $1 ORDER BY id`, y.admin.UserID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	// Refused attempts are not in the log.
	wantLog := []string{
		fmt.Sprintf(`template_draft.created %s - {"from_version_id": null, "inspection_type": "post_trip", "vehicle_type_id": %q}`, d.Id, y.kind.Id),
		fmt.Sprintf(`template_draft.updated %s {"revision": 1} {"revision": 2}`, d.Id),
		fmt.Sprintf(`template_draft.updated %s {"revision": 2} {"revision": 3}`, d.Id),
		fmt.Sprintf(`template_version.published %s - {"number": 1, "draft_id": %q, "rule_set": "fmcsa_396", "inspection_type": "post_trip", "vehicle_type_id": %q, "confirmed_uncovered_items": ["wheels_rims", "emergency_equipment"]}`, v.Id, d.Id, y.kind.Id),
	}
	if !slices.Equal(got, wantLog) {
		t.Errorf("entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(wantLog, "\n"))
	}
}

func TestDraftIsNotOverwritten(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	opened := y.draft(y.kind, "pre_trip", nil)
	saved := y.save(opened, zones(newZone("Front", newComponent("Horn"))))

	// Someone else still has the first revision open.
	late := zones(newZone("Rear", newComponent("Doors")))
	late.Revision = opened.Revision
	wantProblem(t, send(t, s, y.admin, http.MethodPut, draftPath(opened.Id), asJSON(t, late)), http.StatusConflict, "draft_changed")
	wantProblem(t, send(t, s, y.admin, http.MethodPost, draftPath(opened.Id)+"/publish", `{"revision":1}`), http.StatusConflict, "draft_changed")
	if got := decode[api.TemplateDraft](t, send(t, s, y.admin, http.MethodGet, draftPath(opened.Id), ""), http.StatusOK); !reflect.DeepEqual(got, saved) {
		t.Errorf("draft = %+v, want %+v", got, saved)
	}

	// Of several people who save at the same moment, one succeeds.
	late.Revision = saved.Revision
	body := asJSON(t, late)
	statuses := make(chan int, 5)
	for range cap(statuses) {
		go func() { statuses <- send(t, s, y.admin, http.MethodPut, draftPath(opened.Id), body).Code }()
	}
	count := map[int]int{}
	for range cap(statuses) {
		count[<-statuses]++
	}
	if !reflect.DeepEqual(count, map[int]int{http.StatusOK: 1, http.StatusConflict: 4}) {
		t.Errorf("statuses = %v, want one 200 and four 409", count)
	}
}

func TestPublishingAnUnusedInspectionType(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	d := y.save(y.draft(y.kind, "post_trip", nil), zones(newZone("Front", newComponent("Truck", allItems...))))
	path := typesPath + "/" + y.kind.Id.String()
	decode[api.VehicleType](t, send(t, s, y.admin, http.MethodPatch, path, `{"inspection_types":["pre_trip"]}`), http.StatusOK)
	wantProblem(t, send(t, s, y.admin, http.MethodPost, draftPath(d.Id)+"/publish", `{"revision":2}`), http.StatusConflict, "inspection_type_not_used")
	decode[api.VehicleType](t, send(t, s, y.admin, http.MethodPatch, path, `{"inspection_types":["post_trip"]}`), http.StatusOK)
	y.publish(d)
}

func TestTemplateLists(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	bus := addType(t, s, y.admin, "Bus")
	var versions []api.TemplateVersionSummary
	var drafts []api.TemplateDraftSummary
	for _, kind := range []api.VehicleType{y.kind, bus} {
		for _, inspection := range []api.InspectionType{"pre_trip", "post_trip"} {
			v := y.publish(y.save(y.draft(kind, inspection, nil), zones(newZone("Front", newComponent("Horn")))), allItems...)
			versions = append(versions, api.TemplateVersionSummary{
				Id: v.Id, VehicleTypeId: kind.Id, InspectionType: inspection, Number: 1, RuleSet: v.RuleSet, PublishedAt: v.PublishedAt,
			})
			d := y.draft(kind, inspection, &v.Id)
			drafts = append(drafts, api.TemplateDraftSummary{
				Id: d.Id, VehicleTypeId: kind.Id, InspectionType: inspection, Revision: 1, UpdatedAt: d.UpdatedAt,
			})
		}
	}
	for _, tt := range []struct {
		query string
		want  []int
	}{
		{"", []int{0, 1, 2, 3}},
		{"?vehicle_type_id=" + bus.Id.String(), []int{2, 3}},
		{"?inspection_type=pre_trip", []int{0, 2}},
		{"?inspection_type=post_trip&vehicle_type_id=" + y.kind.Id.String(), []int{1}},
		{"?limit=1&cursor=", []int{2}},
	} {
		wantDrafts, wantVersions := []api.TemplateDraftSummary{}, []api.TemplateVersionSummary{}
		for _, i := range tt.want {
			wantDrafts, wantVersions = append(wantDrafts, drafts[i]), append(wantVersions, versions[i])
		}
		draftQuery, versionQuery := tt.query, tt.query
		paged := strings.HasSuffix(tt.query, "cursor=")
		if paged {
			draftQuery, versionQuery = tt.query+drafts[1].Id.String(), tt.query+versions[1].Id.String()
		}
		gotDrafts := decode[api.TemplateDraftList](t, send(t, s, y.admin, http.MethodGet, draftsPath+draftQuery, ""), http.StatusOK)
		if !reflect.DeepEqual(gotDrafts.Items, wantDrafts) || (gotDrafts.NextCursor != nil) != paged {
			t.Errorf("drafts%s = %+v, want %+v", tt.query, gotDrafts, wantDrafts)
		}
		gotVersions := decode[api.TemplateVersionList](t, send(t, s, y.admin, http.MethodGet, versionsPath+versionQuery, ""), http.StatusOK)
		if !reflect.DeepEqual(gotVersions.Items, wantVersions) || (gotVersions.NextCursor != nil) != paged {
			t.Errorf("versions%s = %+v, want %+v", tt.query, gotVersions, wantVersions)
		}
	}
}

// templateRequests returns a valid request for every operation on one template.
func templateRequests(d api.TemplateDraft) (reads, writes [][3]string) {
	return [][3]string{
		{http.MethodGet, draftPath(d.Id), ""},
		{http.MethodGet, draftPath(d.Id) + "/coverage", ""},
	}, [][3]string{
		{http.MethodPut, draftPath(d.Id), fmt.Sprintf(`{"revision":%d,"zones":[]}`, d.Revision)},
		{http.MethodPost, draftPath(d.Id) + "/publish", fmt.Sprintf(`{"revision":%d}`, d.Revision)},
	}
}

func TestTemplateAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	v := y.publish(y.save(y.draft(y.kind, "pre_trip", nil), zones(newZone("Front", newComponent("Truck", allItems...)))))
	reads, writes := templateRequests(y.draft(y.kind, "pre_trip", &v.Id))
	closed := slices.Concat(reads, writes, [][3]string{
		{http.MethodGet, draftsPath, ""},
		{http.MethodPost, draftsPath, fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"post_trip"}`, y.kind.Id)},
	})
	for _, role := range []api.Role{api.RoleManager, api.RoleMechanic, api.RoleDriver} {
		actor := access.Actor{OrgID: y.admin.OrgID, UserID: y.admin.UserID, Roles: []api.Role{role}}
		for _, path := range []string{versionsPath, versionPath(v.Id)} {
			if rec := send(t, s, actor, http.MethodGet, path, ""); rec.Code != http.StatusOK {
				t.Errorf("%s: GET %s = %d, want 200", role, path, rec.Code)
			}
		}
		for _, r := range closed {
			wantProblem(t, send(t, s, actor, r[0], r[1], r[2]), http.StatusForbidden, "forbidden")
		}
	}
}

func TestTemplatesOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newYard(t, s, newFleet(t, s)), newYard(t, s, newOtherFleet(t, s))
	v := dana.publish(dana.save(dana.draft(dana.kind, "pre_trip", nil), zones(newZone("Front", newComponent("Truck", allItems...)))))
	d := dana.draft(dana.kind, "pre_trip", &v.Id)

	reads, writes := templateRequests(d)
	for _, r := range slices.Concat(reads, writes, [][3]string{{http.MethodGet, versionPath(v.Id), ""}}) {
		wantProblem(t, send(t, s, olga.admin, r[0], r[1], r[2]), http.StatusNotFound, "not_found")
	}
	for _, path := range []string{draftsPath, versionsPath, versionsPath + "?vehicle_type_id=" + dana.kind.Id.String()} {
		if got := decode[struct{ Items []any }](t, send(t, s, olga.admin, http.MethodGet, path, ""), http.StatusOK); len(got.Items) != 0 {
			t.Errorf("Olga sees %v at %s", got.Items, path)
		}
	}

	// She cannot use Dana's vehicle type, version, zones or components.
	for _, body := range []string{
		fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"post_trip"}`, dana.kind.Id),
		fmt.Sprintf(`{"vehicle_type_id":%q,"inspection_type":"post_trip","from_version_id":%q}`, olga.kind.Id, v.Id),
	} {
		wantProblem(t, send(t, s, olga.admin, http.MethodPost, draftsPath, body), http.StatusBadRequest, "bad_request")
	}
	hers := olga.draft(olga.kind, "pre_trip", nil)
	wantProblem(t, send(t, s, olga.admin, http.MethodPut, draftPath(hers.Id), asJSON(t, edited(t, d))), http.StatusBadRequest, "bad_request")

	if got := decode[api.TemplateDraft](t, send(t, s, dana.admin, http.MethodGet, draftPath(d.Id), ""), http.StatusOK); !reflect.DeepEqual(got, d) {
		t.Errorf("Dana's draft = %+v, want %+v", got, d)
	}
}
