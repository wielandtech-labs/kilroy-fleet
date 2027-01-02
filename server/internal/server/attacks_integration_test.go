// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/exports"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/tagcrypto"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

// attack is a valid request to one operation. The target and the body name records as in
// {vehicle_id}, which stands for a record of the org that sends the request.
type attack struct {
	body string
	// query holds parameters that are not IDs. The test adds those that are.
	query string
	// use names another record for an ID, where the usual one is in the wrong state.
	use map[string]string
	// fresh names the IDs that the app makes up for a new record.
	fresh []string
	// creates marks an ID in the path that the app made up, so an unknown one is no error.
	creates bool
}

const (
	testSchedule = `{"weekdays":["monday"],"inspections":[{"inspection_type":"pre_trip","deadline":"08:00","grace_minutes":60}]}`
	testReason   = `{"reason":"Test"}`
	// The clock of a lane stands at December 27, 2026, 08:00 UTC.
	attackSigned = "2026-12-27T07:59:00Z"
	attackSent   = "2026-12-27T08:00:00Z"
)

// testPhoto is a small JPEG.
var testPhoto = func() string {
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		panic(err)
	}
	return out.String()
}()

// attacks has a request for each operation that takes an ID and needs more than its path.
var attacks = map[string]attack{
	"POST /api/v1/defects": {body: `{"vehicle_id":"{vehicle_id}","component_id":"{component_id}","severity":"minor","note":"Leak","photo_ids":["{photo_id}"]}`},

	"POST /api/v1/defects/{defect_id}/assignee":                               {body: `{"revision":1,"assignee_id":"{assignee_id}"}`},
	"POST /api/v1/defects/{defect_id}/certifications":                         {body: `{"revision":1,"kind":"repaired","statement_version":1}`},
	"POST /api/v1/defects/{defect_id}/comments":                               {body: `{"revision":1,"text":"Test"}`},
	"POST /api/v1/defects/{defect_id}/severity":                               {body: `{"revision":1,"severity":"safety"}`},
	"POST /api/v1/defects/{defect_id}/status":                                 {body: `{"revision":1,"status":"in_progress"}`},
	"POST /api/v1/defects/{defect_id}/work":                                   {body: `{"revision":1,"description":"Test","photo_ids":["{photo_id}"]}`},
	"GET /api/v1/defects/{defect_id}/certifications/{certification_id}/check": {use: map[string]string{"defect_id": "certified_defect_id"}},

	"DELETE /api/v1/expected-inspections/{expected_inspection_id}/excuse": {use: map[string]string{"expected_inspection_id": "excused_inspection_id"}},
	"POST /api/v1/expected-inspections/{expected_inspection_id}/excuse":   {body: testReason},
	"POST /api/v1/exports": {body: `{"vehicle_id":"{vehicle_id}","format":"csv","from_day":"2026-12-01","to_day":"2026-12-31"}`},

	"PUT /api/v1/inspections/{inspection_id}": {
		creates: true,
		fresh:   []string{"inspection_id", "walkaround_id", "scan_id", "answer_id", "other_answer_id", "reported_defect_id", "signature_id"},
		body: `{"phone_time_at_sync":"` + attackSent + `","record":{"id":"{inspection_id}","walkaround_id":"{walkaround_id}","vehicle_id":"{vehicle_id}",
			"template_version_id":"{template_version_id}",
			"scans":[{"id":"{scan_id}","zone_id":"{zone_id}","method":"qr","raw":"https://kilroy.example.com/t/{public_id}","phone_time":"` + attackSigned + `","photo_ids":["{photo_id}"]}],
			"answers":[
				{"id":"{answer_id}","component_id":"{component_id}","result":"defect","defect":{"id":"{reported_defect_id}","note":"Leak","photo_ids":["{photo_id}"],"existing_defect_id":"{defect_id}"}},
				{"id":"{other_answer_id}","component_id":"{other_component_id}","result":"ok"}],
			"signature":{"id":"{signature_id}","signer_id":"{signer_id}","signed_at":"` + attackSigned + `","statement":"I inspected this vehicle."}}}`,
	},
	"POST /api/v1/inspections/{inspection_id}/amendments": {body: `{"text":"Test"}`},
	"PUT /api/v1/report-reviews/{report_review_id}": {
		creates: true,
		fresh:   []string{"report_review_id"},
		body: `{"phone_time_at_sync":"` + attackSent + `","record":{"id":"{report_review_id}","vehicle_id":"{vehicle_id}","report_id":"{inspection_id}",
			"amendment_ids":["{amendment_id}"],"defects":[{"id":"{certified_defect_id}","revision":2}],"fleet_synced_at":"` + attackSigned + `",
			"signer_id":"{signer_id}","signed_at":"` + attackSigned + `","statement":"I reviewed the last report."}}`,
	},
	"PUT /api/v1/phones/{phone_id}": {
		creates: true,
		body: `{"name":"Sam's phone","app_version":"1.4.0","platform":"android 36","phone_time_at_sync":"` + attackSent + `","unsent":[
			{"id":"{unsent_report_id}","kind":"inspection","driver_id":"{driver_id}","unit_number":"T-1","signed_at":"` + attackSigned + `","photo_ids":["{photo_id}"]}]}`,
	},
	"PUT /api/v1/crash-reports/{crash_report_id}": {
		creates: true,
		fresh:   []string{"crash_report_id"},
		body: `{"source":"app","version":"1.4.0","platform":"android 36","message":"Test","stack":"","happened_at":"` + attackSigned + `",
			"phone_time_at_sync":"` + attackSent + `","phone_id":"{phone_id}"}`,
	},
	"PUT /api/v1/photos/{photo_id}": {creates: true, fresh: []string{"photo_id"}, query: "sha256=" + hexHash(testPhoto), body: testPhoto},

	"GET /api/v1/audit-log":                                    {use: map[string]string{"actor_id": "signer_id", "record_id": "vehicle_id"}},
	"POST /api/v1/legal-holds":                                 {body: `{"vehicle_id":"{vehicle_id}","reason":"Test"}`},
	"POST /api/v1/legal-holds/{legal_hold_id}/release":         {body: testReason},
	"PUT /api/v1/sign-in-settings":                             {body: `{"provider":null,"work_account_roles":[],"pin_offline_days":7,"emergency_admin_id":"{emergency_admin_id}"}`},
	"POST /api/v1/site-holidays":                               {body: `{"site_id":"{site_id}","day":"2027-01-01","name":"New Year"}`},
	"GET /api/v1/retention/preview":                            {query: "keep_months=6"},
	"PATCH /api/v1/sites/{site_id}":                            {body: `{"name":"South"}`},
	"PUT /api/v1/sites/{site_id}/schedule":                     {body: testSchedule},
	"POST /api/v1/tag-labels":                                  {body: `{"size":"square_2in","tag_ids":["{tag_id}"]}`},
	"POST /api/v1/tag-repair-tasks/{tag_repair_task_id}/close": {body: testReason},
	"POST /api/v1/tags/lookup":                                 {body: `{"address":"https://kilroy.example.com/t/{public_id}"}`},
	"POST /api/v1/tags/{tag_id}/assign": {
		body: `{"vehicle_id":"{vehicle_id}","zone_id":"{other_zone_id}"}`, use: map[string]string{"tag_id": "spare_tag_id"},
	},
	"POST /api/v1/tags/{tag_id}/replace": {body: `{"new_tag_id":"{spare_tag_id}","reason":"Cracked"}`},
	"POST /api/v1/tags/{tag_id}/retire":  {body: testReason},
	"POST /api/v1/template-drafts":       {body: `{"vehicle_type_id":"{vehicle_type_id}","inspection_type":"pre_trip","from_version_id":"{template_version_id}"}`},
	"PUT /api/v1/template-drafts/{template_draft_id}": {
		body: `{"revision":1,"zones":[{"id":"{zone_id}","name":"Front","components":[
			{"id":"{component_id}","name":"Truck","allowed_answers":["ok","defect"],"default_severity":"safety"}]}]}`,
	},
	"POST /api/v1/template-drafts/{template_draft_id}/publish": {body: `{"revision":1}`},
	"POST /api/v1/unused-days":                                 {body: `{"vehicle_id":"{vehicle_id}","day":"2027-01-01","reason":"Shop"}`},
	"PATCH /api/v1/users/{user_id}":                            {body: `{"name":"Test"}`},
	"PUT /api/v1/users/{user_id}/alerts": {
		body: `{"sites":[{"site_id":"{site_id}","alerts":["safety_defect"]}]}`, use: map[string]string{"user_id": "assignee_id"},
	},
	"GET /api/v1/users/{user_id}/alerts":                         {use: map[string]string{"user_id": "assignee_id"}},
	"PUT /api/v1/users/{user_id}/pin":                            {body: `{"driver_code":"S2"}`},
	"PATCH /api/v1/vehicle-types/{vehicle_type_id}":              {body: `{"name":"Truck"}`},
	"POST /api/v1/vehicles":                                      {body: `{"unit_number":"T-9","type_id":"{vehicle_type_id}","site_id":"{site_id}","meter_unit":"mi","serial_number":"SN-9"}`},
	"PATCH /api/v1/vehicles/{vehicle_id}":                        {body: `{"type_id":"{vehicle_type_id}","site_id":"{site_id}","plate":"TEST"}`},
	"POST /api/v1/vehicles/{vehicle_id}/holds":                   {body: testReason},
	"PUT /api/v1/vehicles/{vehicle_id}/schedule":                 {body: testSchedule},
	"PATCH /api/v1/webhooks/{webhook_id}":                        {body: `{"event_types":["hold.placed"]}`},
	"POST /api/v1/vehicles/{vehicle_id}/holds/{hold_id}/release": {body: testReason, use: map[string]string{"vehicle_id": "held_vehicle_id"}},
}

func hexHash(content string) string {
	hash := sha256.Sum256([]byte(content))
	return hex.EncodeToString(hash[:])
}

// world is an org with one record of every kind. ids holds them by the names in attacks.
type world struct {
	actor access.Actor // holds every role and permission
	ids   map[string]string
}

func newWorld(t *testing.T, s *Server, admin access.Actor) world {
	t.Helper()
	g := newGarage(t, s, admin)
	setPassword(t, s, admin, admin.UserID, testPassword)
	setPassword(t, s, admin, g.driver.UserID, testPassword)
	post := func(path, body string) uuid.UUID {
		t.Helper()
		return decode[struct{ Id uuid.UUID }](t, send(t, s, admin, http.MethodPost, path, body), http.StatusCreated).Id //nolint:revive // as in the API
	}

	g.setSchedule(siteSchedulePath(g.site.Id), everyDay, preTrip8)
	g.setSchedule(vehicleSchedulePath(g.truck.Id), everyDay, preTrip8)
	rows := decode[api.ExpectedInspectionList](t, send(t, s, admin, http.MethodGet, expectedPath+"?vehicle_id="+g.truck.Id.String(), ""), http.StatusOK).Items
	if len(rows) < 2 {
		t.Fatalf("expected inspections = %+v, want at least 2", rows)
	}
	decode[any](t, send(t, s, admin, http.MethodPost, excusePath(rows[1].Id), testReason), http.StatusOK)

	photo := newID()
	wantUploaded(t, upload(t, s, admin, photo, []byte(testPhoto)))
	sub, d := g.broken("Leak")
	d.PhotoIds = []uuid.UUID{photo}
	sub.Record.Scans = append(sub.Record.Scans, g.cannotScan(g.rear, "tag_unreadable", g.clock.Now()))
	g.submit(sub)
	certified := g.apply(g.certifier(), d.Id, "certifications", repaired)
	amendment := post(inspectionPath(sub.Record.Id)+"/amendments", `{"text":"It was the left one"}`)
	review := g.signedReview(g.truck, sub.Record.Id)
	decode[api.ReportReview](t, g.putReview(g.driver, review), http.StatusOK)

	g.apply(g.mechanic, g.report(g.truck, "minor").Id, "assignee", fmt.Sprintf(`,"assignee_id":%q`, g.mechanic.UserID))
	held := g.add("T-2", `,"plate":"HELD"`)
	hold := post(holdsPath(held), testReason)
	draft := g.draft(g.kind, "post_trip", &g.version.Id)
	export := decode[api.Export](t, send(t, s, admin, http.MethodPost, exportsPath, exportBody(g.truck, "csv", exportFrom, exportTo)), http.StatusAccepted)
	args := fmt.Appendf(nil, `{"org_id":%q,"export_id":%q}`, admin.OrgID, export.Id)
	if err := work(office{garage: g}, exports.Worker{Store: s.exports()}, queued{Args: args, Attempt: 1, MaxAttempts: 3}); err != nil {
		t.Fatal(err)
	}

	decode[api.PhoneEnrollment](t, send(t, s, admin, http.MethodPost, phonesPath, `{"name":"Yard phone"}`), http.StatusCreated)
	phones := decode[api.EnrolledPhoneList](t, send(t, s, admin, http.MethodGet, phonesPath, ""), http.StatusOK)
	decode[api.TemporaryPin](t, send(t, s, admin, http.MethodPut, userPath(g.driver.UserID)+"/pin", `{"driver_code":"S1"}`), http.StatusOK)
	if _, err := s.Pool.Exec(t.Context(), "INSERT INTO work_accounts (org_id, user_id, issuer, subject, linked_at) VALUES ($1, $2, 'https://id.example.com', 'sam', $3)",
		admin.OrgID, g.driver.UserID, testTime); err != nil {
		t.Fatal(err)
	}
	newClient(t, s).signInApp(fmt.Sprintf("sam-%s@example.com", admin.OrgID), testPassword)
	devices := decode[api.DeviceList](t, send(t, s, admin, http.MethodGet, devicesPath+"?user_id="+g.driver.UserID.String(), ""), http.StatusOK)
	hook := decode[api.CreatedWebhook](t, send(t, s, admin, http.MethodPost, webhooksPath, webhookBody("https://127.0.0.1/hook", "defect.reported")), http.StatusCreated)

	phone, unsent, crash := newID(), newID(), newID()
	g.reportPhone(g.driver, phone, api.UnsentReport{Id: unsent, Kind: api.UnsentKindInspection, DriverId: g.driver.UserID, UnitNumber: "T-1", SignedAt: g.clock.Now()})
	g.reportCrash(g.driver, crash, api.NewCrashReport{Message: "Test", PhoneId: &phone})

	var other uuid.UUID // the component on the rear
	for _, z := range g.version.Zones {
		if z.Id == g.rear {
			other = z.Components[0].Id
		}
	}
	ids := map[string]uuid.UUID{
		"site_id": g.site.Id, "vehicle_type_id": g.kind.Id, "vehicle_id": g.truck.Id, "held_vehicle_id": held.Id, "hold_id": hold,
		"template_version_id": g.version.Id, "template_draft_id": draft.Id, "zone_id": g.front, "other_zone_id": g.rear,
		"component_id": sub.Record.Answers[0].ComponentId, "other_component_id": other,
		"tag_id": g.tag.Id, "spare_tag_id": g.create(1)[0].Id, "tag_repair_task_id": g.repairTasks()[0].Id,
		"inspection_id": sub.Record.Id, "walkaround_id": sub.Record.WalkaroundId, "scan_id": sub.Record.Scans[0].Id,
		"answer_id": sub.Record.Answers[0].Id, "other_answer_id": sub.Record.Answers[1].Id, "signature_id": sub.Record.Signature.Id,
		"amendment_id": amendment, "report_review_id": review.Record.Id, "photo_id": photo,
		"defect_id": g.report(g.truck, "minor").Id, "reported_defect_id": d.Id, "certified_defect_id": d.Id,
		"certification_id":       certified.Certifications[0].Id,
		"expected_inspection_id": rows[0].Id, "excused_inspection_id": rows[1].Id,
		"site_holiday_id": post(holidaysPath, fmt.Sprintf(`{"site_id":%q,"day":"2027-02-01","name":"Closed"}`, g.site.Id)),
		"unused_day_id":   post(unusedDaysPath, fmt.Sprintf(`{"vehicle_id":%q,"day":"2027-02-02","reason":"Shop"}`, g.truck.Id)),
		"legal_hold_id":   post(legalHoldsPath, fmt.Sprintf(`{"vehicle_id":%q,"reason":"Lawsuit"}`, g.truck.Id)),
		"export_id":       export.Id, "webhook_id": hook.Webhook.Id, "enrolled_phone_id": phones.Items[0].Id, "device_id": devices.Items[0].Id,
		"user_id": g.driver.UserID, "driver_id": g.driver.UserID, "assignee_id": g.mechanic.UserID,
		"phone_id": phone, "unsent_report_id": unsent, "crash_report_id": crash,
		"signer_id": admin.UserID, "emergency_admin_id": admin.UserID,
	}
	w := world{actor: admin, ids: map[string]string{"public_id": g.tag.PublicId}}
	for name, id := range ids {
		w.ids[name] = id.String()
	}
	w.actor.Roles = []api.Role{api.RoleAdmin, api.RoleManager, api.RoleMechanic, api.RoleDriver}
	w.actor.Permissions, w.actor.ConfirmedAt = []api.Permission{api.PermissionCertifyRepairs}, g.clock.Now()
	return w
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

// request is an attack with the names of the records in it. An ID in names that is a filter in the
// query is not in target. See with.
type request struct {
	attack
	method, target string
	names, filters []string
}

// with returns the request with one ID as a filter, if it can have that. Several at once might
// find nothing, whatever the ID.
func (r request) with(id string) request {
	if slices.Contains(r.filters, id) {
		separator := "?"
		if strings.Contains(r.target, "?") {
			separator = "&"
		}
		r.target += separator + id + "={" + id + "}"
	}
	return r
}

// requests returns a request for each operation of the API, by the operation's name. It finds the
// IDs in the API definition, and fails if a body that takes one has none.
func requests(t *testing.T) map[string]request {
	t.Helper()
	all := map[string]request{}
	for name, op := range operations(t) {
		method, path, _ := strings.Cut(name, " ")
		a := attacks[name]
		r := request{attack: a, method: method, target: strings.TrimSuffix(path+"?"+a.query, "?")}
		for _, p := range op.Parameters {
			if isID(p.Value.Schema.Value) && p.Value.In == "query" {
				r.filters = append(r.filters, p.Value.Name)
			}
		}
		if op.RequestBody != nil {
			if media := op.RequestBody.Value.Content["application/json"]; media != nil {
				want := idFields(media.Schema.Value, "")
				var body any
				if len(want) > 0 {
					if err := json.Unmarshal([]byte(a.body), &body); err != nil {
						t.Errorf("%s takes the IDs %q, but attacks has no valid body for it: %v", name, want, err)
						continue
					}
				}
				for _, field := range want {
					if !slices.Contains(idsIn(body, ""), field) {
						t.Errorf("the body for %s in attacks lacks the ID %s", name, field)
					}
				}
			}
		}
		text := r.target
		if r.method+path != "PUT/api/v1/photos/{photo_id}" { // whose body is no text
			text += r.body
		}
		for _, match := range placeholder.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(r.names, match[1]) {
				r.names = append(r.names, match[1])
			}
		}
		r.names = append(r.names, r.filters...)
		all[name] = r
	}
	for name := range attacks {
		if _, ok := all[name]; !ok {
			t.Errorf("attacks has %s, which is not in the API definition", name)
		}
	}
	return all
}

func isID(schema *openapi3.Schema) bool {
	return schema.Format == "uuid" || slices.ContainsFunc(schema.AllOf, func(s *openapi3.SchemaRef) bool { return isID(s.Value) })
}

// idFields returns the path of each ID in a schema, as in ".zones[].id".
func idFields(schema *openapi3.Schema, prefix string) []string {
	if isID(schema) {
		return []string{prefix}
	}
	var found []string
	if schema.Items != nil {
		found = append(found, idFields(schema.Items.Value, prefix+"[]")...)
	}
	for _, list := range []openapi3.SchemaRefs{schema.AllOf, schema.AnyOf, schema.OneOf} {
		for _, part := range list {
			found = append(found, idFields(part.Value, prefix)...)
		}
	}
	for name, property := range schema.Properties {
		found = append(found, idFields(property.Value, prefix+"."+name)...)
	}
	return found
}

// idsIn returns the paths of the placeholders in a JSON value, in the form of idFields.
func idsIn(value any, prefix string) []string {
	var found []string
	switch v := value.(type) {
	case string:
		if placeholder.FindString(v) == v && v != "" {
			found = append(found, prefix)
		}
	case []any:
		for _, item := range v {
			found = append(found, idsIn(item, prefix+"[]")...)
		}
	case map[string]any:
		for name, item := range v {
			found = append(found, idsIn(item, prefix+"."+name)...)
		}
	}
	return found
}

// value returns the ID that a world has under a name in a request.
func (r request) value(w world, name string) string {
	if used, ok := r.use[name]; ok {
		name = used
	}
	return w.ids[name]
}

// send fills in the IDs of the world, apart from those in other.
func (r request) send(t *testing.T, s *Server, w world, other map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	fill := func(text string) string {
		return placeholder.ReplaceAllStringFunc(text, func(match string) string {
			name := strings.Trim(match, "{}")
			if id, ok := other[name]; ok {
				return id
			}
			if slices.Contains(r.fresh, name) {
				return newID().String()
			}
			id := r.value(w, name)
			if id == "" {
				t.Errorf("%s %s needs {%s}, which newWorld does not have", r.method, r.target, name)
			}
			return id
		})
	}
	body := r.body
	if r.body != testPhoto {
		// One made-up ID can be in the path and in the body.
		made := map[string]string{}
		for _, name := range r.fresh {
			if _, ok := other[name]; !ok {
				made[name] = newID().String()
			}
		}
		maps.Copy(made, other)
		other = made
		body = fill(body)
	}
	return send(t, s, w.actor, r.method, fill(r.target), body)
}

// fork returns a server with its own copy of the database and the photos of s, whose pool is closed.
func fork(t *testing.T, s *Server) (*Server, *memory) {
	t.Helper()
	m := &memory{content: maps.Clone(s.Photos.(*memory).content)}
	return &Server{
		Pool: testdb.Copy(t, s.Pool), Logger: s.Logger, Clock: s.Clock, Version: s.Version, PublicURL: s.PublicURL,
		TagKeys: s.TagKeys, Photos: m, Email: s.Email, WebhookNetwork: s.WebhookNetwork,
	}, m
}

// everything returns all that the server keeps about an org, apart from skipped tables.
func everything(t *testing.T, s *Server, m *memory, org uuid.UUID, skip ...string) map[string]string {
	t.Helper()
	rows, _ := s.Pool.Query(t.Context(), `SELECT table_name::text FROM information_schema.columns
		WHERE table_schema = 'public' AND column_name = 'org_id' ORDER BY 1`)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(tables) < 40 {
		t.Fatalf("tables = %q, %v", tables, err)
	}
	queries := []string{
		`SELECT 'orgs', coalesce(string_agg(x::text, E'\n'), '') FROM orgs x WHERE id = $1`,
		`SELECT 'river_job', coalesce(string_agg(args::text, E'\n' ORDER BY id), '') FROM river_job WHERE args::text LIKE '%' || $1::uuid || '%'`,
	}
	for _, table := range tables {
		if !slices.Contains(skip, table) {
			queries = append(queries, fmt.Sprintf(`SELECT '%[1]s', coalesce(string_agg(x::text, E'\n' ORDER BY x::text), '') FROM %[1]s x WHERE org_id = $1`, table))
		}
	}
	found := map[string]string{}
	rows, _ = s.Pool.Query(t.Context(), strings.Join(queries, " UNION ALL "), org)
	var table, content string
	if _, err := pgx.ForEachRow(rows, []any{&table, &content}, func() error {
		found[table] = content
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for key, content := range m.content {
		if key.OrgID == org {
			found["photo "+key.ObjectID.String()] = hexHash(string(content))
		}
	}
	return found
}

func wantSame(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	for name := range maps.Keys(after) {
		if before[name] != after[name] {
			t.Errorf("%s changed %s from\n%s\nto\n%s", what, name, before[name], after[name])
		}
	}
	if len(before) != len(after) {
		t.Errorf("%s changed what there is from %d to %d kinds", what, len(before), len(after))
	}
}

var idOrHash = regexp.MustCompile(`/t/[a-z2-7]{26}|[0-9a-f]{64}|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

// answer is what an answer says apart from IDs, and hashes of records with them.
func answer(rec *httptest.ResponseRecorder) string {
	return fmt.Sprint(rec.Code, " ", idOrHash.ReplaceAllString(rec.Body.String(), "*"))
}

func unknownID(name string) string {
	if name == "public_id" {
		return tagcrypto.NewPublicID()
	}
	return newID().String()
}

// newWorlds returns a server that only fork can use, with the org that attacks and the one that
// is attacked.
func newWorlds(t *testing.T) (s *Server, olga, dana world) {
	t.Helper()
	s, _ = newPhotoServer(t)
	s.TagKeys, s.Email, s.WebhookNetwork = masterKeys(t, 1), true, localNetwork
	dana = newWorld(t, s, newFleet(t, s))
	olga = newWorld(t, s, newOtherFleet(t, s))
	s.Pool.Close()
	return s, olga, dana
}

// Tries every operation that takes an ID, in its path, query or body, with the ID of another org's
// record. Nothing of that org may change, and the answer must be the same as for an ID that nobody
// has, so that it does not even say that there is such a record.
func TestEveryIDOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s, olga, dana := newWorlds(t)
	tried := 0
	for name, r := range requests(t) {
		if len(r.names) == 0 {
			continue
		}
		tried++
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			own, _ := fork(t, s)
			_, path, _ := strings.Cut(name, " ")
			for i, id := range r.names {
				r := r.with(id)
				var valid *httptest.ResponseRecorder
				if i == 0 || r.method == http.MethodGet {
					if valid = r.send(t, own, olga, nil); valid.Code >= 300 {
						t.Fatalf("her own records: %d %s", valid.Code, valid.Body)
					}
				}
				attacked, m := fork(t, s)
				before := everything(t, attacked, m, dana.actor.OrgID)
				got := r.send(t, attacked, olga, map[string]string{id: r.value(dana, id)})
				wantSame(t, "the "+id+" of another org", before, everything(t, attacked, m, dana.actor.OrgID))
				if strings.Contains(path, "{"+id+"}") && !r.creates {
					wantProblem(t, got, http.StatusNotFound, "not_found")
				}

				// Reading changes nothing, so it needs no other copy.
				if r.method != http.MethodGet {
					attacked, _ = fork(t, s)
				}
				unknown := answer(r.send(t, attacked, olga, map[string]string{id: unknownID(id)}))
				if answer(got) != unknown {
					t.Errorf("the %s of another org gives\n%s\nbut an unknown one\n%s", id, answer(got), unknown)
				}
				// Otherwise the test would also pass if the operation ignored the ID.
				if r.method == http.MethodGet && answer(valid) == unknown {
					t.Errorf("her own %s gives the same as an unknown one: %s", id, unknown)
				}
			}
		})
	}
	if tried < 80 {
		t.Errorf("only %d operations take an ID, so the test misses some", tried)
	}
}

// What people without the role admin can change. It is written out here, so that a mistake in the
// rules of access.go shows.
var (
	ownAccount = []string{
		"DELETE /api/v1/session", "PUT /api/v1/password", "POST /api/v1/password/confirm", "DELETE /api/v1/devices/{device_id}",
		"PUT /api/v1/photos/{photo_id}", "PUT /api/v1/phones/{phone_id}", "PUT /api/v1/crash-reports/{crash_report_id}",
	}
	workOnDefects = []string{
		"POST /api/v1/defects/{defect_id}/status", "POST /api/v1/defects/{defect_id}/severity", "POST /api/v1/defects/{defect_id}/assignee",
		"POST /api/v1/defects/{defect_id}/comments", "POST /api/v1/defects/{defect_id}/work", "PUT /api/v1/users/{user_id}/alerts",
	}
	mayChange = map[api.Role][]string{
		api.RoleDriver: slices.Concat(ownAccount, []string{
			"PUT /api/v1/inspections/{inspection_id}", "POST /api/v1/inspections/{inspection_id}/amendments", "PUT /api/v1/report-reviews/{report_review_id}",
		}),
		api.RoleMechanic: slices.Concat(ownAccount, workOnDefects),
		api.RoleManager: slices.Concat(ownAccount, workOnDefects, []string{
			"POST /api/v1/defects", "POST /api/v1/inspections/{inspection_id}/amendments", "POST /api/v1/exports", "POST /api/v1/tags/lookup",
			"POST /api/v1/vehicles/{vehicle_id}/holds", "POST /api/v1/vehicles/{vehicle_id}/holds/{hold_id}/release",
			"POST /api/v1/unused-days", "DELETE /api/v1/unused-days/{unused_day_id}", "POST /api/v1/tag-repair-tasks/{tag_repair_task_id}/close",
			"POST /api/v1/expected-inspections/{expected_inspection_id}/excuse", "DELETE /api/v1/expected-inspections/{expected_inspection_id}/excuse",
		}),
	}
)

// Tries every operation as each role, with a request that an admin could send.
func TestEveryRoleCrossing(t *testing.T) {
	t.Parallel()
	s, _, dana := newWorlds(t)
	all := requests(t)
	for role, allowed := range mayChange {
		t.Run(string(role), func(t *testing.T) {
			t.Parallel()
			attacked, m := fork(t, s)
			w := dana
			w.actor.Roles, w.actor.Permissions = []api.Role{role}, nil
			before := everything(t, attacked, m, dana.actor.OrgID)
			for name, r := range all {
				rule := rules[name]
				if rule.IsPublic() {
					continue
				}
				if r.method != http.MethodGet && rule.Allows(w.actor) != slices.Contains(allowed, name) {
					t.Errorf("%s: the rule lets this role in: %v", name, rule.Allows(w.actor))
				}
				if !rule.Allows(w.actor) {
					rec := r.send(t, attacked, w, nil)
					if rec.Code != http.StatusForbidden {
						t.Errorf("%s = %d, want 403", name, rec.Code)
						continue
					}
					wantProblem(t, rec, http.StatusForbidden, "forbidden")
				}
			}
			wantSame(t, "refused requests", before, everything(t, attacked, m, dana.actor.OrgID))
		})
	}
}

// An admin can give a driver a new PIN and use it. The driver's own PIN then stops working, and the
// audit log names the admin.
func TestAdminWhoTakesOverAPIN(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	issued := f.issue(t, f.sam.Id, "S1")
	chosen := "735104"
	decode[api.AppSession](t, f.attempt(t, api.PinCredentials{DriverCode: "S1", Pin: issued.Pin, NewPin: &chosen}), http.StatusOK)

	wantProblem(t, f.attempt(t, api.PinCredentials{DriverCode: "S1", Pin: testPIN}), http.StatusForbidden, "invalid_credentials")
	var actor uuid.UUID
	err := f.Pool.QueryRow(t.Context(), "SELECT actor_id FROM audit_entries WHERE action = 'user.pin_issued' AND target_id = $1 ORDER BY id DESC LIMIT 1", f.sam.Id).Scan(&actor)
	if err != nil || actor != f.dana.UserID {
		t.Errorf("the audit log says that %s issued the PIN (%v), want %s", actor, err, f.dana.UserID)
	}
}
