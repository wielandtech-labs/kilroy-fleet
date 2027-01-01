// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/audit"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
)

const auditPath = "/api/v1/audit-log"

// auditLog returns all entries that the filter leaves, page by page.
func auditLog(t *testing.T, s *Server, actor access.Actor, limit int, filter url.Values) []api.AuditEntry {
	t.Helper()
	query := url.Values{"limit": {fmt.Sprint(limit)}}
	for name, values := range filter {
		query[name] = values
	}
	var all []api.AuditEntry
	for {
		page := decode[api.AuditLog](t, send(t, s, actor, http.MethodGet, auditPath+"?"+query.Encode(), ""), http.StatusOK)
		if len(page.Items) > limit {
			t.Fatalf("a page has %d entries, want at most %d", len(page.Items), limit)
		}
		all = append(all, page.Items...)
		if page.NextCursor == nil {
			return all
		}
		query.Set("cursor", *page.NextCursor)
	}
}

// An admin finds who issued a PIN, changed a role or lowered the severity of a defect.
func TestAuditLogSaysWhoDidWhat(t *testing.T) {
	t.Parallel()
	s, _ := newPhotoServer(t)
	dana := newFleet(t, s)
	g := newGarage(t, s, dana)
	d := g.report(g.truck, "safety")
	g.apply(g.manager, d.Id, "severity", `,"severity":"minor","reason":"Only a drip"`)
	decode[api.TemporaryPin](t, send(t, s, dana, http.MethodPut, userPath(g.driver.UserID)+"/pin", `{"driver_code":"S1"}`), http.StatusOK)
	decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(g.driver.UserID), `{"roles":["driver","manager"]}`), http.StatusOK)

	for action, want := range map[string]struct {
		actor, record uuid.UUID
		kind          api.AuditRecordKind
		vehicle       *uuid.UUID
		before, after []string
	}{
		"user.pin_issued":         {actor: dana.UserID, record: g.driver.UserID, kind: "user", after: []string{`"driver_code":"S1"`}},
		"user.updated":            {actor: dana.UserID, record: g.driver.UserID, kind: "user", before: []string{`"roles":["driver"]`}, after: []string{`"roles":["driver","manager"]`}},
		"defect.severity_changed": {actor: g.manager.UserID, record: d.Id, kind: "defect", vehicle: &g.truck.Id, before: []string{`"severity":"safety"`}, after: []string{`"severity":"minor"`, `"reason":"Only a drip"`}},
	} {
		found := auditLog(t, s, dana, 50, url.Values{"action": {action}, "record_id": {want.record.String()}, "actor_id": {want.actor.String()}})
		if len(found) != 1 {
			t.Errorf("%s: %d entries, want 1", action, len(found))
			continue
		}
		e := found[0]
		if e.ActorKind != "user" || *e.ActorId != want.actor || e.RecordKind != want.kind || e.RecordId != want.record || string(e.Action) != action {
			t.Errorf("%s: entry = %+v", action, e)
		}
		if (e.VehicleId == nil) != (want.vehicle == nil) || e.VehicleId != nil && *e.VehicleId != *want.vehicle {
			t.Errorf("%s: vehicle = %v, want %v", action, e.VehicleId, want.vehicle)
		}
		for _, side := range []struct {
			got  any
			want []string
		}{{e.Before, want.before}, {e.After, want.after}} {
			for _, part := range side.want {
				if got := asJSON(t, side.got); !strings.Contains(got, part) {
					t.Errorf("%s: %s lacks %s", action, got, part)
				}
			}
		}
	}

	// The vehicle of an inspection's entry is known even if the entry does not name it.
	sub := g.finished()
	g.submit(sub)
	decode[any](t, send(t, s, dana, http.MethodPost, inspectionPath(sub.Record.Id)+"/amendments", `{"text":"Test"}`), http.StatusCreated)
	for _, e := range auditLog(t, s, dana, 50, url.Values{"record_id": {sub.Record.Id.String()}}) {
		if e.VehicleId == nil || *e.VehicleId != g.truck.Id {
			t.Errorf("%s: vehicle = %v, want %s", e.Action, e.VehicleId, g.truck.Id)
		}
	}
	if found := auditLog(t, s, dana, 50, url.Values{"actor_kind": {"command_line"}}); len(found) != 2 {
		t.Errorf("the command line has %d entries, want 2 from setting up", len(found))
	}
}

// Entries of one moment, and some that were written later but are about an earlier one.
func TestAuditLogPagesAndTimes(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	start := time.Date(2026, 12, 20, 5, 0, 0, 0, time.UTC)
	tx, err := s.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	record := newID()
	for _, hours := range []int{2, 0, 1, 1, 1, 3, 1} {
		err := audit.Write(t.Context(), tx, audit.Entry{
			OrgID: dana.OrgID, Actor: audit.System, Action: "site.updated", Target: audit.Target{Kind: "site", ID: record}, At: start.Add(time.Duration(hours) * time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}

	about := url.Values{"record_id": {record.String()}}
	whole := auditLog(t, s, dana, 50, about)
	var hours []int
	for _, e := range whole {
		hours = append(hours, int(e.At.Sub(start).Hours()))
	}
	if want := []int{3, 2, 1, 1, 1, 1, 0}; !slices.Equal(hours, want) {
		t.Errorf("hours = %v, want %v", hours, want)
	}
	for _, limit := range []int{1, 2, 3, 7} {
		if got := auditLog(t, s, dana, limit, about); asJSON(t, got) != asJSON(t, whole) {
			t.Errorf("pages of %d give %+v, want %+v", limit, got, whole)
		}
	}
	// The same moment in another time zone.
	about.Set("from", "2026-12-20T01:00:00-05:00")
	about.Set("until", "2026-12-20T02:00:00-05:00")
	if got := auditLog(t, s, dana, 2, about); asJSON(t, got) != asJSON(t, whole[2:6]) {
		t.Errorf("between the times: %+v, want %+v", got, whole[2:6])
	}
}

func TestAuditLogRefusesBadFilters(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newFleet(t, s), newOtherFleet(t, s)
	addUser(t, s, olga, `{"name":"Otto","email":"otto@example.com","roles":["driver"]}`)
	foreign := auditLog(t, s, olga, 50, nil)[0].Id
	for _, query := range []string{
		"action=user.praised", "actor_kind=robot", "actor_id=1", "record_id=1", "from=yesterday", "until=12", "limit=0", "limit=201",
		"cursor=1", "cursor=" + newID().String(), "cursor=" + foreign.String(),
	} {
		wantProblem(t, send(t, s, dana, http.MethodGet, auditPath+"?"+query, ""), http.StatusBadRequest, "bad_request")
	}
}

func TestAuditLogAccess(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newFleet(t, s), newOtherFleet(t, s)
	sam := addUser(t, s, dana, `{"name":"Sam","email":"sam@example.com","roles":["driver"]}`)
	for _, role := range []api.Role{api.RoleManager, api.RoleMechanic, api.RoleDriver} {
		actor := access.Actor{OrgID: dana.OrgID, UserID: sam.Id, Roles: []api.Role{role}, Permissions: []api.Permission{api.PermissionCertifyRepairs}}
		wantProblem(t, send(t, s, actor, http.MethodGet, auditPath, ""), http.StatusForbidden, "forbidden")
	}
	if len(auditLog(t, s, dana, 50, nil)) == 0 {
		t.Error("the admin sees nothing")
	}
	for _, filter := range []url.Values{nil, {"actor_id": {dana.UserID.String()}}, {"record_id": {sam.Id.String()}}} {
		if found := auditLog(t, s, olga, 50, filter); len(found) != 0 {
			t.Errorf("another org sees with %v: %+v", filter, found)
		}
	}
}

// Uses every kind of secret that the server gives out or takes, and looks for it in the whole log.
func TestAuditLogHoldsNoSecrets(t *testing.T) {
	t.Parallel()
	f := newPINFleet(t)
	s, dana := f.Server, f.dana
	s.WebhookNetwork = localNetwork
	token := resetToken(t, s, dana, f.sam.Id)
	newClient(t, s).want(http.MethodPost, resetPath, api.PasswordReset{Token: token, NewPassword: otherPassword}, http.StatusNoContent)
	_, app := newClient(t, s).signInApp("sam@example.com", otherPassword)
	hook := decode[api.CreatedWebhook](t, send(t, s, dana, http.MethodPost, webhooksPath, webhookBody("https://127.0.0.1/hook-path-secret", "defect.reported")), http.StatusCreated)
	pending := resetToken(t, s, dana, f.sam.Id)
	temporary := f.issue(t, f.sam.Id, "S1").Pin

	log := asJSON(t, auditLog(t, s, dana, 200, nil))
	for _, action := range []string{"user.pin_issued", "user.pin_chosen", "phone.enrolled", "user.password_reset", "webhook.created"} {
		if !strings.Contains(log, `"`+action+`"`) {
			t.Errorf("the log lacks %s, so this test proves nothing about it", action)
		}
	}
	// IDs hold random digits, which could be those of a PIN.
	log = idOrHash.ReplaceAllString(log, "*")
	for name, secret := range map[string]string{
		"PIN": testPIN, "temporary PIN": temporary, "password": otherPassword, "used reset token": token, "reset token": pending,
		"phone secret": f.secret, "access token": app.AccessToken, "refresh token": app.RefreshToken,
		"webhook secret": hook.Secret, "webhook path": "hook-path-secret", "password hash": "$argon2",
	} {
		if secret == "" || strings.Contains(strings.ToLower(log), strings.ToLower(secret)) {
			t.Errorf("the log holds the %s, or there is none", name)
		}
	}
}

// An entry that the API cannot name would be missing from the filters and have no text.
func TestUnknownActionIsNotWritten(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	tx, err := s.Pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(t.Context()) //nolint:errcheck // nothing to save
	for _, e := range []audit.Entry{
		{Action: "user.praised", Target: audit.Target{Kind: "user"}},
		{Action: "user.updated", Target: audit.Target{Kind: "person"}},
	} {
		e.OrgID, e.Actor, e.Target.ID, e.At = dana.OrgID, audit.User(dana.UserID), dana.UserID, testTime
		if err := audit.Write(t.Context(), tx, e); err == nil {
			t.Errorf("%s of a %s was written", e.Action, e.Target.Kind)
		}
	}
	if found, err := audit.List(t.Context(), db.New(s.Pool), dana.OrgID, audit.Filter{}, uuid.Nil, 50); err != nil || len(found) != 2 {
		t.Errorf("entries = %d, %v; want the 2 from setting up", len(found), err)
	}
}
