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

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

const (
	sitesPath    = "/api/v1/sites"
	typesPath    = "/api/v1/vehicle-types"
	vehiclesPath = "/api/v1/vehicles"
	importPath   = vehiclesPath + "/import"
	exportPath   = vehiclesPath + "/export"

	csvHeaders = "unit_number,type,site,vin,serial_number,plate,meter_unit\n"
)

func addSite(t *testing.T, s *Server, actor access.Actor, name string) api.Site {
	t.Helper()
	body := fmt.Sprintf(`{"name":%q,"time_zone":"America/Chicago"}`, name)
	return decode[api.Site](t, send(t, s, actor, http.MethodPost, sitesPath, body), http.StatusCreated)
}

func addType(t *testing.T, s *Server, actor access.Actor, name string) api.VehicleType {
	t.Helper()
	body := fmt.Sprintf(`{"name":%q,"inspection_types":["pre_trip","post_trip"],"rule_set":"fmcsa_396"}`, name)
	return decode[api.VehicleType](t, send(t, s, actor, http.MethodPost, typesPath, body), http.StatusCreated)
}

// yard is an org with one site named North and one vehicle type named Tractor.
type yard struct {
	*testing.T
	s     *Server
	admin access.Actor
	site  api.Site
	kind  api.VehicleType
}

func newYard(t *testing.T, s *Server, admin access.Actor) yard {
	t.Helper()
	return yard{t, s, admin, addSite(t, s, admin, "North"), addType(t, s, admin, "Tractor")}
}

// body describes a vehicle with a serial number. More fields can follow.
func (y yard) body(unit, more string) string {
	return fmt.Sprintf(`{"unit_number":%q,"type_id":%q,"site_id":%q,"meter_unit":"mi","serial_number":"SN-1"%s}`, unit, y.kind.Id, y.site.Id, more)
}

func (y yard) add(unit, more string) api.Vehicle {
	y.Helper()
	return decode[api.Vehicle](y.T, send(y.T, y.s, y.admin, http.MethodPost, vehiclesPath, y.body(unit, more)), http.StatusCreated)
}

func (y yard) change(v api.Vehicle, body string) api.Vehicle {
	y.Helper()
	return decode[api.Vehicle](y.T, send(y.T, y.s, y.admin, http.MethodPatch, vehiclePath(v.Id), body), http.StatusOK)
}

func (y yard) vehicles() []api.Vehicle {
	y.Helper()
	return decode[api.VehicleList](y.T, send(y.T, y.s, y.admin, http.MethodGet, vehiclesPath+"?limit=200", ""), http.StatusOK).Items
}

func (y yard) importCSV(query, file string) *httptest.ResponseRecorder {
	y.Helper()
	return send(y.T, y.s, y.admin, http.MethodPost, importPath+query, file)
}

func vehiclePath(id uuid.UUID) string { return vehiclesPath + "/" + id.String() }

func text(value string) *string { return &value }

func TestSites(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	north := addSite(t, s, dana, " North ")
	want := api.Site{Id: north.Id, Name: "North", TimeZone: "America/Chicago", Status: api.SiteLifecycleActive}
	if north != want {
		t.Errorf("created %+v, want %+v", north, want)
	}
	south := addSite(t, s, dana, "South")
	path := sitesPath + "/" + north.Id.String()
	want.TimeZone = "Europe/Berlin"
	if got := decode[api.Site](t, send(t, s, dana, http.MethodPatch, path, `{"time_zone":"Europe/Berlin"}`), http.StatusOK); got != want {
		t.Errorf("updated to %+v, want %+v", got, want)
	}

	wantProblem(t, send(t, s, dana, http.MethodPost, sitesPath, `{"name":"NORTH","time_zone":"UTC"}`), http.StatusConflict, "name_taken")
	wantProblem(t, send(t, s, dana, http.MethodPatch, path, `{"name":"south"}`), http.StatusConflict, "name_taken")
	for _, body := range []string{`{}`, `{"name":"","time_zone":"UTC"}`, `{"name":"East","time_zone":"Mars/Base"}`, `{"name":"East"}`} {
		wantProblem(t, send(t, s, dana, http.MethodPost, sitesPath, body), http.StatusBadRequest, "bad_request")
	}

	first := decode[api.SiteList](t, send(t, s, dana, http.MethodGet, sitesPath+"?limit=1", ""), http.StatusOK)
	if !slices.Equal(first.Items, []api.Site{want}) || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := decode[api.SiteList](t, send(t, s, dana, http.MethodGet, sitesPath+"?limit=1&cursor="+*first.NextCursor, ""), http.StatusOK)
	if !slices.Equal(second.Items, []api.Site{south}) || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}
}

func TestRetiredSites(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	north, south := y.site, addSite(t, s, y.admin, "South")
	setSite := func(site api.Site, body string) *httptest.ResponseRecorder {
		return send(t, s, y.admin, http.MethodPatch, sitesPath+"/"+site.Id.String(), body)
	}
	const retire, reactivate = `{"status":"retired"}`, `{"status":"active"}`
	first, second, third := y.add("T-1", ""), y.add("T-2", ""), y.add("T-3", "")

	// Its active vehicles keep it, and the answer counts them.
	y.change(third, retire)
	for _, count := range []int{2, 1} {
		rec := setSite(north, retire)
		wantProblem(t, rec, http.StatusConflict, "site_in_use")
		if got := decode[api.SiteConflictProblem](t, rec, http.StatusConflict); got.ActiveVehicles == nil || *got.ActiveVehicles != count {
			t.Errorf("problem = %s, want %d vehicles", rec.Body, count)
		}
		y.change(first, retire)
	}
	y.change(second, fmt.Sprintf(`{"site_id":%q}`, south.Id))
	wantProblem(t, setSite(north, `{"status":"closed"}`), http.StatusBadRequest, "bad_request")
	want := north
	want.Status = api.SiteLifecycleRetired
	if got := decode[api.Site](t, setSite(north, retire), http.StatusOK); got != want {
		t.Errorf("retired %+v, want %+v", got, want)
	}

	// No vehicle can be put there.
	toNorth := fmt.Sprintf(`{"site_id":%q}`, north.Id)
	wantProblem(t, send(t, s, y.admin, http.MethodPost, vehiclesPath, y.body("T-4", "")), http.StatusConflict, "site_retired")
	wantProblem(t, send(t, s, y.admin, http.MethodPatch, vehiclePath(second.Id), toNorth), http.StatusConflict, "site_retired")
	wantProblem(t, send(t, s, y.admin, http.MethodPatch, vehiclePath(first.Id), reactivate), http.StatusConflict, "site_retired")
	file := csvHeaders + "T-2,Tractor,north,,SN-1,,mi\nT-4,Tractor,North,,SN-4,,mi\n"
	for _, query := range []string{"?dry_run=true", ""} {
		got := decode[api.VehicleImportProblem](t, y.importCSV(query, file), http.StatusUnprocessableEntity)
		wantErrors := []api.VehicleImportIssue{
			{Row: 2, Column: "site", Message: `the site "north" is retired; reactivate it first, or choose another one`},
			{Row: 3, Column: "site", Message: `the site "North" is retired; reactivate it first, or choose another one`},
		}
		if !slices.Equal(got.Errors, wantErrors) {
			t.Errorf("errors = %+v, want %+v", got.Errors, wantErrors)
		}
	}

	// A retired vehicle that is there can still be edited, but another cannot move there.
	if got := y.change(first, `{"plate":"NEW"}`); got.SiteId != north.Id {
		t.Errorf("the vehicle moved to %s", got.SiteId)
	}
	y.change(third, fmt.Sprintf(`{"site_id":%q}`, south.Id))
	wantProblem(t, send(t, s, y.admin, http.MethodPatch, vehiclePath(third.Id), toNorth), http.StatusConflict, "site_retired")

	// The list still has its name, which another site can take over.
	list := decode[api.SiteList](t, send(t, s, y.admin, http.MethodGet, sitesPath, ""), http.StatusOK)
	if !slices.Equal(list.Items, []api.Site{want, south}) {
		t.Errorf("sites = %+v, want the retired one too", list.Items)
	}
	next := addSite(t, s, y.admin, "NORTH")
	if got := decode[api.VehicleImport](t, y.importCSV("", file), http.StatusOK); got.Created != 1 || got.Updated != 1 {
		t.Errorf("import = %+v, want it to use the new site", got)
	}
	wantProblem(t, setSite(north, reactivate), http.StatusConflict, "name_taken")
	decode[api.Site](t, setSite(next, `{"name":"East"}`), http.StatusOK)
	if got := decode[api.Site](t, setSite(north, reactivate), http.StatusOK); got != north {
		t.Errorf("reactivated %+v, want %+v", got, north)
	}
	y.change(first, reactivate)
}

func TestRetiringASiteWhileAVehicleIsAdded(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	path := sitesPath + "/" + y.site.Id.String()
	added := make(chan int)
	go func() { added <- send(t, s, y.admin, http.MethodPost, vehiclesPath, y.body("T-1", "")).Code }()
	retired := send(t, s, y.admin, http.MethodPatch, path, `{"status":"retired"}`).Code
	if vehicle := <-added; (vehicle == http.StatusCreated) == (retired == http.StatusOK) {
		t.Errorf("adding = %d and retiring = %d, want exactly one to work", vehicle, retired)
	}
}

func TestVehicleTypes(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	got := decode[api.VehicleType](t, send(t, s, dana, http.MethodPost, typesPath, `{"name":"Tractor","inspection_types":["pre_trip","post_trip","pre_trip"],"rule_set":"fmcsa_396","can_tow":true}`), http.StatusCreated)
	want := api.VehicleType{
		Id: got.Id, Name: "Tractor", RuleSet: api.RuleSetFmcsa396, CanTow: true,
		InspectionTypes: []api.InspectionType{api.InspectionTypePostTrip, api.InspectionTypePreTrip},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("created %+v, want %+v", got, want)
	}
	path := typesPath + "/" + got.Id.String()
	want.Name, want.RuleSet, want.InspectionTypes = "Loader", api.RuleSetNone, []api.InspectionType{api.InspectionTypePreShift}
	got = decode[api.VehicleType](t, send(t, s, dana, http.MethodPatch, path, `{"name":"Loader","inspection_types":["pre_shift"],"rule_set":"none"}`), http.StatusOK)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("updated to %+v, want %+v", got, want)
	}
	// Each of the two changes on its own, and a type can be both.
	for _, tt := range []struct {
		body        string
		tows, towed bool
	}{{`{"can_be_towed":true}`, true, true}, {`{"can_tow":false}`, false, true}} {
		want.CanTow, want.CanBeTowed = tt.tows, tt.towed
		if got = decode[api.VehicleType](t, send(t, s, dana, http.MethodPatch, path, tt.body), http.StatusOK); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: updated to %+v, want %+v", tt.body, got, want)
		}
	}

	bus := addType(t, s, dana, "Bus")
	wantProblem(t, send(t, s, dana, http.MethodPatch, path, `{"name":"BUS"}`), http.StatusConflict, "name_taken")
	for _, body := range []string{`{"name":" "}`, `{"inspection_types":[]}`, `{"inspection_types":["weekly"]}`, `{"rule_set":"osha"}`} {
		wantProblem(t, send(t, s, dana, http.MethodPatch, path, body), http.StatusBadRequest, "bad_request")
	}
	page := decode[api.VehicleTypeList](t, send(t, s, dana, http.MethodGet, typesPath, ""), http.StatusOK)
	if !reflect.DeepEqual(page.Items, []api.VehicleType{want, bus}) || page.NextCursor != nil {
		t.Errorf("list = %+v", page)
	}
}

func TestMachineWithoutVINOrPlate(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	body := fmt.Sprintf(`{"unit_number":"EX-1","type_id":%q,"site_id":%q,"serial_number":"CAT0320","meter_unit":"h"}`, y.kind.Id, y.site.Id)
	got := decode[api.Vehicle](t, send(t, s, y.admin, http.MethodPost, vehiclesPath, body), http.StatusCreated)
	want := api.Vehicle{
		Id: got.Id, UnitNumber: "EX-1", TypeId: y.kind.Id, SiteId: y.site.Id, SerialNumber: text("CAT0320"),
		MeterUnit: api.MeterUnitH, Status: api.VehicleLifecycleActive, VehicleStatus: api.VehicleStatusOk, Warnings: []api.VehicleWarning{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("created %+v, want %+v", got, want)
	}
	read := decode[api.Vehicle](t, send(t, s, y.admin, http.MethodGet, vehiclePath(got.Id), ""), http.StatusOK)
	if !reflect.DeepEqual(read, want) {
		t.Errorf("read %+v, want %+v", read, want)
	}
}

func TestVINs(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	v := y.add("T-1", `,"vin":" 1m8gdm9axkp042788 ","plate":"ABC 123"`)
	if v.Vin == nil || *v.Vin != "1M8GDM9AXKP042788" || len(v.Warnings) != 0 {
		t.Errorf("created %+v, want the VIN in upper case and no warnings", v)
	}
	v = y.change(v, `{"vin":"1M8GDM9A1KP042788"}`)
	if !slices.Equal(v.Warnings, []api.VehicleWarning{api.VehicleWarningVinCheckDigit}) {
		t.Errorf("warnings = %v, want the check digit", v.Warnings)
	}
	for _, body := range []string{
		`{"vin":"1M8GDM9AXKP04278"}`,
		`{"vin":"1M8GDM9AXKPO42788"}`,
		`{"vin":"","serial_number":""}`,
		`{"unit_number":" "}`,
		`{"meter_unit":"furlong"}`,
		`{"status":"sold"}`,
		`{"site_id":"01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3"}`,
		`{"type_id":"01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3"}`,
	} {
		wantProblem(t, send(t, s, y.admin, http.MethodPatch, vehiclePath(v.Id), body), http.StatusBadRequest, "bad_request")
	}
	v = y.change(v, `{"vin":"","plate":""}`)
	if v.Vin != nil || v.Plate != nil || v.SerialNumber == nil {
		t.Errorf("updated to %+v, want no VIN or plate", v)
	}
}

func TestUnitNumbersAreUniqueAmongActiveVehicles(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	other := newYard(t, s, newOtherFleet(t, s))
	first := y.add("T-1", "")
	other.add("T-1", "")
	second := y.add("T-2", "")
	wantProblem(t, send(t, s, y.admin, http.MethodPost, vehiclesPath, y.body("t-1", "")), http.StatusConflict, "unit_number_taken")
	wantProblem(t, send(t, s, y.admin, http.MethodPatch, vehiclePath(second.Id), `{"unit_number":"T-1"}`), http.StatusConflict, "unit_number_taken")

	// Retiring one frees its number, until it comes back.
	y.change(first, `{"status":"retired"}`)
	y.change(second, `{"unit_number":"T-1"}`)
	wantProblem(t, send(t, s, y.admin, http.MethodPatch, vehiclePath(first.Id), `{"status":"active"}`), http.StatusConflict, "unit_number_taken")
	y.change(second, `{"status":"retired"}`)
	if got := y.change(first, `{"status":"active"}`); !reflect.DeepEqual(got, first) {
		t.Errorf("reactivated %+v, want %+v", got, first)
	}
}

// No inspections exist yet, so this shows that no vehicle at all can be deleted.
func TestVehiclesAreRetiredNotDeleted(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	v := y.change(y.add("T-1", ""), `{"status":"retired"}`)
	wantProblem(t, send(t, s, y.admin, http.MethodDelete, vehiclePath(v.Id), ""), http.StatusMethodNotAllowed, "method_not_allowed")
	for _, statement := range []string{"DELETE FROM vehicles", "TRUNCATE vehicles", "DELETE FROM vehicle_types", "DELETE FROM sites"} {
		_, err := s.Pool.Exec(t.Context(), statement)
		if !isPermissionDenied(err) {
			t.Errorf("%s: %v, want permission denied", statement, err)
		}
	}
	if got := y.vehicles(); len(got) != 1 || !reflect.DeepEqual(got[0], v) {
		t.Errorf("vehicles = %+v, want the retired one", got)
	}
}

func isPermissionDenied(err error) bool {
	pgErr, ok := err.(*pgconn.PgError) //nolint:errorlint // Exec returns it as it is
	return ok && pgErr.Code == "42501"
}

func TestFleetAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	v := y.add("T-1", "")
	for _, role := range []api.Role{api.RoleManager, api.RoleMechanic, api.RoleDriver} {
		actor := y.admin
		actor.Roles = []api.Role{role}
		for _, path := range []string{sitesPath, typesPath, vehiclesPath, vehiclePath(v.Id), exportPath} {
			if rec := send(t, s, actor, http.MethodGet, path, ""); rec.Code != http.StatusOK {
				t.Errorf("%s: GET %s = %d, want 200", role, path, rec.Code)
			}
		}
		for _, write := range [][3]string{
			{http.MethodPost, sitesPath, `{"name":"East","time_zone":"UTC"}`},
			{http.MethodPatch, sitesPath + "/" + y.site.Id.String(), `{"name":"East"}`},
			{http.MethodPatch, sitesPath + "/" + y.site.Id.String(), `{"status":"retired"}`},
			{http.MethodPost, typesPath, `{"name":"Bus","inspection_types":["pre_trip"],"rule_set":"none"}`},
			{http.MethodPatch, typesPath + "/" + y.kind.Id.String(), `{"name":"Bus"}`},
			{http.MethodPost, vehiclesPath, y.body("T-2", "")},
			{http.MethodPatch, vehiclePath(v.Id), `{"status":"retired"}`},
			{http.MethodPost, importPath, csvHeaders + "T-2,Tractor,North,,1,,mi\n"},
			{http.MethodPost, importPath + "?dry_run=true", csvHeaders},
		} {
			wantProblem(t, send(t, s, actor, write[0], write[1], write[2]), http.StatusForbidden, "forbidden")
		}
	}
}

func TestFleetOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newYard(t, s, newFleet(t, s)), newOtherFleet(t, s)
	v := dana.add("T-1", "")
	wantProblem(t, send(t, s, olga, http.MethodPatch, sitesPath+"/"+dana.site.Id.String(), `{"status":"retired"}`), http.StatusNotFound, "not_found")
	for _, path := range []string{sitesPath + "/" + dana.site.Id.String(), typesPath + "/" + dana.kind.Id.String(), vehiclePath(v.Id)} {
		wantProblem(t, send(t, s, olga, http.MethodPatch, path, `{}`), http.StatusNotFound, "not_found")
	}
	wantProblem(t, send(t, s, olga, http.MethodGet, vehiclePath(v.Id), ""), http.StatusNotFound, "not_found")
	for _, path := range []string{sitesPath, typesPath, vehiclesPath} {
		if got := decode[struct{ Items []any }](t, send(t, s, olga, http.MethodGet, path, ""), http.StatusOK); len(got.Items) != 0 {
			t.Errorf("Olga sees %v at %s", got.Items, path)
		}
	}
	if got := send(t, s, olga, http.MethodGet, exportPath, "").Body.String(); got != "\ufeff"+csvHeaders {
		t.Errorf("Olga exports %q, want only the headers", got)
	}

	// She cannot use Dana's site or type, by ID or by name.
	wantProblem(t, send(t, s, olga, http.MethodPost, vehiclesPath, dana.body("T-1", "")), http.StatusBadRequest, "bad_request")
	rec := send(t, s, olga, http.MethodPost, importPath, csvHeaders+"T-1,Tractor,North,,SN-1,,km\n")
	if got := decode[api.VehicleImportProblem](t, rec, http.StatusUnprocessableEntity); len(got.Errors) != 2 {
		t.Errorf("errors = %+v, want an unknown type and site", got.Errors)
	}

	// Her import does not touch Dana's vehicle with the same unit number.
	newYard(t, s, olga)
	decode[api.VehicleImport](t, send(t, s, olga, http.MethodPost, importPath, csvHeaders+"T-1,Tractor,North,,SN-1,,km\n"), http.StatusOK)
	if got := dana.vehicles(); len(got) != 1 || !reflect.DeepEqual(got[0], v) {
		t.Errorf("Dana sees %+v, want only her own, unchanged", got)
	}
}

func TestImport(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	old := y.add("T-1", `,"plate":"OLD"`)
	file := csvHeaders +
		"t-1,tractor,NORTH,1M8GDM9AXKP042788,,NEW,MI\n" + // changes Dana's vehicle
		"T-2,Tractor,North,1M8GDM9A1KP042788,,,km\n" + // has a doubtful VIN
		"T-3,Tractor,North,,SN-3,,h\n"
	want := api.VehicleImport{DryRun: true, Created: 2, Updated: 1, Warnings: []api.VehicleImportIssue{
		{Row: 3, Column: "vin", Message: "the VIN does not match its check digit, so it may have a typing mistake"},
	}}
	if got := decode[api.VehicleImport](t, y.importCSV("?dry_run=true", file), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("dry run = %+v, want %+v", got, want)
	}
	if got := y.vehicles(); len(got) != 1 || !reflect.DeepEqual(got[0], old) {
		t.Fatalf("the dry run saved something: %+v", got)
	}

	want.DryRun = false
	if got := decode[api.VehicleImport](t, y.importCSV("", file), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("import = %+v, want %+v", got, want)
	}
	saved := y.vehicles()
	if len(saved) != 3 {
		t.Fatalf("vehicles = %+v, want 3", saved)
	}
	updated := api.Vehicle{
		Id: old.Id, UnitNumber: "t-1", TypeId: y.kind.Id, SiteId: y.site.Id, Vin: text("1M8GDM9AXKP042788"), Plate: text("NEW"),
		MeterUnit: api.MeterUnitMi, Status: api.VehicleLifecycleActive, VehicleStatus: api.VehicleStatusOk, Warnings: []api.VehicleWarning{},
	}
	if !reflect.DeepEqual(saved[0], updated) {
		t.Errorf("updated to %+v, want %+v", saved[0], updated)
	}

	// The same file again changes nothing.
	want.Created, want.Updated, want.Unchanged = 0, 0, 3
	if got := decode[api.VehicleImport](t, y.importCSV("", file), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("second import = %+v, want %+v", got, want)
	}
	if got := y.vehicles(); !reflect.DeepEqual(got, saved) {
		t.Errorf("after the second import = %+v, want %+v", got, saved)
	}

	// Nor does it bring back a second copy of a vehicle that was retired since.
	y.change(saved[2], `{"status":"retired"}`)
	problem := decode[api.VehicleImportProblem](t, y.importCSV("", file), http.StatusUnprocessableEntity)
	if len(problem.Errors) != 1 || problem.Errors[0].Row != 4 || problem.Errors[0].Column != "unit_number" {
		t.Errorf("errors = %+v, want one for the retired vehicle", problem.Errors)
	}
	// Another machine can take over its number.
	other := csvHeaders + "T-3,Tractor,North,,SN-4,,h\n"
	if got := decode[api.VehicleImport](t, y.importCSV("", other), http.StatusOK); got.Created != 1 {
		t.Errorf("import = %+v, want one new vehicle", got)
	}
}

func TestImportAtTheSameTime(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	created := make(chan int, 4)
	for range cap(created) {
		go func() {
			rec := y.importCSV("", csvHeaders+"T-1,Tractor,North,,SN-1,,mi\n")
			if rec.Code != http.StatusOK {
				t.Errorf("status = %d: %s", rec.Code, rec.Body)
			}
			created <- strings.Count(rec.Body.String(), `"created":1`)
		}()
	}
	total := 0
	for range cap(created) {
		total += <-created
	}
	if total != 1 || len(y.vehicles()) != 1 {
		t.Errorf("%d imports added the vehicle, want 1", total)
	}
}

func TestImportWithBadRowsSavesNothing(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	old := y.add("T-1", "")
	good := "T-1,Tractor,North,,SN-9,,mi\nT-2,Tractor,North,,SN-2,,mi\n"
	for _, tt := range []struct {
		row  string
		want []api.VehicleImportIssue
	}{
		{"T-3,Tractor,Nroth,,SN-3,,mi", []api.VehicleImportIssue{{Row: 4, Column: "site", Message: `there is no site named "Nroth"`}}},
		{"t-2,Tractor,North,,SN-3,,mi", []api.VehicleImportIssue{{Row: 4, Column: "unit_number", Message: "row 3 has the same unit number"}}},
		{",Trailer,North,123,,,miles", []api.VehicleImportIssue{
			{Row: 4, Column: "unit_number", Message: "the unit number must have 1 to 200 characters on one line"},
			{Row: 4, Column: "vin", Message: "a VIN has 17 letters and digits, without I, O and Q; use the serial number for anything else"},
			{Row: 4, Column: "meter_unit", Message: `"miles" is not a meter unit; use mi, km or h`},
			{Row: 4, Column: "type", Message: `there is no vehicle type named "Trailer"`},
		}},
		{"T-3,Tractor", []api.VehicleImportIssue{{Row: 4, Column: "site", Message: "the row ends before this column"}}},
	} {
		for _, query := range []string{"?dry_run=true", ""} {
			rec := y.importCSV(query, csvHeaders+good+tt.row+"\n")
			wantProblem(t, rec, http.StatusUnprocessableEntity, "import_rejected")
			if got := decode[api.VehicleImportProblem](t, rec, http.StatusUnprocessableEntity); !slices.Equal(got.Errors, tt.want) {
				t.Errorf("%q: errors = %+v, want %+v", tt.row, got.Errors, tt.want)
			}
		}
	}
	if got := y.vehicles(); len(got) != 1 || !reflect.DeepEqual(got[0], old) {
		t.Errorf("vehicles = %+v, want only the first, unchanged", got)
	}
	wantProblem(t, y.importCSV("", csvHeaders+strings.Repeat(" ", maxBody)), http.StatusRequestEntityTooLarge, "file_too_large")
}

func TestExportCanBeImportedAgain(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	y.site = addSite(t, s, y.admin, "=Peña, \"Yard\"")
	y.add("T-2", `,"vin":"1M8GDM9AXKP042788"`)
	y.add("=1+1", `,"plate":"@SUM(A1)"`)
	y.add("-7", `,"plate":"'=x"`)
	y.change(y.add("T-0", ""), `{"status":"retired"}`)

	rec := send(t, s, y.admin, http.MethodGet, exportPath, "")
	want := "\ufeff" + csvHeaders +
		`'-7,Tractor,"'=Peña, ""Yard""",,SN-1,''=x,mi` + "\n" +
		`'=1+1,Tractor,"'=Peña, ""Yard""",,SN-1,'@SUM(A1),mi` + "\n" +
		`T-2,Tractor,"'=Peña, ""Yard""",1M8GDM9AXKP042788,SN-1,,mi` + "\n"
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Fatalf("export = %d\n%s\nwant\n%s", rec.Code, rec.Body, want)
	}
	if got := rec.Header().Get("Content-Disposition"); got != `attachment; filename="vehicles.csv"` {
		t.Errorf("Content-Disposition = %q", got)
	}
	if got := decode[api.VehicleImport](t, y.importCSV("", want), http.StatusOK); got.Unchanged != 3 || got.Created+got.Updated != 0 {
		t.Errorf("importing the export = %+v, want 3 unchanged", got)
	}
}

func TestFleetChangesAreAudited(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	y := newYard(t, s, newFleet(t, s))
	v := y.add("T-1", "")
	for _, body := range []string{`{"plate":"NEW"}`, `{"plate":" NEW "}`, `{"status":"retired"}`, `{"status":"active"}`} {
		y.change(v, body)
	}
	decode[api.Site](t, send(t, s, y.admin, http.MethodPatch, sitesPath+"/"+y.site.Id.String(), `{"name":"South"}`), http.StatusOK)
	decode[api.VehicleType](t, send(t, s, y.admin, http.MethodPatch, typesPath+"/"+y.kind.Id.String(), `{"rule_set":"none"}`), http.StatusOK)
	file := csvHeaders + "T-1,Tractor,South,,SN-1,,mi\nT-2,Tractor,South,,SN-2,,mi\n"
	y.importCSV("?dry_run=true", file)
	y.importCSV("", file)
	y.importCSV("", file)
	east := addSite(t, s, y.admin, "East")
	for _, body := range []string{`{"status":"retired"}`, `{"status":"retired"}`, `{"status":"active","name":"West"}`} {
		decode[api.Site](t, send(t, s, y.admin, http.MethodPatch, sitesPath+"/"+east.Id.String(), body), http.StatusOK)
	}

	rows, _ := s.Pool.Query(t.Context(), `
		SELECT action || ' ' || coalesce(before::text, '-') || ' ' || coalesce(after::text, '-')
		FROM audit_entries WHERE target_kind IN ('site', 'vehicle_type', 'vehicle') AND actor_id = $1 ORDER BY id`, y.admin.UserID)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	vehicle := func(unit, serial, plate, status string) string {
		return fmt.Sprintf(`{"vin": "", "plate": %q, "status": %q, "site_id": %q, "type_id": %q, "meter_unit": "mi", "unit_number": %q, "serial_number": %q}`,
			plate, status, y.site.Id, y.kind.Id, unit, serial)
	}
	siteIn := func(name, status string) string {
		return fmt.Sprintf(`{"name": %q, "status": %q, "time_zone": "America/Chicago"}`, name, status)
	}
	site := func(name string) string { return siteIn(name, "active") }
	kind := func(rules string) string {
		return fmt.Sprintf(`{"name": "Tractor", "can_tow": false, "rule_set": %q, "can_be_towed": false, "inspection_types": ["post_trip", "pre_trip"]}`, rules)
	}
	before, after, away := vehicle("T-1", "SN-1", "", "active"), vehicle("T-1", "SN-1", "NEW", "active"), vehicle("T-1", "SN-1", "NEW", "retired")
	want := []string{
		"site.created - " + site("North"),
		"vehicle_type.created - " + kind("fmcsa_396"),
		"vehicle.created - " + before,
		"vehicle.updated " + before + " " + after,
		"vehicle.retired " + after + " " + away,
		"vehicle.reactivated " + away + " " + after,
		"site.updated " + site("North") + " " + site("South"),
		"vehicle_type.updated " + kind("fmcsa_396") + " " + kind("none"),
		"vehicle.created - " + vehicle("T-2", "SN-2", "", "active"),
		"vehicle.updated " + after + " " + before,
		"site.created - " + site("East"),
		"site.retired " + site("East") + " " + siteIn("East", "retired"),
		"site.reactivated " + siteIn("East", "retired") + " " + site("West"),
	}
	if !slices.Equal(got, want) {
		t.Errorf("entries:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
