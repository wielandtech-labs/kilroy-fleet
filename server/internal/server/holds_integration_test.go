// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

func holdsPath(v api.Vehicle) string { return vehiclePath(v.Id) + "/holds" }

func releasePath(v api.Vehicle, id uuid.UUID) string {
	return holdsPath(v) + "/" + id.String() + "/release"
}

func (g garage) hold(v api.Vehicle, reason string) *httptest.ResponseRecorder {
	g.Helper()
	return send(g.T, g.s, g.manager, http.MethodPost, holdsPath(v), fmt.Sprintf(`{"reason":%q}`, reason))
}

func (g garage) release(v api.Vehicle, id uuid.UUID) *httptest.ResponseRecorder {
	g.Helper()
	return send(g.T, g.s, g.manager, http.MethodPost, releasePath(v, id), `{"reason":"Inspected"}`)
}

func (g garage) vehicle(actor access.Actor, id uuid.UUID) api.Vehicle {
	g.Helper()
	return decode[api.Vehicle](g.T, send(g.T, g.s, actor, http.MethodGet, vehiclePath(id), ""), http.StatusOK)
}

// wantStatus makes sure that every place that shows the truck's status gives the same one, with
// the same reasons.
func (g garage) wantStatus(p *phone, what string, status api.VehicleStatus, held bool, pending ...uuid.UUID) {
	g.Helper()
	p.sync()
	onPhone, ok := p.records[g.truck.Id].(api.SyncVehicle)
	if !ok {
		g.Fatalf("%s: the phone does not have the truck", what)
	}
	ids := each(onPhone.PendingDefects, func(d api.SyncDefect) uuid.UUID { return d.Id })
	if !slices.Equal(ids, pending) {
		g.Errorf("%s: the phone has the defects %v, want %v", what, ids, pending)
	}
	i := slices.IndexFunc(g.vehicles(), func(v api.Vehicle) bool { return v.Id == g.truck.Id })
	single := g.vehicle(g.driver, g.truck.Id)
	for place, v := range map[string]api.Vehicle{"list": g.vehicles()[i], "vehicle": single} {
		if v.VehicleStatus != status || (v.Hold != nil) != held {
			g.Errorf("%s: the %s says %s, hold %+v; want %s, held %t", what, place, v.VehicleStatus, v.Hold, status, held)
		}
	}
	if onPhone.VehicleStatus != single.VehicleStatus || !reflect.DeepEqual(onPhone.Hold, single.Hold) {
		g.Errorf("%s: the phone says %s, hold %+v; want the same as the server", what, onPhone.VehicleStatus, onPhone.Hold)
	}
}

func TestVehicleStatus(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	p := g.phone()
	other := g.add("T-2", "")
	if g.truck.VehicleStatus != "ok" || other.Hold != nil {
		t.Errorf("new vehicles are %+v and %+v", g.truck, other)
	}
	g.wantStatus(p, "new", "ok", false)
	g.report(other, "safety")
	g.wantStatus(p, "a defect of another vehicle", "ok", false)

	minor := g.report(g.truck, "minor").Id
	g.wantStatus(p, "minor defect", "open_defects", false, minor)
	sub, reported := g.broken("Left low beam is out")
	g.submit(sub)
	safety := reported.Id
	g.wantStatus(p, "safety defect", "do_not_operate", false, safety, minor)
	got := p.records[g.truck.Id].(api.SyncVehicle).PendingDefects[0] //nolint:forcetypeassert // wantStatus checked it
	truck := g.version.Zones[0].Components[0]
	want := api.SyncDefect{
		Id: safety, ComponentId: &truck.Id, ZoneName: text("Front"), ComponentName: text("Truck"),
		Status: "open", Severity: "safety", ReportedAt: sub.Record.Signature.SignedAt, Note: "Left low beam is out",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("the phone has %+v, want %+v", got, want)
	}

	for _, status := range []string{"in_progress", "waiting_parts"} {
		g.apply(g.mechanic, safety, "status", fmt.Sprintf(`,"status":%q`, status))
		g.wantStatus(p, status, "do_not_operate", false, safety, minor)
	}
	g.apply(g.manager, safety, "severity", `,"severity":"minor","reason":"Daytime only"`)
	g.wantStatus(p, "lowered severity", "open_defects", false, safety, minor) // now the oldest first
	g.apply(g.mechanic, safety, "severity", `,"severity":"safety"`)
	g.wantStatus(p, "raised severity", "do_not_operate", false, safety, minor)
	g.apply(g.certifier(), safety, "certifications", repaired)
	g.wantStatus(p, "certified", "open_defects", false, minor)
	g.apply(g.mechanic, safety, "status", `,"status":"open","reason":"It is out again"`)
	g.wantStatus(p, "reopened", "do_not_operate", false, safety, minor)
	g.apply(g.certifier(), safety, "certifications", repaired)
	g.force(safety, "closed")
	g.apply(g.certifier(), minor, "certifications", repaired)
	g.wantStatus(p, "all certified", "ok", false)
}

func TestHoldsAndDefectsAreSeparate(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	p := g.phone()
	hold := decode[api.VehicleHold](t, g.hold(g.truck, " Insurance claim "), http.StatusCreated)
	want := api.VehicleHold{Id: hold.Id, Reason: "Insurance claim", PlacedBy: g.manager.UserID, PlacedAt: g.clock.Now()}
	if !reflect.DeepEqual(hold, want) {
		t.Errorf("placed %+v, want %+v", hold, want)
	}
	if got := g.vehicle(g.driver, g.truck.Id).Hold; !reflect.DeepEqual(got, &want) {
		t.Errorf("a driver sees %+v, want %+v", got, want)
	}
	g.wantStatus(p, "held", "do_not_operate", true)

	defect := g.report(g.truck, "safety").Id
	g.apply(g.certifier(), defect, "certifications", repaired)
	g.wantStatus(p, "certifying does not release the hold", "do_not_operate", true)

	g.apply(g.mechanic, defect, "status", `,"status":"open","reason":"Still broken"`)
	released := decode[api.VehicleHold](t, g.release(g.truck, hold.Id), http.StatusOK)
	now := g.clock.Now()
	want.ReleasedBy, want.ReleasedAt, want.ReleaseReason = &g.manager.UserID, &now, text("Inspected")
	if !reflect.DeepEqual(released, want) {
		t.Errorf("released %+v, want %+v", released, want)
	}
	g.wantStatus(p, "releasing does not clear the defect", "do_not_operate", false, defect)
	if got := g.read(defect).Defect; got.Status != "open" || got.Severity != "safety" {
		t.Errorf("the defect is now %+v", got)
	}

	g.apply(g.certifier(), defect, "certifications", repaired)
	g.wantStatus(p, "neither is left", "ok", false)
}

func TestHeldVehicleCanBeInspected(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	p := g.phone()
	decode[api.VehicleHold](t, g.hold(g.truck, "Insurance claim"), http.StatusCreated)
	g.submit(g.finished())
	sub, d := g.broken("Cracked")
	g.submit(sub)
	g.wantStatus(p, "inspected", "do_not_operate", true, d.Id)

	// An inspection that is refused does not change the status either.
	other := g.add("T-2", "")
	refused, _ := g.broken("Cracked")
	refused.Record.VehicleId, refused.Record.Signature.Id = other.Id, sub.Record.Signature.Id
	wantProblem(t, g.put(g.driver, refused), http.StatusConflict, "id_in_use")
	if got := g.vehicle(g.driver, other.Id); got.VehicleStatus != "ok" {
		t.Errorf("status %s after a refused inspection, want ok", got.VehicleStatus)
	}
}

func TestHoldHistory(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	first := decode[api.VehicleHold](t, g.hold(g.truck, "First"), http.StatusCreated)
	wantProblem(t, g.hold(g.truck, "Again"), http.StatusConflict, "already_held")
	wantProblem(t, g.release(g.add("T-2", ""), first.Id), http.StatusNotFound, "not_found")
	for _, reason := range []string{"", "  "} {
		wantProblem(t, g.hold(g.truck, reason), http.StatusBadRequest, "bad_request")
		wantProblem(t, send(t, s, g.manager, http.MethodPost, releasePath(g.truck, first.Id), fmt.Sprintf(`{"reason":%q}`, reason)), http.StatusBadRequest, "bad_request")
	}
	first = decode[api.VehicleHold](t, g.release(g.truck, first.Id), http.StatusOK)
	wantProblem(t, g.release(g.truck, first.Id), http.StatusConflict, "hold_released")

	// Retiring a vehicle does not end its hold.
	second := decode[api.VehicleHold](t, g.hold(g.truck, "Second"), http.StatusCreated)
	g.change(g.truck, `{"status":"retired"}`)
	if got := g.vehicle(g.mechanic, g.truck.Id); got.VehicleStatus != "do_not_operate" {
		t.Errorf("a retired vehicle with a hold is %s", got.VehicleStatus)
	}
	second = decode[api.VehicleHold](t, g.release(g.truck, second.Id), http.StatusOK)
	wantProblem(t, g.hold(g.truck, "Third"), http.StatusConflict, "vehicle_retired")

	read := func(query string) api.VehicleHoldList {
		return decode[api.VehicleHoldList](t, send(t, s, g.mechanic, http.MethodGet, holdsPath(g.truck)+query, ""), http.StatusOK)
	}
	if got := read("").Items; !reflect.DeepEqual(got, []api.VehicleHold{second, first}) {
		t.Errorf("holds %+v, want the second and then the first", got)
	}
	page := read("?limit=1")
	if page.NextCursor == nil || !reflect.DeepEqual(page.Items, []api.VehicleHold{second}) {
		t.Fatalf("first page %+v", page)
	}
	if got := read("?limit=1&cursor=" + *page.NextCursor); got.NextCursor != nil || !reflect.DeepEqual(got.Items, []api.VehicleHold{first}) {
		t.Errorf("second page %+v", got)
	}

	for action, reason := range map[string]string{"vehicle.held": "First", "vehicle.hold_released": "Inspected"} {
		where := fmt.Sprintf(`audit_entries WHERE action = '%s' AND target_id = '%s' AND actor_id = '%s' AND after->>'reason' = '%s' AND after->>'hold_id' = '%s'`,
			action, g.truck.Id, g.manager.UserID, reason, first.Id)
		if got := g.count(where); got != 1 {
			t.Errorf("%d audit entries for %s, want 1", got, action)
		}
	}
	for _, statement := range []string{"DELETE FROM vehicle_holds", "TRUNCATE vehicle_holds", "UPDATE vehicle_holds SET reason = 'x'"} {
		if _, err := s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
			t.Errorf("%s: %v, want permission denied", statement, err)
		}
	}
}

func TestImportKeepsTheHold(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	decode[api.VehicleHold](t, g.hold(g.truck, "Insurance claim"), http.StatusCreated)
	file := send(t, s, g.admin, http.MethodGet, exportPath, "").Body.String()
	if got := decode[api.VehicleImport](t, g.importCSV("", file), http.StatusOK); got.Unchanged != 1 || got.Updated != 0 {
		t.Errorf("import %+v, want nothing changed", got)
	}
	if got := g.change(g.truck, `{"plate":"ABC 123"}`); got.VehicleStatus != "do_not_operate" || got.Hold == nil {
		t.Errorf("after an edit: %+v, want the hold", got)
	}
}

func TestHoldAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	hold := decode[api.VehicleHold](t, g.hold(g.truck, "Insurance claim"), http.StatusCreated)
	calls := [][3]string{
		{http.MethodPost, holdsPath(g.truck), `{"reason":"X"}`},
		{http.MethodPost, releasePath(g.truck, hold.Id), `{"reason":"X"}`},
		{http.MethodGet, holdsPath(g.truck), ""},
	}
	for _, c := range calls {
		wantProblem(t, send(t, s, g.driver, c[0], c[1], c[2]), http.StatusForbidden, "forbidden")
	}
	for _, c := range calls[:2] {
		wantProblem(t, send(t, s, g.mechanic, c[0], c[1], c[2]), http.StatusForbidden, "forbidden")
	}

	olga := newGarage(t, s, newOtherFleet(t, s))
	for _, c := range calls {
		wantProblem(t, send(t, s, olga.admin, c[0], c[1], c[2]), http.StatusNotFound, "not_found")
	}
	wantProblem(t, olga.release(olga.truck, hold.Id), http.StatusNotFound, "not_found")
	if got := g.vehicle(g.driver, g.truck.Id); got.Hold == nil || got.Hold.Id != hold.Id {
		t.Errorf("Dana's truck has the hold %+v, want hers", got.Hold)
	}
	if got := olga.vehicle(olga.driver, olga.truck.Id); got.VehicleStatus != "ok" {
		t.Errorf("Olga's truck is %s, want ok", got.VehicleStatus)
	}
}
