// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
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
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/defects"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

const (
	repaired    = `,"kind":"repaired","statement_version":1`
	unnecessary = `,"kind":"repair_unnecessary","statement_version":1`

	statementsPath = "/api/v1/certification-statements"
	confirmPath    = "/api/v1/password/confirm"
)

func (g garage) check(id, certification uuid.UUID) *httptest.ResponseRecorder {
	g.Helper()
	return send(g.T, g.s, g.manager, http.MethodGet, defectPath(id, "certifications/"+certification.String()+"/check"), "")
}

// owner runs a statement as the database's owner, whom nothing stops.
func (g garage) owner(sql string, args ...any) {
	g.Helper()
	conn, err := pgx.Connect(g.Context(), testdb.URL(g.s.Pool))
	if err != nil {
		g.Fatal(err)
	}
	defer conn.Close(g.Context()) //nolint:errcheck // the database is dropped anyway
	tag, err := conn.Exec(g.Context(), sql, args...)
	if err != nil {
		g.Fatalf("%s: %v", sql, err)
	}
	if tag.RowsAffected() == 0 {
		g.Fatalf("%s changed nothing", sql)
	}
}

func TestCertify(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	statements := decode[api.CertificationStatements](t, send(t, s, g.driver, http.MethodGet, statementsPath, ""), http.StatusOK).Statements

	for i, kind := range []string{repaired, unnecessary + `,"reason":" Only dirt "`} {
		sub, d := g.broken("Cracked")
		g.submit(sub)
		g.apply(g.mechanic, d.Id, "work", `,"description":"Cleaned","labor_hours":0.1`)
		got := g.apply(g.certifier(), d.Id, "certifications", kind)

		c := got.Certifications[0]
		want := api.Certification{
			Id: c.Id, Revision: 2, Kind: statements[i].Kind, Statement: statements[i].Text, StatementVersion: 1,
			SignerId: g.mechanic.UserID, SignedAt: g.clock.Now(), RecordSha256: c.RecordSha256,
		}
		if want.Kind == api.CertificationKindRepairUnnecessary {
			want.Reason = text("Only dirt")
		}
		if len(got.Certifications) != 1 || !reflect.DeepEqual(c, want) {
			t.Errorf("certified %+v, want %+v", got.Certifications, want)
		}
		event := api.DefectEvent{
			Number: 3, Kind: "status_changed", ActorId: &g.mechanic.UserID, At: g.clock.Now(), Status: new(api.DefectStatusResolved),
			PhotoIds: []uuid.UUID{}, CertificationId: &c.Id,
		}
		if got.Defect.Status != "resolved" || !reflect.DeepEqual(got.Events[2], event) {
			t.Errorf("the defect is %+v, and the event %+v, want %+v", got.Defect, got.Events[2], event)
		}
		if again := g.read(d.Id); !reflect.DeepEqual(again, got) {
			t.Errorf("read %+v, want %+v", again, got)
		}

		// Anyone can calculate the hash from what the check returns.
		rec := g.check(d.Id, c.Id)
		check := decode[api.CertificationCheck](t, rec, http.StatusOK)
		if !check.Matches || check.RecordSha256 != c.RecordSha256 || !reflect.DeepEqual(check.Record.Events, got.Events[:2]) {
			t.Errorf("checked: %+v", check)
		}
		raw := decode[struct{ Record jsontext.Value }](t, g.check(d.Id, c.Id), http.StatusOK).Record
		if err := raw.Canonicalize(); err != nil {
			t.Fatal(err)
		}
		if hash := sha256.Sum256(raw); hex.EncodeToString(hash[:]) != c.RecordSha256 {
			t.Errorf("the record %s does not have the hash %s", raw, c.RecordSha256)
		}
		if got := g.count(fmt.Sprintf(`audit_entries WHERE action = 'defect.certified' AND target_id = '%s' AND actor_id = '%s'
			AND after->>'record_sha256' = '%s'`, d.Id, g.mechanic.UserID, c.RecordSha256)); got != 1 {
			t.Errorf("%d audit entries, want 1", got)
		}
	}
}

func TestRefusedCertifications(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.report(g.truck, "safety").Id
	before := g.read(id)
	for _, more := range []string{
		"", `,"kind":"ignored","statement_version":1`, unnecessary, unnecessary + `,"reason":" "`, repaired + `,"reason":"New hose"`,
		unnecessary + `,"reason":"a\u0000b"`, unnecessary + fmt.Sprintf(`,"reason":%q`, strings.Repeat("a", 2001)),
	} {
		wantProblem(t, g.post(g.certifier(), id, "certifications", 1, more), http.StatusBadRequest, "bad_request")
	}
	for _, version := range []string{"0", "2"} {
		more := strings.Replace(repaired, "1", version, 1)
		wantProblem(t, g.post(g.certifier(), id, "certifications", 1, more), http.StatusConflict, "statement_changed")
	}
	wantProblem(t, g.post(g.certifier(), id, "certifications", 2, repaired), http.StatusConflict, "defect_changed")

	// The password was entered never, too long ago, or in the future of a clock that was set back.
	for _, at := range []time.Time{{}, g.clock.Now().Add(-5*time.Minute - time.Second), g.clock.Now().Add(time.Second)} {
		actor := g.certifier()
		actor.ConfirmedAt = at
		wantProblem(t, g.post(actor, id, "certifications", 1, repaired), http.StatusForbidden, "confirmation_needed")
	}
	if after := g.read(id); !reflect.DeepEqual(after, before) {
		t.Errorf("the defect is now %+v", after)
	}

	g.force(id, "resolved")
	wantProblem(t, g.post(g.certifier(), id, "certifications", 2, repaired), http.StatusConflict, "defect_not_pending")
	g.force(id, "closed")
	wantProblem(t, g.post(g.certifier(), id, "certifications", 3, repaired), http.StatusConflict, "defect_not_pending")
	if got := g.count("certifications"); got != 1 {
		t.Errorf("%d certifications, want 1", got)
	}
}

func TestOnlyOneOfTwoCertificationsCounts(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.report(g.truck, "safety").Id
	replies := make(chan *httptest.ResponseRecorder, 5)
	for range cap(replies) {
		go func() { replies <- g.post(g.certifier(), id, "certifications", 1, repaired) }()
	}
	saved := 0
	for range cap(replies) {
		if rec := <-replies; rec.Code == http.StatusOK {
			saved++
		} else {
			wantProblem(t, rec, http.StatusConflict, "defect_changed")
		}
	}
	if got := g.read(id); saved != 1 || len(got.Certifications) != 1 || len(got.Events) != 2 {
		t.Errorf("%d were saved, and the defect is %+v", saved, got)
	}
}

func TestReopeningKeepsCertifications(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.report(g.truck, "safety").Id
	first := g.apply(g.certifier(), id, "certifications", repaired).Certifications[0]
	reopened := g.apply(g.manager, id, "status", `,"status":"open","reason":"Leaks again"`)
	if reopened.Defect.Status != "open" || !reflect.DeepEqual(reopened.Certifications, []api.Certification{first}) {
		t.Errorf("reopened to %+v", reopened)
	}
	g.force(id, "resolved")
	g.force(id, "closed")
	g.apply(g.manager, id, "status", `,"status":"open","reason":"And again"`)
	got := g.apply(g.certifier(), id, "certifications", unnecessary+`,"reason":"Spilled coffee"`)
	if len(got.Certifications) != 3 || !reflect.DeepEqual(got.Certifications[0], first) {
		t.Fatalf("certifications %+v, want three with the first unchanged", got.Certifications)
	}
	for _, c := range got.Certifications {
		if check := decode[api.CertificationCheck](t, g.check(id, c.Id), http.StatusOK); !check.Matches || len(check.Record.Events) != c.Revision {
			t.Errorf("checked: %+v", check)
		}
	}
}

// TestEveryStatusChange shows that the status endpoint cannot resolve a defect. This shows
// that no other code can either, because the database refuses it.
func TestOnlyCertificationsResolve(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id, other := g.report(g.truck, "safety").Id, g.report(g.truck, "safety").Id
	used := g.apply(g.certifier(), other, "certifications", repaired).Certifications[0].Id
	g.apply(g.manager, other, "status", `,"status":"open","reason":"Leaks again"`)

	const insert = `INSERT INTO defect_events (org_id, defect_id, number, kind, at, status, photo_ids, certification_id)
		VALUES ($1, $2, $3, 'status_changed', now(), $4, '{}', $5)`
	for name, c := range map[string]struct {
		defect        uuid.UUID
		number        int
		status        string
		certification *uuid.UUID
		code          string
	}{
		"no certification":              {id, 2, "resolved", nil, "23514"},
		"unknown certification":         {id, 2, "resolved", new(newID()), "23503"},
		"that of another defect":        {id, 2, "resolved", &used, "23503"},
		"one that was used before":      {other, 4, "resolved", &used, "23503"},
		"certification without resolve": {id, 2, "in_progress", &used, "23514"},
	} {
		_, err := s.Pool.Exec(t.Context(), insert, g.admin.OrgID, c.defect, c.number, c.status, c.certification)
		if pgErr, ok := err.(*pgconn.PgError); !ok || pgErr.Code != c.code { //nolint:errorlint // pgx returns it as it is
			t.Errorf("%s: %v, want the code %s", name, err, c.code)
		}
	}
}

func TestCertificationsAreLocked(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	g.force(g.report(g.truck, "minor").Id, "resolved")
	for _, statement := range []string{"UPDATE certifications SET statement = statement", "DELETE FROM certifications", "TRUNCATE certifications CASCADE"} {
		if _, err := s.Pool.Exec(t.Context(), statement); !isPermissionDenied(err) {
			t.Errorf("%s: %v, want permission denied", statement, err)
		}
	}
}

func TestCheckShowsTampering(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	trailer := g.add("T-2", "")
	for _, change := range []string{
		"UPDATE certifications SET statement = 'I looked at it' WHERE defect_id = $1",
		"UPDATE certifications SET statement_version = 2 WHERE defect_id = $1",
		"UPDATE certifications SET reason = 'Because' WHERE defect_id = $1",
		"UPDATE certifications SET kind = 'repaired', reason = NULL WHERE defect_id = $1",
		"UPDATE certifications SET signed_at = signed_at + interval '1 microsecond' WHERE defect_id = $1",
		fmt.Sprintf("UPDATE certifications SET signer_id = '%s' WHERE defect_id = $1", g.manager.UserID),
		"UPDATE certifications SET record_sha256 = sha256('x') WHERE defect_id = $1",
		fmt.Sprintf("UPDATE defects SET vehicle_id = '%s' WHERE id = $1", trailer.Id),
		"UPDATE defects SET component_name = 'Horn' WHERE id = $1",
		"UPDATE defects SET zone_name = 'Rear' WHERE id = $1",
		"UPDATE defects SET reported_at = reported_at + interval '1 day' WHERE id = $1",
		"UPDATE defect_events SET text = 'Fine' WHERE defect_id = $1 AND number = 1",
		"UPDATE defect_events SET photo_ids = '{}' WHERE defect_id = $1 AND number = 1",
		"UPDATE defect_events SET work = jsonb_set(work, '{labor_hours}', '9') WHERE defect_id = $1 AND number = 2",
		"UPDATE defect_events SET severity = 'minor' WHERE defect_id = $1 AND number = 1",
		"DELETE FROM defect_events WHERE defect_id = $1 AND number = 2",
	} {
		sub, d := g.broken("Cracked")
		g.submit(sub)
		g.apply(g.mechanic, d.Id, "work", `,"description":"Cleaned","labor_hours":0.1`)
		c := g.apply(g.certifier(), d.Id, "certifications", unnecessary+`,"reason":"Only dirt"`).Certifications[0]
		// What happens later is not part of what was signed.
		g.apply(g.manager, d.Id, "status", `,"status":"open","reason":"Look again"`)
		g.apply(g.manager, d.Id, "severity", `,"severity":"minor","reason":"Small"`)
		if !decode[api.CertificationCheck](t, g.check(d.Id, c.Id), http.StatusOK).Matches {
			t.Fatal("an untouched record does not match")
		}
		g.owner(change, d.Id)
		if decode[api.CertificationCheck](t, g.check(d.Id, c.Id), http.StatusOK).Matches {
			t.Errorf("still matches after %s", change)
		}
	}
}

// Not parallel, because it changes the wording for the whole program.
func TestCertificationKeepsItsWording(t *testing.T) { //nolint:paralleltest // see above
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	old, next := g.report(g.truck, "safety").Id, g.report(g.truck, "safety").Id
	before := g.apply(g.certifier(), old, "certifications", repaired)

	original := defects.Statements
	defer func() { defects.Statements = original }()
	defects.Statements = slices.Clone(original)
	defects.Statements[0].Version, defects.Statements[0].Text = 2, "I fixed it."

	if got := g.read(old); !reflect.DeepEqual(got, before) || got.Certifications[0].Statement != original[0].Text {
		t.Errorf("after the wording changed: %+v, want %+v", got, before)
	}
	if !decode[api.CertificationCheck](t, g.check(old, before.Certifications[0].Id), http.StatusOK).Matches {
		t.Error("the old signature no longer matches")
	}
	// Someone whose page still shows the old text cannot sign the new one unseen.
	wantProblem(t, g.post(g.certifier(), next, "certifications", 1, repaired), http.StatusConflict, "statement_changed")
	got := g.apply(g.certifier(), next, "certifications", strings.Replace(repaired, "1", "2", 1)).Certifications[0]
	if got.Statement != "I fixed it." || got.StatementVersion != 2 {
		t.Errorf("certified %+v", got)
	}
}

func TestCertificationAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	g := newGarage(t, s, newFleet(t, s))
	id := g.report(g.truck, "minor").Id
	for _, actor := range []access.Actor{g.mechanic, g.manager, g.admin, g.driver} {
		actor.ConfirmedAt = g.clock.Now()
		wantProblem(t, g.post(actor, id, "certifications", 1, repaired), http.StatusForbidden, "forbidden")
	}
	c := g.apply(g.certifier(), id, "certifications", repaired).Certifications[0]
	wantProblem(t, send(t, s, g.driver, http.MethodGet, defectPath(id, "certifications/"+c.Id.String()+"/check"), ""), http.StatusForbidden, "forbidden")

	// The role does not matter, only the permission.
	for _, actor := range []access.Actor{g.driver, g.admin} {
		actor.Permissions, actor.ConfirmedAt = []api.Permission{api.PermissionCertifyRepairs}, g.clock.Now()
		g.apply(actor, g.report(g.truck, "minor").Id, "certifications", repaired)
	}
}

func TestCertificationsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newGarage(t, s, newFleet(t, s))
	olga := newGarage(t, s, newOtherFleet(t, s))
	pending, done, own := dana.report(dana.truck, "minor").Id, dana.report(dana.truck, "minor").Id, olga.report(olga.truck, "minor").Id
	c := dana.apply(dana.certifier(), done, "certifications", repaired).Certifications[0].Id
	olga.force(own, "resolved")
	wantProblem(t, olga.post(olga.certifier(), pending, "certifications", 1, repaired), http.StatusNotFound, "not_found")
	for _, id := range []uuid.UUID{done, own} {
		wantProblem(t, olga.check(id, c), http.StatusNotFound, "not_found")
	}
	wantProblem(t, dana.check(pending, c), http.StatusNotFound, "not_found")
	if got := dana.read(pending); len(got.Events) != 1 {
		t.Errorf("the defect is now %+v", got)
	}
}

// Goes through real sign-in, unlike the tests above.
func TestCertifyingNeedsARecentPassword(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	send(t, f.Server, f.dana, http.MethodPatch, userPath(f.dana.UserID), `{"permissions":["certify_repairs"]}`)
	y := newYard(t, f.Server, f.dana)
	truck := y.add("T-1", "")
	report := func() string {
		body := fmt.Sprintf(`{"vehicle_id":%q,"severity":"minor","note":"Leak"}`, truck.Id)
		return defectPath(decode[api.DefectDetail](t, send(t, f.Server, f.dana, http.MethodPost, defectsPath, body), http.StatusCreated).Defect.Id, "certifications")
	}
	sign := api.NewCertification{Revision: 1, Kind: "repaired", StatementVersion: 1}

	browser := newClient(t, f.Server).signIn("dana@example.com", testPassword)
	phone, session := newClient(t, f.Server).signInApp("dana@example.com", testPassword)
	f.now.Advance(5 * time.Minute)
	browser.want(http.MethodPost, report(), sign, http.StatusOK) // signing in counts
	f.now.Advance(time.Second)
	path := report()
	browser.wantProblem(http.MethodPost, path, sign, http.StatusForbidden, "confirmation_needed")
	browser.wantProblem(http.MethodPost, confirmPath, api.PasswordConfirmation{Password: "wrong"}, http.StatusForbidden, "invalid_credentials")
	browser.wantProblem(http.MethodPost, path, sign, http.StatusForbidden, "confirmation_needed")

	// Only the device where it was entered counts, and new tokens are no password.
	browser.want(http.MethodPost, confirmPath, api.PasswordConfirmation{Password: testPassword}, http.StatusNoContent)
	phone.wantProblem(http.MethodPost, path, sign, http.StatusForbidden, "confirmation_needed")
	session = decode[api.AppSession](t, phone.send(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: session.RefreshToken}), http.StatusOK)
	phone = phone.with("Authorization", "Bearer "+session.AccessToken)
	phone.wantProblem(http.MethodPost, path, sign, http.StatusForbidden, "confirmation_needed")
	browser.want(http.MethodPost, path, sign, http.StatusOK)
	phone.want(http.MethodPost, confirmPath, api.PasswordConfirmation{Password: testPassword}, http.StatusNoContent)
	phone.want(http.MethodPost, report(), sign, http.StatusOK)

	// Guessing is limited, together with signing in.
	for range 10 {
		browser.wantProblem(http.MethodPost, confirmPath, api.PasswordConfirmation{Password: "wrong"}, http.StatusForbidden, "invalid_credentials")
	}
	browser.wantProblem(http.MethodPost, confirmPath, api.PasswordConfirmation{Password: testPassword}, http.StatusTooManyRequests, "too_many_attempts")
}

// A password that is replaced while it is being checked must not count.
func TestConfirmingAnOldPassword(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	newClient(t, f.Server).signIn("dana@example.com", testPassword)
	q := db.New(f.Pool)
	var id uuid.UUID
	if err := f.Pool.QueryRow(t.Context(), "SELECT id FROM sessions").Scan(&id); err != nil {
		t.Fatal(err)
	}
	row, err := q.GetPassword(t.Context(), db.GetPasswordParams{OrgID: f.dana.OrgID, ID: f.dana.UserID})
	if err != nil {
		t.Fatal(err)
	}
	for hash, want := range map[string]int64{*row.PasswordHash: 1, "another hash": 0} {
		got, err := q.ConfirmSession(t.Context(), db.ConfirmSessionParams{Now: f.now.Now(), OrgID: f.dana.OrgID, ID: id, PasswordHash: hash})
		if err != nil || got != want {
			t.Errorf("confirmed %d sessions, %v, want %d", got, err, want)
		}
	}
}
