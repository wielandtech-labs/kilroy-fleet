// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"fmt"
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
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

const inspectionsPath = "/api/v1/inspections"

// lane is a yard with a truck that has a tag on its front but none on its rear, and a driver.
type lane struct {
	tagged
	version api.TemplateVersion
	truck   api.Vehicle
	tag     api.Tag
	driver  access.Actor
}

func newLane(t *testing.T, s *Server, admin access.Actor) lane {
	t.Helper()
	y := newTagged(t, s, admin)
	page := decode[api.TemplateVersionList](t, send(t, s, admin, http.MethodGet, versionsPath, ""), http.StatusOK)
	truck := y.add("T-1", "")
	tag := y.do(y.create(1)[0], "assign", place(truck, y.front, ""))
	y.setClock(testTime.Add(24 * time.Hour))
	return lane{y, y.version(page.Items[0].Id), truck, tag, y.person("Sam", api.RoleDriver)}
}

// person adds a user with one role.
func (y tagged) person(name string, role api.Role) access.Actor {
	y.Helper()
	body := fmt.Sprintf(`{"name":%q,"email":"%s-%s@example.com","roles":[%q]}`, name, strings.ToLower(name), y.admin.OrgID, role)
	user := addUser(y.T, y.s, y.admin, body)
	return access.Actor{OrgID: y.admin.OrgID, UserID: user.Id, Roles: []api.Role{role}}
}

func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }

func (l lane) address(tag api.Tag) *string { return text(l.s.PublicURL + "/t/" + tag.PublicId) }

func (l lane) scan(zone uuid.UUID, raw *string) api.ZoneScan {
	return api.ZoneScan{Id: newID(), ZoneId: zone, Method: api.ScanMethodQr, Raw: raw, PhoneTime: l.clock.Now().Add(-time.Hour), PhotoIds: []uuid.UUID{}}
}

// finished returns a new inspection of the truck, with no defects and a scan of the front.
func (l lane) finished() api.InspectionSubmission {
	now := l.clock.Now()
	r := api.InspectionRecord{
		Id: newID(), WalkaroundId: newID(), VehicleId: l.truck.Id, TemplateVersionId: l.version.Id,
		Scans: []api.ZoneScan{l.scan(l.front, l.address(l.tag))},
		Signature: api.InspectionSignature{
			Id: newID(), SignerId: l.driver.UserID, SignedAt: now.Add(-time.Minute), Statement: "I inspected this vehicle as recorded above.",
		},
	}
	for _, z := range l.version.Zones {
		for _, c := range z.Components {
			r.Answers = append(r.Answers, api.InspectionAnswer{Id: newID(), ComponentId: c.Id, Result: api.AnswerResultOk})
		}
	}
	return api.InspectionSubmission{Record: r, PhoneTimeAtSync: now}
}

func inspectionPath(id uuid.UUID) string { return inspectionsPath + "/" + id.String() }

func (l lane) put(actor access.Actor, sub api.InspectionSubmission) *httptest.ResponseRecorder {
	l.Helper()
	return send(l.T, l.s, actor, http.MethodPut, inspectionPath(sub.Record.Id), asJSON(l.T, sub))
}

func (l lane) submit(sub api.InspectionSubmission) api.Inspection {
	l.Helper()
	return decode[api.Inspection](l.T, l.put(l.driver, sub), http.StatusOK)
}

func (l lane) list(actor access.Actor, query url.Values) api.InspectionList {
	l.Helper()
	return decode[api.InspectionList](l.T, send(l.T, l.s, actor, http.MethodGet, inspectionsPath+"?"+query.Encode(), ""), http.StatusOK)
}

func ids(list api.InspectionList) []uuid.UUID {
	return each(list.Items, func(i api.InspectionSummary) uuid.UUID { return i.Id })
}

func TestSubmitInspection(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	now := l.clock.Now()

	// The phone's clock is 10 minutes behind.
	behind := 10 * time.Minute
	sub := l.finished()
	sub.PhoneTimeAtSync = now.Add(-behind)
	signed := now.Add(-time.Hour).Add(1234 * time.Nanosecond)
	sub.Record.Signature.SignedAt = signed.In(time.FixedZone("", -6*3600))
	failed := api.ZoneScan{Id: newID(), ZoneId: l.rear, Method: "none", Reason: new(api.NoScanReasonTagMissing), PhoneTime: now, PhotoIds: []uuid.UUID{newID()}}
	sub.Record.Scans = append(sub.Record.Scans, failed)
	sub.Record.Answers[0].Result = "defect"
	sub.Record.Answers[0].Defect = &api.ReportedDefect{Id: newID(), Note: "Left low beam <out> & \"dim\"\u2028", PhotoIds: []uuid.UUID{newID(), newID()}}

	got := l.submit(sub)
	want := api.Inspection{
		Record: sub.Record, RecordSha256: got.RecordSha256, InspectionType: "pre_trip",
		PhoneTimeAtSync: now.Add(-behind), ReceivedAt: now, CompletedAt: signed.Truncate(time.Microsecond).Add(behind), TimeZone: "America/Chicago",
		VerificationLevel: new(api.ScanVerdictUnverified),
		Verdicts: []api.ScanVerdictDetail{
			{ScanId: sub.Record.Scans[0].Id, ScannedAt: now.Add(-time.Hour + behind), Verdict: "basic", Reasons: []string{}, Flags: []string{"clock_skew"}},
			{ScanId: failed.Id, ScannedAt: now, Verdict: "unverified", Reasons: []string{"tag_missing"}, Flags: []string{"clock_skew"}},
		},
		UnscannedZoneIds: []uuid.UUID{}, Amendments: []api.Amendment{},
	}
	want.Record.Signature.SignedAt = signed.Truncate(time.Microsecond)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("submitted\n%+v, want\n%+v", got, want)
	}

	// Anyone who reads it can check the hash.
	rec := send(t, s, l.driver, http.MethodGet, inspectionPath(sub.Record.Id), "")
	if again := decode[api.Inspection](t, rec, http.StatusOK); !reflect.DeepEqual(again, got) {
		t.Errorf("read %+v, want what the submission returned", again)
	}
	raw := decode[struct{ Record jsontext.Value }](t, rec, http.StatusOK).Record
	if err := raw.Canonicalize(); err != nil {
		t.Fatal(err)
	}
	if hash := sha256.Sum256(raw); hex.EncodeToString(hash[:]) != got.RecordSha256 {
		t.Errorf("the record has the hash %x, but record_sha256 is %s", hash, got.RecordSha256)
	}
}

func TestSubmittingTenTimesAtOnce(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	sub := l.finished()
	replies := make(chan string, 10)
	for i := range cap(replies) {
		again := sub
		again.PhoneTimeAtSync = sub.PhoneTimeAtSync.Add(time.Duration(i) * time.Second) // as on a real phone
		go func() {
			rec := l.put(l.driver, again)
			replies <- fmt.Sprint(rec.Code, rec.Body)
		}()
	}
	first := <-replies
	if !strings.HasPrefix(first, "200") {
		t.Fatal(first)
	}
	for range cap(replies) - 1 {
		if reply := <-replies; reply != first {
			t.Errorf("one call returned %s, and another %s", first, reply)
		}
	}
	// Later too, with the lists in another order.
	l.setClock(l.clock.Now().Add(time.Hour))
	slices.Reverse(sub.Record.Answers)
	if rec := l.put(l.driver, sub); fmt.Sprint(rec.Code, rec.Body) != first {
		t.Errorf("an hour later: %d %s", rec.Code, rec.Body)
	}
	for table, want := range map[string]int{
		"walkarounds": 1, "inspections": 1, "zone_scans": 1, "scan_verdicts": 1, "answers": 2, "signatures": 1,
		"audit_entries WHERE action = 'inspection.submitted'": 1,
	} {
		var count int
		if err := s.Pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != want {
			t.Errorf("%s: %d rows, %v, want %d", table, count, err, want)
		}
	}
}

func TestSameIDWithOtherContent(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	sub := l.finished()
	before := l.submit(sub)

	changed := sub
	changed.Record.Answers = slices.Clone(sub.Record.Answers)
	changed.Record.Answers[0].Result = "defect"
	changed.Record.Answers[0].Defect = &api.ReportedDefect{Id: newID(), Note: "Cracked", PhotoIds: []uuid.UUID{}}
	wantProblem(t, l.put(l.driver, changed), http.StatusConflict, "inspection_differs")
	unfinished := sub
	unfinished.Record.Answers = nil
	wantProblem(t, l.put(l.driver, unfinished), http.StatusConflict, "inspection_differs")

	after := decode[api.Inspection](t, send(t, s, l.driver, http.MethodGet, inspectionPath(sub.Record.Id), ""), http.StatusOK)
	if !reflect.DeepEqual(after, before) {
		t.Errorf("the inspection is now %+v, want it unchanged", after)
	}
}

func TestScansNeverStopAnInspection(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	other := l.add("T-2", "")
	more := l.create(3)
	onOther, spare, retired := l.do(more[0], "assign", place(other, l.front, "")), more[1], l.do(more[2], "retire", `{"reason":"Lost"}`)
	l.setClock(l.clock.Now().Add(24 * time.Hour))

	for name, tt := range map[string]struct {
		raw             *string
		verdict, reason string
	}{
		"its own tag":           {l.address(l.tag), "basic", ""},
		"with tap values":       {text(*l.address(l.tag) + "?u=04DE5F1EACC040&n=00003D&c=94EED9EE65337086"), "basic", ""},
		"with bad tap values":   {text(*l.address(l.tag) + "?u=1"), "basic", ""},
		"another host":          {text("https://old.example/t/" + l.tag.PublicId), "basic", ""},
		"another vehicle":       {l.address(onOther), "rejected", "wrong_zone"},
		"in no zone":            {l.address(spare), "rejected", "wrong_zone"},
		"retired":               {l.address(retired), "rejected", "retired_tag"},
		"unknown":               {l.address(api.Tag{PublicId: "aebagbafaydqqcikbmga2dqpca"}), "rejected", "unknown_tag"},
		"not an address":        {text("WIFI:S:Yard;;"), "rejected", "unknown_tag"},
		"nothing":               {text(""), "rejected", "unknown_tag"},
		"what text cannot hold": {text("a\x00b\u2028\U0001F69A"), "rejected", "unknown_tag"},
		"as long as it gets":    {text(strings.Repeat("7", 65000)), "rejected", "unknown_tag"},
	} {
		sub := l.finished()
		sub.Record.Scans[0].Raw = tt.raw
		got := l.submit(sub)
		want := api.ScanVerdictDetail{ScanId: sub.Record.Scans[0].Id, ScannedAt: sub.Record.Scans[0].PhoneTime, Verdict: api.ScanVerdict(tt.verdict), Reasons: []string{}, Flags: []string{}}
		if tt.reason != "" {
			want.Reasons = []string{tt.reason}
		}
		if !reflect.DeepEqual(got.Verdicts, []api.ScanVerdictDetail{want}) || !reflect.DeepEqual(got.Record.Scans[0].Raw, tt.raw) {
			t.Errorf("%s: verdicts %+v for %q, want %+v", name, got.Verdicts, *got.Record.Scans[0].Raw, want)
		}
		if !slices.Equal(got.UnscannedZoneIds, []uuid.UUID{l.rear}) {
			t.Errorf("%s: zones without a scan = %v, want the rear", name, got.UnscannedZoneIds)
		}
	}

	// No scans at all, though both zones require one.
	sub := l.finished()
	sub.Record.Scans = nil
	if got := l.submit(sub); !slices.Equal(got.UnscannedZoneIds, []uuid.UUID{l.front, l.rear}) || len(got.Verdicts) != 0 {
		t.Errorf("without scans: %+v", got)
	}

	// A tag of another org is as unknown as any other.
	olga := newLane(t, s, newOtherFleet(t, s))
	sub = l.finished()
	sub.Record.Scans[0].Raw = olga.address(olga.tag)
	if got := l.submit(sub).Verdicts[0]; !slices.Equal(got.Reasons, []string{"unknown_tag"}) {
		t.Errorf("a tag of another org: %+v", got)
	}
}

// Verdicts depend on where the tag was at the time of the scan, not at sync, and the phone's
// clock does not have to be right.
func TestVerdictsUseTheCorrectedScanTime(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	replaced := l.clock.Now()
	newer := l.create(1)[0]
	l.do(l.tag, "replace", replacement(newer, ""))
	l.setClock(replaced.Add(5 * time.Hour))

	const ahead = 72 * time.Hour
	for _, tt := range []struct {
		tag     api.Tag
		at      time.Time
		verdict string
	}{
		{l.tag, replaced.Add(-time.Microsecond), "basic []"},
		{l.tag, replaced, "rejected [retired_tag]"},
		{newer, replaced.Add(-time.Microsecond), "rejected [wrong_zone]"},
		{newer, replaced, "basic []"},
	} {
		sub := l.finished()
		sub.PhoneTimeAtSync = l.clock.Now().Add(ahead)
		sub.Record.Scans[0].Raw, sub.Record.Scans[0].PhoneTime = l.address(tt.tag), tt.at.Add(ahead)
		v := l.submit(sub).Verdicts[0]
		if got := fmt.Sprint(v.Verdict, " ", v.Reasons); got != tt.verdict {
			t.Errorf("scan at %s: %s, want %s", tt.at, got, tt.verdict)
		}
	}
}

func TestLatestVerdictCounts(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	sub := l.finished()
	scan := l.submit(sub).Verdicts[0].ScanId
	verdict := func() string {
		got := decode[api.Inspection](t, send(t, s, l.driver, http.MethodGet, inspectionPath(sub.Record.Id), ""), http.StatusOK).Verdicts[0]
		return fmt.Sprint(got.Verdict, " ", got.Reasons)
	}
	_, err := s.Pool.Exec(t.Context(), `INSERT INTO scan_verdicts (org_id, scan_id, number, verdict, reasons, judged_at) VALUES ($1, $2, 2, 'rejected', '{replay}', $3)`,
		l.admin.OrgID, scan, testTime)
	if got := verdict(); err != nil || got != "rejected [replay]" {
		t.Errorf("after judging it again: %s, %v", got, err)
	}

	owner, err := pgx.Connect(t.Context(), testdb.URL(s.Pool))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(t.Context()) //nolint:errcheck // the database is dropped anyway
	if _, err := owner.Exec(t.Context(), "DELETE FROM scan_verdicts"); err != nil {
		t.Fatal(err)
	}
	if got := verdict(); got != "pending []" {
		t.Errorf("without a verdict: %s, want pending", got)
	}
}

func TestSubmittedInspectionsAreLocked(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	l.submit(l.finished())
	for table, column := range map[string]string{
		"walkarounds": "driver_id", "inspections": "vehicle_id", "zone_scans": "raw", "scan_verdicts": "verdict",
		"answers": "result", "signatures": "statement", "amendments": "text",
	} {
		for _, statement := range []string{"UPDATE " + table + " SET " + column + " = " + column, "DELETE FROM " + table, "TRUNCATE " + table + " CASCADE"} {
			if _, err := s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
				t.Errorf("%s: %v, want permission denied", statement, err)
			}
		}
	}
}

func TestUnfinishedInspectionIsRefused(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	truck, doors := l.version.Zones[0].Components[0], l.version.Zones[1].Components[0]
	sub := l.finished()
	sub.Record.Answers = sub.Record.Answers[:1]
	sub.Record.Answers[0].Result = "defect"
	sub.Record.Answers[0].Defect = &api.ReportedDefect{Id: newID(), PhotoIds: []uuid.UUID{}}

	rec := l.put(l.driver, sub)
	wantProblem(t, rec, http.StatusUnprocessableEntity, "inspection_unfinished")
	want := []api.MissingFromInspection{
		{ZoneId: l.front, ZoneName: "Front", ComponentId: truck.Id, ComponentName: "Truck", Missing: "note"},
		{ZoneId: l.rear, ZoneName: "Rear", ComponentId: doors.Id, ComponentName: "Doors", Missing: "answer"},
	}
	if got := decode[api.InspectionUnfinishedProblem](t, rec, http.StatusUnprocessableEntity).Missing; !reflect.DeepEqual(got, want) {
		t.Errorf("missing = %+v, want %+v", got, want)
	}
	if got := l.list(l.admin, nil); len(got.Items) != 0 {
		t.Errorf("saved %+v, want nothing", got)
	}

	// Once it is finished, the same ID works.
	sub.Record.Answers[0].Defect.Note = "Cracked"
	sub.Record.Answers = append(sub.Record.Answers, api.InspectionAnswer{Id: newID(), ComponentId: doors.Id, Result: "ok"})
	l.submit(sub)
}

func TestRefusedInspections(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	first := l.finished()
	l.submit(first)
	jo := l.person("Jo", api.RoleDriver)

	for name, tt := range map[string]struct {
		change func(*api.InspectionRecord)
		status int
		code   string
	}{
		"same vehicle again": {func(r *api.InspectionRecord) { r.WalkaroundId = first.Record.WalkaroundId }, http.StatusConflict, "vehicle_already_inspected"},
		"scan ID":            {func(r *api.InspectionRecord) { r.Scans[0].Id = first.Record.Scans[0].Id }, http.StatusConflict, "id_in_use"},
		"answer ID":          {func(r *api.InspectionRecord) { r.Answers[1].Id = first.Record.Answers[1].Id }, http.StatusConflict, "id_in_use"},
		"signature ID":       {func(r *api.InspectionRecord) { r.Signature.Id = first.Record.Signature.Id }, http.StatusConflict, "id_in_use"},
		"signer":             {func(r *api.InspectionRecord) { r.Signature.SignerId = jo.UserID }, http.StatusForbidden, "not_signer"},
		"vehicle":            {func(r *api.InspectionRecord) { r.VehicleId = newID() }, http.StatusNotFound, "not_found"},
		"template":           {func(r *api.InspectionRecord) { r.TemplateVersionId = newID() }, http.StatusNotFound, "not_found"},
		"unknown zone":       {func(r *api.InspectionRecord) { r.Scans[0].ZoneId = newID() }, http.StatusBadRequest, "bad_request"},
	} {
		sub := l.finished()
		tt.change(&sub.Record)
		t.Log(name)
		wantProblem(t, l.put(l.driver, sub), tt.status, tt.code)
	}
	sub := l.finished()
	wantProblem(t, send(t, s, l.driver, http.MethodPut, inspectionPath(newID()), asJSON(t, sub)), http.StatusBadRequest, "bad_request")
	sub.PhoneTimeAtSync = time.Time{}
	wantProblem(t, l.put(l.driver, sub), http.StatusBadRequest, "bad_request")
	wantProblem(t, send(t, s, l.driver, http.MethodPut, inspectionPath(newID()), `{}`), http.StatusBadRequest, "bad_request")

	sub = l.finished()
	sub.Record.WalkaroundId, sub.Record.VehicleId, sub.Record.Signature.SignerId = first.Record.WalkaroundId, l.add("T-2", "").Id, jo.UserID
	wantProblem(t, l.put(jo, sub), http.StatusConflict, "walkaround_taken")

	if got := l.list(l.admin, nil); len(got.Items) != 1 {
		t.Errorf("%d inspections, want only the first", len(got.Items))
	}
}

// A phone that was offline can send a record made before the fleet changed.
func TestInspectionWithOlderData(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	sub := l.finished()
	d := l.draft(l.kind, "pre_trip", nil)
	l.publish(l.save(d, zones(newZone("Cab", newComponent("Horn", allItems...)))))
	l.change(l.truck, `{"status":"retired"}`)
	if got := l.submit(sub); got.Record.TemplateVersionId != l.version.Id || got.Verdicts[0].Verdict != "basic" {
		t.Errorf("submitted %+v", got)
	}
}

// Nobody can sign off a vehicle with the checklist of another kind.
func TestTemplateMustFitTheVehicle(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	trailer := addType(t, s, l.admin, "Trailer")
	towed := l.add("T-2", "")
	l.change(towed, fmt.Sprintf(`{"type_id":%q}`, trailer.Id))
	never := decode[api.Vehicle](t, send(t, s, l.admin, http.MethodPost, vehiclesPath,
		strings.Replace(l.body("T-3", ""), l.kind.Id.String(), trailer.Id.String(), 1)), http.StatusCreated)

	sub := l.finished()
	sub.Record.VehicleId = never.Id
	wantProblem(t, l.put(l.driver, sub), http.StatusBadRequest, "bad_request")
	sub = l.finished()
	sub.Record.VehicleId = towed.Id // which was a tractor when the phone was last online
	l.submit(sub)
}

func TestCompletedAtIsNeverInTheFuture(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	sub := l.finished()
	signed := l.clock.Now().Add(24 * time.Hour) // before the phone's clock was set right
	sub.Record.Signature.SignedAt = signed
	got := l.submit(sub)
	if !got.CompletedAt.Equal(got.ReceivedAt) || !got.Record.Signature.SignedAt.Equal(signed) {
		t.Errorf("completed at %s, received at %s, signed at %s", got.CompletedAt, got.ReceivedAt, got.Record.Signature.SignedAt)
	}
}

// Waiting for another change to the org must not count as an error of the phone's clock.
func TestWaitingDoesNotShiftTimes(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	arrived := l.clock.Now()
	sub := l.finished()
	tx, err := s.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context()) //nolint:errcheck // it is over by then
	if _, err := tx.Exec(t.Context(), "SELECT id FROM orgs WHERE id = $1 FOR UPDATE", l.admin.OrgID); err != nil {
		t.Fatal(err)
	}
	reply := make(chan *httptest.ResponseRecorder, 1)
	go func() { reply <- l.put(l.driver, sub) }()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for waiting := false; !waiting; {
		err := s.Pool.QueryRow(ctx, `SELECT EXISTS (
			SELECT FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid WHERE NOT l.granted AND a.datname = current_database())`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
	}
	l.setClock(arrived.Add(time.Minute))
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := decode[api.Inspection](t, <-reply, http.StatusOK); !got.ReceivedAt.Equal(arrived) || !got.CompletedAt.Equal(sub.Record.Signature.SignedAt) {
		t.Errorf("received at %s and completed at %s, want no shift from %s", got.ReceivedAt, got.CompletedAt, arrived)
	}
}

func TestListInspections(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	jo, trailer := l.person("Jo", api.RoleDriver), l.add("T-2", "")
	now := l.clock.Now()

	// Sent in another order than they were made in. Two were completed at the same moment.
	one, two, three, four := l.finished(), l.finished(), l.finished(), l.finished()
	one.Record.Signature.SignedAt = now.Add(-4 * time.Hour)
	two.Record.Signature.SignedAt = now.Add(-3 * time.Hour)
	three.Record.Signature.SignedAt = now.Add(-3 * time.Hour)
	three.Record.WalkaroundId, three.Record.VehicleId = two.Record.WalkaroundId, trailer.Id
	four.Record.Signature.SignedAt, four.Record.Signature.SignerId = now.Add(-time.Hour), jo.UserID
	decode[api.Inspection](t, l.put(jo, four), http.StatusOK)
	for _, sub := range []api.InspectionSubmission{three, one, two} {
		l.submit(sub)
	}
	first, second, third, fourth := one.Record.Id, two.Record.Id, three.Record.Id, four.Record.Id

	for query, want := range map[string][]uuid.UUID{
		"":                                  {fourth, third, second, first},
		"vehicle_id=" + trailer.Id.String(): {third},
		"driver_id=" + jo.UserID.String():   {fourth},
		"walkaround_id=" + two.Record.WalkaroundId.String():  {third, second},
		"inspection_type=pre_trip":                           {fourth, third, second, first},
		"inspection_type=post_trip":                          {},
		"from=" + now.Add(-3*time.Hour).Format(time.RFC3339): {fourth, third, second},
		"to=" + now.Add(-3*time.Hour).Format(time.RFC3339):   {first},
	} {
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		if got := ids(l.list(l.admin, values)); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", query, got, want)
		}
	}
	want := api.InspectionSummary{
		Id: third, WalkaroundId: two.Record.WalkaroundId, VehicleId: trailer.Id, DriverId: l.driver.UserID, TemplateVersionId: l.version.Id,
		InspectionType: "pre_trip", CompletedAt: now.Add(-3 * time.Hour), ReceivedAt: now,
	}
	if got := l.list(l.admin, nil).Items[1]; got != want {
		t.Errorf("listed %+v, want %+v", got, want)
	}

	var paged []uuid.UUID
	query := url.Values{"limit": {"1"}}
	for {
		page := l.list(l.admin, query)
		paged = append(paged, ids(page)...)
		if page.NextCursor == nil || len(paged) > 4 {
			break
		}
		query.Set("cursor", *page.NextCursor)
	}
	if !slices.Equal(paged, []uuid.UUID{fourth, third, second, first}) {
		t.Errorf("page by page: %v", paged)
	}
	for _, query := range []string{"cursor=" + newID().String(), "inspection_type=nap", "limit=0"} {
		wantProblem(t, send(t, s, l.admin, http.MethodGet, inspectionsPath+"?"+query, ""), http.StatusBadRequest, "bad_request")
	}
}

func TestAmendments(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	manager := l.person("Mia", api.RoleManager)
	sub := l.finished()
	want := l.submit(sub)
	path := inspectionPath(sub.Record.Id)
	for _, actor := range []access.Actor{l.driver, manager} {
		l.setClock(l.clock.Now().Add(time.Minute))
		a := decode[api.Amendment](t, send(t, s, actor, http.MethodPost, path+"/amendments", `{"text":"It was the right one."}`), http.StatusCreated)
		if a.AuthorId != actor.UserID || a.Text != "It was the right one." || !a.CreatedAt.Equal(l.clock.Now()) {
			t.Errorf("added %+v", a)
		}
		want.Amendments = append(want.Amendments, a)
	}
	for _, body := range []string{`{}`, `{"text":" "}`, fmt.Sprintf(`{"text":%q}`, strings.Repeat("a", 2001))} {
		wantProblem(t, send(t, s, manager, http.MethodPost, path+"/amendments", body), http.StatusBadRequest, "bad_request")
	}
	// The record is as it was, and sending it again is still a retry.
	if got := decode[api.Inspection](t, send(t, s, manager, http.MethodGet, path, ""), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("read %+v, want %+v", got, want)
	}
	if got := l.submit(sub); !reflect.DeepEqual(got, want) {
		t.Errorf("sent again: %+v, want %+v", got, want)
	}

	rows, _ := s.Pool.Query(t.Context(), `SELECT action || ' ' || actor_id || ' ' || coalesce(after->>'record_sha256', after->>'amendment_id')
		FROM audit_entries WHERE target_kind = 'inspection' AND target_id = $1 ORDER BY id`, sub.Record.Id)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	entries := []string{
		fmt.Sprintf("inspection.submitted %s %s", l.driver.UserID, want.RecordSha256),
		fmt.Sprintf("inspection.amended %s %s", l.driver.UserID, want.Amendments[0].Id),
		fmt.Sprintf("inspection.amended %s %s", manager.UserID, want.Amendments[1].Id),
	}
	if err != nil || !slices.Equal(got, entries) {
		t.Errorf("audit log = %q, %v, want %q", got, err, entries)
	}
}

func TestInspectionAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	sub := l.finished()
	l.submit(sub)
	path := inspectionPath(sub.Record.Id)
	type call struct{ method, path, body string }
	list, read := call{http.MethodGet, inspectionsPath, ""}, call{http.MethodGet, path, ""}
	put, amend := call{http.MethodPut, path, asJSON(t, sub)}, call{http.MethodPost, path + "/amendments", `{"text":"Note"}`}

	mechanic, manager := l.person("Max", api.RoleMechanic), l.person("Mia", api.RoleManager)
	for _, c := range []call{list, read, put, amend} {
		wantProblem(t, send(t, s, mechanic, c.method, c.path, c.body), http.StatusForbidden, "forbidden")
	}
	wantProblem(t, send(t, s, manager, put.method, put.path, put.body), http.StatusForbidden, "forbidden")
	if got := l.list(manager, nil); len(got.Items) != 1 {
		t.Errorf("a manager sees %+v", got)
	}

	// Drivers see only their own.
	jo := l.person("Jo", api.RoleDriver)
	for _, query := range []url.Values{nil, {"driver_id": {l.driver.UserID.String()}}} {
		if got := l.list(jo, query); len(got.Items) != 0 {
			t.Errorf("another driver sees %+v", got)
		}
	}
	for _, c := range []call{read, amend} {
		wantProblem(t, send(t, s, jo, c.method, c.path, c.body), http.StatusNotFound, "not_found")
	}
	// Nor can they find out that another one exists.
	wantProblem(t, send(t, s, jo, http.MethodGet, inspectionsPath+"?cursor="+sub.Record.Id.String(), ""), http.StatusBadRequest, "bad_request")
	if got := l.list(l.driver, nil); len(got.Items) != 1 {
		t.Errorf("the driver sees %+v", got)
	}
	// Someone who is a manager too sees all of them.
	jo.Roles = append(jo.Roles, api.RoleManager)
	if got := l.list(jo, nil); len(got.Items) != 1 {
		t.Errorf("a driver who is a manager sees %+v", got)
	}
}

func TestInspectionsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newLane(t, s, newFleet(t, s))
	sub := dana.finished()
	want := dana.submit(sub)
	olga := newLane(t, s, newOtherFleet(t, s))
	path := inspectionPath(sub.Record.Id)

	for _, actor := range []access.Actor{olga.admin, olga.driver} {
		wantProblem(t, send(t, s, actor, http.MethodGet, path, ""), http.StatusNotFound, "not_found")
		wantProblem(t, send(t, s, actor, http.MethodPost, path+"/amendments", `{"text":"Note"}`), http.StatusNotFound, "not_found")
		if got := olga.list(actor, nil); len(got.Items) != 0 {
			t.Errorf("another org sees %+v", got)
		}
		stolen := sub
		stolen.Record.Signature.SignerId = actor.UserID
		wantProblem(t, olga.put(actor, stolen), http.StatusNotFound, "not_found")
	}
	// Her own vehicle does not go with Dana's template.
	mixed := olga.finished()
	mixed.Record.TemplateVersionId = dana.version.Id
	wantProblem(t, olga.put(olga.driver, mixed), http.StatusNotFound, "not_found")

	// IDs that another org uses are free, so they give nothing away.
	own := olga.finished()
	own.Record.Id, own.Record.WalkaroundId, own.Record.Scans[0].Id = sub.Record.Id, sub.Record.WalkaroundId, sub.Record.Scans[0].Id
	olga.submit(own)
	if got := decode[api.Inspection](t, send(t, s, dana.driver, http.MethodGet, path, ""), http.StatusOK); !reflect.DeepEqual(got, want) {
		t.Errorf("Dana's inspection is now %+v", got)
	}
}

// Changing a record behind the server's back shows in its hash.
func TestHashShowsTampering(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	l := newLane(t, s, newFleet(t, s))
	sub := l.finished()
	l.submit(sub)
	owner, err := pgx.Connect(t.Context(), testdb.URL(s.Pool))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(t.Context()) //nolint:errcheck // the database is dropped anyway
	if _, err := owner.Exec(t.Context(), "UPDATE signatures SET signed_at = signed_at + interval '1 day'"); err != nil {
		t.Fatal(err)
	}
	got := decode[struct {
		Record jsontext.Value
		Hash   string `json:"record_sha256"`
	}](t, send(t, s, l.driver, http.MethodGet, inspectionPath(sub.Record.Id), ""), http.StatusOK)
	if err := got.Record.Canonicalize(); err != nil {
		t.Fatal(err)
	}
	if hash := sha256.Sum256(got.Record); hex.EncodeToString(hash[:]) == got.Hash {
		t.Error("the hash still matches")
	}
}
