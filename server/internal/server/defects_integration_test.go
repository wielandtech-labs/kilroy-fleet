// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/defects"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/records"
)

const (
	defectsPath      = "/api/v1/defects"
	defectCountsPath = "/api/v1/defect-counts"
)

var allStatuses = []api.DefectStatus{"open", "in_progress", "waiting_parts", "resolved", "closed"}

// garage is a lane with people who work on defects.
type garage struct {
	lane
	mechanic, manager access.Actor
}

func newGarage(t *testing.T, s *Server, admin access.Actor) garage {
	t.Helper()
	l := newLane(t, s, admin)
	return garage{l, l.person("Max", api.RoleMechanic), l.person("Mia", api.RoleManager)}
}

// broken returns an inspection of the truck with one defect, on its front.
func (g garage) broken(note string) (api.InspectionSubmission, *api.ReportedDefect) {
	sub := g.finished()
	d := &api.ReportedDefect{Id: newID(), Note: note, PhotoIds: []uuid.UUID{newID()}}
	sub.Record.Answers[0].Result, sub.Record.Answers[0].Defect = "defect", d
	return sub, d
}

func defectPath(id uuid.UUID, action string) string {
	return strings.TrimSuffix(defectsPath+"/"+id.String()+"/"+action, "/")
}

func (g garage) read(id uuid.UUID) api.DefectDetail {
	g.Helper()
	return g.replayed(send(g.T, g.s, g.mechanic, http.MethodGet, defectPath(id, ""), ""), http.StatusOK)
}

// replayed decodes a defect and makes sure that its events add up to what it says.
func (g garage) replayed(rec *httptest.ResponseRecorder, status int) api.DefectDetail {
	g.Helper()
	got := decode[api.DefectDetail](g.T, rec, status)
	events := make([]defects.Event, len(got.Events))
	for i, e := range got.Events {
		if e.Number != i+1 {
			g.Errorf("event %d has the number %d", i+1, e.Number)
		}
		events[i] = defects.Event{Kind: e.Kind, Status: e.Status, Severity: e.Severity, AssigneeID: e.AssigneeId}
	}
	d := got.Defect
	if want := defects.Replay(events); !reflect.DeepEqual(defects.State{Status: d.Status, Severity: d.Severity, AssigneeID: d.AssigneeId}, want) {
		g.Errorf("the defect is %+v, but its events give %+v", d, want)
	}
	if d.Revision != len(events) {
		g.Errorf("the revision is %d after %d events", d.Revision, len(events))
	}
	return got
}

// post sends a change with a revision and more JSON.
func (g garage) post(actor access.Actor, id uuid.UUID, action string, revision int, more string) *httptest.ResponseRecorder {
	g.Helper()
	return send(g.T, g.s, actor, http.MethodPost, defectPath(id, action), fmt.Sprintf(`{"revision":%d%s}`, revision, more))
}

// apply changes the latest revision and returns the defect after it.
func (g garage) apply(actor access.Actor, id uuid.UUID, action, more string) api.DefectDetail {
	g.Helper()
	return g.replayed(g.post(actor, id, action, g.read(id).Defect.Revision, more), http.StatusOK)
}

func (g garage) report(v api.Vehicle, severity string) api.Defect {
	g.Helper()
	body := fmt.Sprintf(`{"vehicle_id":%q,"severity":%q,"note":"Oil leak"}`, v.Id, severity)
	return g.replayed(send(g.T, g.s, g.manager, http.MethodPost, defectsPath, body), http.StatusCreated).Defect
}

// certifier is the mechanic with the permission, who has just entered their password.
func (g garage) certifier() access.Actor {
	a := g.mechanic
	a.Permissions, a.ConfirmedAt = []api.Permission{api.PermissionCertifyRepairs}, g.clock.Now()
	return a
}

// force gives a defect a status, whatever that takes.
func (g garage) force(id uuid.UUID, status api.DefectStatus) {
	g.Helper()
	if status == api.DefectStatusResolved {
		g.apply(g.certifier(), id, "certifications", repaired)
		return
	}
	if status == api.DefectStatusClosed {
		if s := g.read(id).Defect.Status; s != api.DefectStatusResolved && s != api.DefectStatusClosed {
			g.force(id, api.DefectStatusResolved)
		}
		d := g.read(id).Defect
		g.review(api.Vehicle{Id: d.VehicleId}, newID(), api.ReviewedDefect{Id: id, Revision: &d.Revision})
		return
	}
	_, err := g.s.Pool.Exec(g.Context(), `WITH d AS (
		UPDATE defects SET status = $3, revision = revision + 1 WHERE org_id = $1 AND id = $2 RETURNING *)
		INSERT INTO defect_events (org_id, defect_id, number, kind, at, status, photo_ids)
		SELECT org_id, id, revision, 'status_changed', $4, status, '{}' FROM d`, g.admin.OrgID, id, status, testTime)
	if err != nil {
		g.Fatal(err)
	}
}

func (g garage) queue(query string) []uuid.UUID {
	g.Helper()
	list := decode[api.DefectList](g.T, send(g.T, g.s, g.mechanic, http.MethodGet, defectsPath+"?"+query, ""), http.StatusOK)
	return each(list.Items, func(d api.Defect) uuid.UUID { return d.Id })
}

func (g garage) count(from string) int {
	g.Helper()
	var count int
	if err := g.s.Pool.QueryRow(g.Context(), "SELECT count(*) FROM "+from).Scan(&count); err != nil {
		g.Fatal(err)
	}
	return count
}

func TestDefectFromInspection(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	sub, d := g.broken(" Left low beam is out")
	g.submit(sub)
	g.submit(sub) // which must not report it again

	truck := g.version.Zones[0].Components[0]
	want := api.DefectDetail{
		Defect: api.Defect{
			Id: d.Id, Revision: 1, VehicleId: g.truck.Id, ComponentId: &truck.Id, ZoneName: text("Front"), ComponentName: text("Truck"),
			Status: "open", Severity: "safety", ReportedAt: sub.Record.Signature.SignedAt, ReportedBy: g.driver.UserID,
			InspectionId: &sub.Record.Id, Note: d.Note, PhotoIds: d.PhotoIds,
		},
		Events: []api.DefectEvent{{
			Number: 1, Kind: "reported", ActorId: &g.driver.UserID, At: g.clock.Now(), Status: new(api.DefectStatusOpen),
			Severity: new(api.DefectSeveritySafety), Text: &d.Note, InspectionId: &sub.Record.Id, PhotoIds: d.PhotoIds,
		}},
		Certifications: []api.Certification{},
	}
	if got := g.read(d.Id); !reflect.DeepEqual(got, want) {
		t.Errorf("read\n%+v, want\n%+v", got, want)
	}
	if got := g.count("answers WHERE tracked_defect_id = defect_id"); got != 1 {
		t.Errorf("%d answers name their defect, want 1", got)
	}
	if got := g.count("audit_entries WHERE action = 'defect.reported'"); got != 1 {
		t.Errorf("%d audit entries, want 1", got)
	}

	// An inspection that is refused leaves no defect.
	refused, d := g.broken("Cracked")
	refused.Record.Signature.Id = sub.Record.Signature.Id
	wantProblem(t, g.put(g.driver, refused), http.StatusConflict, "id_in_use")
	wantProblem(t, send(t, s, g.mechanic, http.MethodGet, defectPath(d.Id, ""), ""), http.StatusNotFound, "not_found")
}

// A driver whose camera does not work can still report a defect that needs a photo.
func TestReasonReplacesPhoto(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	draft := g.draft(g.kind, "pre_trip", &g.version.Id)
	content := edited(t, draft)
	content.Zones[0].Components[0].DefectNeedsPhoto = new(true)
	g.version = g.publish(g.save(draft, content))

	sub, d := g.broken("Cracked")
	d.PhotoIds = []uuid.UUID{}
	rec := g.put(g.driver, sub)
	wantProblem(t, rec, http.StatusUnprocessableEntity, "inspection_unfinished")
	if got := decode[api.InspectionUnfinishedProblem](t, rec, http.StatusUnprocessableEntity).Missing; len(got) != 1 || got[0].Missing != api.MissingPartPhoto {
		t.Errorf("missing = %+v, want the photo", got)
	}
	d.NoPhotoReason = new(api.NoPhotoReason("lazy"))
	wantProblem(t, g.put(g.driver, sub), http.StatusBadRequest, "bad_request")
	d.NoPhotoReason, d.PhotoIds = new(api.NoPhotoReasonCameraBlocked), []uuid.UUID{newID()}
	wantProblem(t, g.put(g.driver, sub), http.StatusBadRequest, "bad_request")

	d.PhotoIds = []uuid.UUID{}
	saved := g.submit(sub)
	if got := saved.Record.Answers[0].Defect; !reflect.DeepEqual(got, d) {
		t.Errorf("the record has %+v, want %+v", got, d)
	}
	// What is read back must still have the hash that was signed.
	if hash, err := records.Hash(saved.Record); err != nil || hex.EncodeToString(hash[:]) != saved.RecordSha256 {
		t.Errorf("the record has the hash %x, %v, but record_sha256 is %s", hash, err, saved.RecordSha256)
	}

	// A later report has its own reason, and the first one stays.
	again, still := g.broken("Still cracked")
	still.ExistingDefectId, still.PhotoIds, still.NoPhotoReason = &d.Id, []uuid.UUID{}, new(api.NoPhotoReasonOther)
	g.submit(again)
	got := g.read(d.Id)
	if r := got.Defect.NoPhotoReason; r == nil || *r != api.NoPhotoReasonCameraBlocked {
		t.Errorf("the defect has the reason %v, want that of the first report", r)
	}
	if len(got.Events) != 2 || !reflect.DeepEqual(got.Events[0].NoPhotoReason, d.NoPhotoReason) || !reflect.DeepEqual(got.Events[1].NoPhotoReason, still.NoPhotoReason) {
		t.Errorf("events = %+v, want both reasons", got.Events)
	}
	list := decode[api.DefectList](t, send(t, s, g.mechanic, http.MethodGet, defectsPath, ""), http.StatusOK)
	if len(list.Items) != 1 || !reflect.DeepEqual(list.Items[0], got.Defect) {
		t.Errorf("the list has %+v, want %+v", list.Items, got.Defect)
	}

	// A certification signs the reasons too.
	c := g.apply(g.certifier(), d.Id, "certifications", repaired).Certifications[0]
	check := decode[api.CertificationCheck](t, send(t, s, g.mechanic, http.MethodGet, defectPath(d.Id, "certifications/"+c.Id.String()+"/check"), ""), http.StatusOK)
	if !check.Matches || !reflect.DeepEqual(check.Record.Events[0].NoPhotoReason, d.NoPhotoReason) {
		t.Errorf("check = %+v, want a match with the reason", check)
	}
}

func TestAlreadyReported(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	sub, first := g.broken("Left low beam is out")
	g.submit(sub)
	g.apply(g.manager, first.Id, "severity", `,"severity":"minor","reason":"Daytime only"`)
	g.apply(g.mechanic, first.Id, "status", `,"status":"in_progress"`)

	again, still := g.broken("Still out")
	still.ExistingDefectId = &first.Id
	saved := g.submit(again)
	if got := saved.Record.Answers[0].Defect; !reflect.DeepEqual(got, still) {
		t.Errorf("the record has %+v, want %+v", got, still)
	}
	if got := g.submit(again); !reflect.DeepEqual(got, saved) {
		t.Errorf("sent again: %+v, want %+v", got, saved)
	}
	got := g.read(first.Id)
	want := api.DefectEvent{
		Number: 4, Kind: "still_present", ActorId: &g.driver.UserID, At: g.clock.Now(), Text: text("Still out"),
		InspectionId: &again.Record.Id, PhotoIds: still.PhotoIds,
	}
	if len(got.Events) != 4 || !reflect.DeepEqual(got.Events[3], want) {
		t.Errorf("events %+v, want the last to be %+v", got.Events, want)
	}
	if d := got.Defect; d.Status != "in_progress" || d.Severity != "minor" || d.Note != "Left low beam is out" {
		t.Errorf("the defect is now %+v", d)
	}
	// A defect without a component can be any.
	leak := g.report(g.truck, "safety")
	again, still = g.broken("Oil everywhere")
	still.ExistingDefectId = &leak.Id
	g.submit(again)
	if got := g.read(leak.Id); len(got.Events) != 2 {
		t.Errorf("events %+v, want the report", got.Events)
	}
	if got := g.queue(""); len(got) != 2 {
		t.Errorf("%d defects, want 2", len(got))
	}
}

// The report counts even if the defect it names cannot take it.
func TestAlreadyReportedElsewhere(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	resolved, closed, other := g.report(g.truck, "minor"), g.report(g.truck, "minor"), g.report(g.add("T-2", ""), "minor")
	g.force(resolved.Id, "resolved")
	g.force(closed.Id, "resolved")
	g.force(closed.Id, "closed")
	doors := g.version.Zones[1].Components[0].Id
	body := fmt.Sprintf(`{"vehicle_id":%q,"component_id":%q,"severity":"minor","note":"Squeaks"}`, g.truck.Id, doors)
	rear := g.replayed(send(t, s, g.manager, http.MethodPost, defectsPath, body), http.StatusCreated).Defect
	olga := newGarage(t, s, newOtherFleet(t, s))
	foreign := olga.report(olga.truck, "minor")

	loose := g.report(g.truck, "minor")
	body = strings.Replace(body, doors.String(), g.version.Zones[0].Components[0].Id.String(), 1)
	// The template says safety, and no manager looked at that for this report.
	mild := g.replayed(send(t, s, g.manager, http.MethodPost, defectsPath, body), http.StatusCreated).Defect

	for name, id := range map[string]uuid.UUID{
		"minor without a component": loose.Id, "minor from the start": mild.Id,
		"resolved": resolved.Id, "closed": closed.Id, "another vehicle": other.Id, "another component": rear.Id,
		"another org": foreign.Id, "unknown": newID(),
	} {
		sub, d := g.broken("Still leaking")
		d.ExistingDefectId = &id
		if got := g.submit(sub).Record.Answers[0].Defect; !reflect.DeepEqual(got, d) {
			t.Errorf("%s: the record has %+v, want %+v", name, got, d)
		}
		if got := g.read(d.Id).Defect; got.Status != "open" || got.Severity != "safety" {
			t.Errorf("%s: the new defect is %+v", name, got)
		}
	}
	if got := g.count("defect_events WHERE kind = 'still_present'"); got != 0 {
		t.Errorf("%d defects got an event", got)
	}
}

func TestEveryStatusChange(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	allowed := []string{
		"open in_progress", "in_progress waiting_parts", "in_progress open", "waiting_parts in_progress", "resolved open", "closed open",
	}
	for _, from := range allStatuses {
		for _, to := range allStatuses {
			for _, actor := range []access.Actor{g.mechanic, g.manager, g.admin} {
				id := g.report(g.truck, "minor").Id
				if from != "open" {
					g.force(id, from)
				}
				before := g.read(id)
				rec := g.post(actor, id, "status", before.Defect.Revision, fmt.Sprintf(`,"status":%q,"reason":"Because"`, to))
				if !slices.Contains(allowed, string(from+" "+to)) {
					t.Logf("%s to %s", from, to)
					wantProblem(t, rec, http.StatusConflict, "status_change_not_allowed")
					if after := g.read(id); !reflect.DeepEqual(after, before) {
						t.Errorf("%s to %s was refused, but the defect is now %+v", from, to, after)
					}
					continue
				}
				after := g.replayed(rec, http.StatusOK)
				last := after.Events[len(after.Events)-1]
				if after.Defect.Status != to || last.Kind != "status_changed" || *last.ActorId != actor.UserID || *last.Text != "Because" {
					t.Errorf("%s to %s: %+v", from, to, after)
				}
			}
		}
	}

	// Only reopening needs a reason.
	id := g.report(g.truck, "minor").Id
	g.apply(g.mechanic, id, "status", `,"status":"in_progress"`)
	g.apply(g.mechanic, id, "status", `,"status":"open"`)
	g.force(id, "resolved")
	wantProblem(t, g.post(g.mechanic, id, "status", 4, `,"status":"open","reason":" "`), http.StatusBadRequest, "bad_request")
	wantProblem(t, g.post(g.mechanic, id, "status", 4, `,"status":"lost"`), http.StatusBadRequest, "bad_request")
}

func TestSeverity(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.report(g.truck, "minor").Id

	raised := g.apply(g.mechanic, id, "severity", `,"severity":"safety"`)
	if raised.Defect.Severity != "safety" {
		t.Errorf("raised to %+v", raised.Defect)
	}
	wantProblem(t, g.post(g.mechanic, id, "severity", 2, `,"severity":"minor","reason":"Only a drip"`), http.StatusForbidden, "forbidden")
	for _, more := range []string{`,"severity":"minor"`, `,"severity":"minor","reason":" "`, `,"severity":"tiny","reason":"Only a drip"`} {
		wantProblem(t, g.post(g.manager, id, "severity", 2, more), http.StatusBadRequest, "bad_request")
	}
	if got := g.apply(g.mechanic, id, "severity", `,"severity":"safety"`); !reflect.DeepEqual(got, raised) {
		t.Errorf("setting the same severity gave %+v", got)
	}
	for _, actor := range []access.Actor{g.manager, g.admin} {
		lowered := g.apply(actor, id, "severity", `,"severity":"minor","reason":"Only a drip"`)
		if last := lowered.Events[len(lowered.Events)-1]; lowered.Defect.Severity != "minor" || *last.Text != "Only a drip" {
			t.Errorf("lowered to %+v", lowered)
		}
		g.apply(actor, id, "severity", `,"severity":"safety"`)
	}

	rows, _ := s.Pool.Query(t.Context(), `SELECT concat_ws(' ', actor_id, before->>'severity', after->>'severity', after->>'reason')
		FROM audit_entries WHERE action = 'defect.severity_changed' AND target_id = $1 ORDER BY id`, id)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{
		fmt.Sprint(g.mechanic.UserID, " minor safety"),
		fmt.Sprint(g.manager.UserID, " safety minor Only a drip"), fmt.Sprint(g.manager.UserID, " minor safety"),
		fmt.Sprint(g.admin.UserID, " safety minor Only a drip"), fmt.Sprint(g.admin.UserID, " minor safety"),
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("audit log = %q, %v, want %q", got, err, want)
	}
}

func TestTwoPeopleChangeOneDefect(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	sub, d := g.broken("Leaking")
	g.submit(sub)
	id := d.Id
	calls := [][2]string{
		{"status", `,"status":"in_progress"`}, {"severity", `,"severity":"minor","reason":"Only a drip"`},
		{"assignee", fmt.Sprintf(`,"assignee_id":%q`, g.mechanic.UserID)}, {"comments", `,"text":"On it"`}, {"work", `,"description":"Cleaned"`},
	}
	replies := make(chan *httptest.ResponseRecorder, len(calls))
	for _, c := range calls {
		go func() { replies <- g.post(g.manager, id, c[0], 1, c[1]) }()
	}
	saved := 0
	for range calls {
		if rec := <-replies; rec.Code == http.StatusOK {
			saved++
		} else {
			wantProblem(t, rec, http.StatusConflict, "defect_changed")
		}
	}
	if got := g.read(id); saved != 1 || got.Defect.Revision != 2 {
		t.Errorf("%d changes were saved, and the defect is %+v", saved, got.Defect)
	}
	// A driver's report counts as a change, but is never refused itself.
	sub, d = g.broken("Still leaking")
	d.ExistingDefectId = &id
	g.submit(sub)
	wantProblem(t, g.post(g.mechanic, id, "comments", 2, `,"text":"Fixed?"`), http.StatusConflict, "defect_changed")
}

func TestAssign(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.report(g.truck, "minor").Id
	to := func(actor access.Actor) string { return fmt.Sprintf(`,"assignee_id":%q`, actor.UserID) }
	for _, actor := range []access.Actor{g.mechanic, g.manager, g.admin} {
		if got := g.apply(g.mechanic, id, "assignee", to(actor)).Defect; got.AssigneeId == nil || *got.AssigneeId != actor.UserID {
			t.Errorf("assigned to %v, want %s", got.AssigneeId, actor.UserID)
		}
	}
	if got := g.apply(g.manager, id, "assignee", to(g.admin)); len(got.Events) != 4 {
		t.Errorf("assigning it again gave %+v", got.Events)
	}
	if got := g.apply(g.manager, id, "assignee", ""); len(got.Events) != 5 || got.Defect.AssigneeId != nil {
		t.Errorf("assigned to nobody: %+v", got)
	}
	if got := g.apply(g.manager, id, "assignee", ""); len(got.Events) != 5 {
		t.Errorf("assigned to nobody twice: %+v", got.Events)
	}

	gone := g.person("Gus", api.RoleMechanic)
	send(t, s, g.admin, http.MethodPatch, userPath(gone.UserID), `{"active":false}`)
	olga := newOtherFleet(t, s)
	for _, actor := range []access.Actor{g.driver, gone, olga, {UserID: newID()}} {
		wantProblem(t, g.post(g.manager, id, "assignee", 5, to(actor)), http.StatusBadRequest, "bad_request")
	}
}

func TestWorkAndComments(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id, photo := g.report(g.truck, "minor").Id, newID()
	got := g.apply(g.mechanic, id, "work", fmt.Sprintf(`,"description":" New hose\nand clamps ","parts":[{"name":"Hose","quantity":1},{"name":"Oil, liters","quantity":1.5}],
		"labor_hours":0.75,"meter_reading":184230.4,"photo_ids":[%q]`, photo))
	want := api.DefectEvent{
		Number: 2, Kind: "work_recorded", ActorId: &g.mechanic.UserID, At: g.clock.Now(), Text: text("New hose\nand clamps"), PhotoIds: []uuid.UUID{photo},
		Work: &api.DefectWork{
			Parts:      []api.DefectPart{{Name: "Hose", Quantity: 1}, {Name: "Oil, liters", Quantity: 1.5}},
			LaborHours: new(0.75), MeterReading: new(184230.4), MeterUnit: &g.truck.MeterUnit,
		},
	}
	if !reflect.DeepEqual(got.Events[1], want) || got.Defect.Status != "open" {
		t.Errorf("recorded %+v, want %+v", got, want)
	}
	got = g.apply(g.mechanic, id, "work", `,"description":"Looked at it"`)
	if w := got.Events[2].Work; !reflect.DeepEqual(w, &api.DefectWork{Parts: []api.DefectPart{}}) {
		t.Errorf("recorded %+v, want no details", w)
	}

	for _, more := range []string{
		``, `,"description":" "`, `,"description":"a\u0000b"`, fmt.Sprintf(`,"description":%q`, strings.Repeat("a", 2001)),
		`,"description":"x","labor_hours":-1`, `,"description":"x","labor_hours":1001`, `,"description":"x","meter_reading":-1`,
		`,"description":"x","parts":[{"name":"","quantity":1}]`, `,"description":"x","parts":[{"name":"Hose","quantity":0}]`,
		`,"description":"x","photo_ids":["` + uuid.NewString() + `"]`,
		`,"description":"x","parts":[` + strings.TrimSuffix(strings.Repeat(`{"name":"Bolt","quantity":1},`, 101), ",") + `]`,
	} {
		wantProblem(t, g.post(g.mechanic, id, "work", 3, more), http.StatusBadRequest, "bad_request")
	}

	// Once it is dealt with, only comments are possible.
	g.force(id, "resolved")
	for _, c := range [][2]string{
		{"work", `,"description":"More"`}, {"severity", `,"severity":"safety"`}, {"assignee", fmt.Sprintf(`,"assignee_id":%q`, g.mechanic.UserID)},
	} {
		wantProblem(t, g.post(g.mechanic, id, c[0], 4, c[1]), http.StatusConflict, "defect_not_pending")
	}
	got = g.apply(g.mechanic, id, "comments", `,"text":"Under warranty"`)
	if last := got.Events[4]; last.Kind != "commented" || *last.Text != "Under warranty" || got.Defect.Status != "resolved" {
		t.Errorf("commented: %+v", got)
	}
	wantProblem(t, g.post(g.mechanic, id, "comments", 5, `,"text":""`), http.StatusBadRequest, "bad_request")
}

// Whatever people do, and in whatever order, the events add up. The helpers check each step.
func TestRandomChangesReplay(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.report(g.truck, "safety").Id
	random := rand.New(rand.NewPCG(27, 27)) //nolint:gosec // the same each time
	for range 150 {
		revision := g.read(id).Defect.Revision
		status := allStatuses[random.IntN(len(allStatuses))]
		choices := [][2]string{
			{"status", fmt.Sprintf(`,"status":%q,"reason":"Because"`, status)}, {"status", fmt.Sprintf(`,"status":%q,"reason":"Because"`, status)},
			{"severity", `,"severity":"minor","reason":"Because"`}, {"severity", `,"severity":"safety"`},
			{"assignee", fmt.Sprintf(`,"assignee_id":%q`, g.mechanic.UserID)}, {"assignee", ""}, {"comments", `,"text":"Hm"`}, {"work", `,"description":"Did it"`},
		}
		i := random.IntN(len(choices))
		if random.IntN(25) == 0 {
			if rec := g.post(g.certifier(), id, "certifications", revision, repaired); rec.Code != http.StatusOK {
				wantProblem(t, rec, http.StatusConflict, "defect_not_pending")
				g.force(id, "closed")
			}
			continue
		}
		if rec := g.post(g.manager, id, choices[i][0], revision, choices[i][1]); rec.Code == http.StatusOK {
			g.replayed(rec, http.StatusOK)
		}
	}
	events := g.read(id).Events
	for _, kind := range []api.DefectEventKind{"status_changed", "severity_changed", "assigned", "commented", "work_recorded"} {
		if !slices.ContainsFunc(events, func(e api.DefectEvent) bool { return e.Kind == kind }) {
			t.Errorf("no event was %s, so this shows too little", kind)
		}
	}
}

func TestCreateDefect(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	truck, photo := g.version.Zones[0].Components[0], newID()
	body := fmt.Sprintf(`{"vehicle_id":%q,"component_id":%q,"severity":"minor","note":" Oil leak ","photo_ids":[%q]}`, g.truck.Id, truck.Id, photo)
	got := g.replayed(send(t, s, g.manager, http.MethodPost, defectsPath, body), http.StatusCreated)
	want := api.Defect{
		Id: got.Defect.Id, Revision: 1, VehicleId: g.truck.Id, ComponentId: &truck.Id, ZoneName: text("Front"), ComponentName: text("Truck"),
		Status: "open", Severity: "minor", ReportedAt: g.clock.Now(), ReportedBy: g.manager.UserID, Note: "Oil leak", PhotoIds: []uuid.UUID{photo},
	}
	if !reflect.DeepEqual(got.Defect, want) || got.Events[0].InspectionId != nil {
		t.Errorf("created %+v, want %+v", got, want)
	}
	if again := g.read(got.Defect.Id); !reflect.DeepEqual(again, got) {
		t.Errorf("read %+v, want %+v", again, got)
	}

	retired := g.add("T-2", "")
	g.change(retired, `{"status":"retired"}`)
	wantProblem(t, send(t, s, g.manager, http.MethodPost, defectsPath, strings.Replace(body, g.truck.Id.String(), retired.Id.String(), 1)), http.StatusConflict, "vehicle_retired")
	for _, bad := range []string{
		`{}`, strings.Replace(body, g.truck.Id.String(), newID().String(), 1), strings.Replace(body, truck.Id.String(), newID().String(), 1),
		strings.Replace(body, "minor", "tiny", 1), strings.Replace(body, " Oil leak ", " ", 1),
	} {
		wantProblem(t, send(t, s, g.manager, http.MethodPost, defectsPath, bad), http.StatusBadRequest, "bad_request")
	}
	if got := g.queue(""); len(got) != 1 {
		t.Errorf("%d defects, want 1", len(got))
	}
}

// paged reads the list with one defect on each page.
func (g garage) paged(order string) []uuid.UUID {
	g.Helper()
	var paged []uuid.UUID
	query := url.Values{"limit": {"1"}, "order": {order}}
	for len(paged) < 10 {
		page := decode[api.DefectList](g.T, send(g.T, g.s, g.manager, http.MethodGet, defectsPath+"?"+query.Encode(), ""), http.StatusOK)
		for _, item := range page.Items {
			if want := g.read(item.Id).Defect; !reflect.DeepEqual(item, want) {
				g.Errorf("listed %+v, want %+v", item, want)
			}
			paged = append(paged, item.Id)
		}
		if page.NextCursor == nil {
			break
		}
		query.Set("cursor", *page.NextCursor)
	}
	return paged
}

func TestListDefects(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	south := addSite(t, s, g.admin, "South")
	trailer := g.add("T-2", "")
	g.change(trailer, fmt.Sprintf(`{"site_id":%q}`, south.Id))
	start := g.clock.Now()
	var made []uuid.UUID
	for _, d := range []struct {
		vehicle  api.Vehicle
		severity string
	}{{g.truck, "minor"}, {trailer, "safety"}, {g.truck, "safety"}, {trailer, "minor"}} {
		made = append(made, g.report(d.vehicle, d.severity).Id)
		g.setClock(g.clock.Now().Add(time.Hour))
	}
	oldMinor, oldSafety, newSafety, newMinor := made[0], made[1], made[2], made[3]
	sub, d := g.broken("Cracked") // signed a minute before it was sent
	g.submit(sub)
	g.apply(g.mechanic, oldMinor, "status", `,"status":"in_progress"`)
	g.apply(g.mechanic, oldMinor, "assignee", fmt.Sprintf(`,"assignee_id":%q`, g.mechanic.UserID))
	g.force(newMinor, "resolved")

	component := g.version.Zones[0].Components[0]
	for query, want := range map[string][]uuid.UUID{
		"":                                                      {oldSafety, newSafety, d.Id, oldMinor, newMinor},
		"status=resolved&status=closed":                         {newMinor},
		"status=open&status=in_progress":                        {oldSafety, newSafety, d.Id, oldMinor},
		"severity=minor":                                        {oldMinor, newMinor},
		"site_id=" + south.Id.String():                          {oldSafety, newMinor},
		"vehicle_id=" + g.truck.Id.String():                     {newSafety, d.Id, oldMinor},
		"component_id=" + component.Id.String():                 {d.Id},
		"assignee_id=" + g.mechanic.UserID.String():             {oldMinor},
		"from=" + start.Add(2*time.Hour).Format(time.RFC3339):   {newSafety, d.Id, newMinor},
		"to=" + start.Add(2*time.Hour).Format(time.RFC3339):     {oldSafety, oldMinor},
		"severity=minor&status=open":                            {},
		"component_name=" + strings.ToUpper(component.Name[1:]): {d.Id},
		"component_name=%25":                                    {},
		"order=most_urgent":                                     {oldSafety, newSafety, d.Id, oldMinor, newMinor},
		"order=newest":                                          {d.Id, newMinor, newSafety, oldSafety, oldMinor},
	} {
		if got := g.queue(query); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", query, got, want)
		}
		if !strings.Contains(query, "status=") {
			counts := decode[api.DefectCounts](t, send(t, s, g.mechanic, http.MethodGet, defectCountsPath+"?"+query, ""), http.StatusOK)
			want := api.DefectCounts{Pending: len(g.queue(query + "&status=open&status=in_progress&status=waiting_parts")), Fixed: len(g.queue(query + "&status=resolved&status=closed"))}
			if counts != want {
				t.Errorf("%s: counted %+v, want %+v", query, counts, want)
			}
		}
	}

	for _, order := range []string{"most_urgent", "newest"} {
		if paged, want := g.paged(order), g.queue("order="+order); !slices.Equal(paged, want) {
			t.Errorf("%s, page by page: %v, want %v", order, paged, want)
		}
	}
	// Lowering the last defect of a page must not hide those after it.
	page := decode[api.DefectList](t, send(t, s, g.manager, http.MethodGet, defectsPath+"?limit=1", ""), http.StatusOK)
	g.apply(g.manager, oldSafety, "severity", `,"severity":"minor","reason":"Only a drip"`)
	if got, want := g.queue("cursor="+*page.NextCursor), []uuid.UUID{newSafety, d.Id, oldMinor, oldSafety, newMinor}; !slices.Equal(got, want) {
		t.Errorf("after lowering the severity: %v, want %v", got, want)
	}

	some := newID().String()
	for _, query := range []string{
		"cursor=" + some, "cursor=safety_x_" + some, "cursor=tiny_1_" + some, "cursor=safety_1_x",
		"cursor=safety_9223372036854775807_" + some, "status=lost", "severity=tiny", "limit=0", "order=random",
	} {
		wantProblem(t, send(t, s, g.manager, http.MethodGet, defectsPath+"?"+query, ""), http.StatusBadRequest, "bad_request")
	}
}

// The list says who certified a defect last, also after someone reopened it.
func TestListLastCertification(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	never := g.report(g.truck, "safety").Id
	id := g.report(g.truck, "minor").Id
	g.apply(g.certifier(), id, "certifications", repaired)
	g.apply(g.manager, id, "status", `,"status":"open","reason":"Out again"`)
	last := g.apply(g.certifier(), id, "certifications", unnecessary+`,"reason":"Only dirt"`).Certifications[1]
	for range 2 {
		items := decode[api.DefectList](t, send(t, s, g.mechanic, http.MethodGet, defectsPath, ""), http.StatusOK).Items
		if len(items) != 2 || items[0].Id != never || items[0].LastCertification != nil || !reflect.DeepEqual(items[1].LastCertification, &last) {
			t.Fatalf("listed %+v, want %+v on the last one", items, last)
		}
		if items[1].Status == api.DefectStatusResolved {
			g.apply(g.manager, id, "status", `,"status":"open","reason":"Out again"`)
		}
	}
}

// A phone's clock can start in 1970, and be corrected to before that.
func TestDefectFromBefore1970(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	sub, early := g.broken("Cracked")
	sub.PhoneTimeAtSync = g.clock.Now().Add(5 * time.Minute)
	sub.Record.Signature.SignedAt = time.Unix(60, 0)
	g.submit(sub)
	late := g.report(g.truck, "safety").Id
	page := decode[api.DefectList](t, send(t, s, g.mechanic, http.MethodGet, defectsPath+"?limit=1", ""), http.StatusOK)
	if page.Items[0].Id != early.Id || page.Items[0].ReportedAt.Year() != 1969 {
		t.Fatalf("the first page is %+v", page)
	}
	if got := g.queue("cursor=" + *page.NextCursor); !slices.Equal(got, []uuid.UUID{late}) {
		t.Errorf("the second page is %v, want %s", got, late)
	}
}

func defectCalls(v api.Vehicle, id uuid.UUID) [][3]string {
	return [][3]string{
		{http.MethodPost, defectsPath, fmt.Sprintf(`{"vehicle_id":%q,"severity":"minor","note":"Leak"}`, v.Id)},
		{http.MethodGet, defectsPath, ""},
		{http.MethodGet, defectCountsPath, ""},
		{http.MethodGet, defectPath(id, ""), ""},
		{http.MethodPost, defectPath(id, "status"), `{"revision":1,"status":"in_progress"}`},
		{http.MethodPost, defectPath(id, "severity"), `{"revision":1,"severity":"safety"}`},
		{http.MethodPost, defectPath(id, "assignee"), `{"revision":1}`},
		{http.MethodPost, defectPath(id, "comments"), `{"revision":1,"text":"Hm"}`},
		{http.MethodPost, defectPath(id, "work"), `{"revision":1,"description":"Did it"}`},
	}
}

func TestDefectAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	calls := defectCalls(g.truck, g.report(g.truck, "minor").Id)
	certifier := g.driver
	certifier.Permissions = []api.Permission{api.PermissionCertifyRepairs}
	for _, c := range calls {
		wantProblem(t, send(t, s, g.driver, c[0], c[1], c[2]), http.StatusForbidden, "forbidden")
		// Whoever can certify a defect can read it, and no more.
		rec := send(t, s, certifier, c[0], c[1], c[2])
		if c[0] != http.MethodGet {
			wantProblem(t, rec, http.StatusForbidden, "forbidden")
		} else if rec.Code != http.StatusOK {
			t.Errorf("%s %s = %d, want 200", c[0], c[1], rec.Code)
		}
	}
	wantProblem(t, send(t, s, g.mechanic, calls[0][0], calls[0][1], calls[0][2]), http.StatusForbidden, "forbidden")
}

func TestDefectsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newGarage(t, s, newFleet(t, s))
	id := dana.report(dana.truck, "minor").Id
	olga := newGarage(t, s, newOtherFleet(t, s))
	before := dana.read(id)
	calls := defectCalls(dana.truck, id)
	wantProblem(t, send(t, s, olga.admin, calls[0][0], calls[0][1], calls[0][2]), http.StatusBadRequest, "bad_request")
	if got := olga.queue(""); len(got) != 0 {
		t.Errorf("another org sees %v", got)
	}
	if got := decode[api.DefectCounts](t, send(t, s, olga.admin, http.MethodGet, defectCountsPath+"?vehicle_id="+dana.truck.Id.String(), ""), http.StatusOK); got != (api.DefectCounts{}) {
		t.Errorf("another org counts %+v", got)
	}
	for _, c := range calls[3:] {
		wantProblem(t, send(t, s, olga.admin, c[0], c[1], c[2]), http.StatusNotFound, "not_found")
	}
	if after := dana.read(id); !reflect.DeepEqual(after, before) {
		t.Errorf("the defect is now %+v", after)
	}
}

func TestDefectHistoryIsLocked(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.report(g.truck, "minor")
	for _, statement := range []string{
		"UPDATE defect_events SET text = text", "DELETE FROM defect_events", "TRUNCATE defect_events",
		"UPDATE defects SET vehicle_id = vehicle_id", "UPDATE defects SET reported_at = reported_at", "DELETE FROM defects", "TRUNCATE defects CASCADE",
	} {
		if _, err := s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
			t.Errorf("%s: %v, want permission denied", statement, err)
		}
	}
}
