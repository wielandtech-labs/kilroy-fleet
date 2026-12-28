// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"encoding/json"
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

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/db"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/users"
)

const (
	usersPath  = "/api/v1/users"
	peoplePath = "/api/v1/people"
)

var testTime = time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)

func newUserServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t.Output())
	s.Pool = testdb.New(t)
	return s
}

// newFleet adds the server's first org and returns its admin.
func newFleet(t *testing.T, s *Server) access.Actor {
	t.Helper()
	orgID, user, err := s.users().CreateFirst(t.Context(), "Example Freight", users.New{Name: "Dana", Email: "dana@example.com"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return access.Actor{OrgID: orgID, UserID: user.ID, Roles: []api.Role{api.RoleAdmin}}
}

// newOtherFleet adds one more org, which no command can do yet, and returns its admin.
func newOtherFleet(t *testing.T, s *Server) access.Actor {
	t.Helper()
	orgID, userID := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
	q := db.New(s.Pool)
	err := q.InsertOrg(t.Context(), db.InsertOrgParams{ID: orgID, Name: "Other Freight", CreatedAt: testTime})
	if err == nil {
		err = q.InsertUser(t.Context(), db.InsertUserParams{ID: userID, OrgID: orgID, Name: "Olga", Email: "olga@example.com", CreatedAt: testTime})
	}
	if err == nil {
		err = q.InsertUserRoles(t.Context(), db.InsertUserRolesParams{OrgID: orgID, UserID: userID, Roles: []string{"admin"}})
	}
	if err != nil {
		t.Fatal(err)
	}
	return access.Actor{OrgID: orgID, UserID: userID, Roles: []api.Role{api.RoleAdmin}}
}

func send(t *testing.T, s *Server, actor access.Actor, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(access.WithActor(t.Context(), actor), method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status = %d, want %d: %s", rec.Code, status, rec.Body)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func addUser(t *testing.T, s *Server, actor access.Actor, body string) api.User {
	t.Helper()
	return decode[api.User](t, send(t, s, actor, http.MethodPost, usersPath, body), http.StatusCreated)
}

func userPath(id uuid.UUID) string { return usersPath + "/" + id.String() }

func TestUserHoldsSeveralRoles(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)

	got := addUser(t, s, dana, `{"name":" Sam ","email":"Sam@Example.com","roles":["mechanic","driver","manager","admin","driver"],"permissions":["certify_repairs"]}`)
	want := api.User{
		Id: got.Id, Name: "Sam", Email: "sam@example.com", Active: true,
		Roles:       []api.Role{api.RoleAdmin, api.RoleDriver, api.RoleManager, api.RoleMechanic},
		Permissions: []api.Permission{api.PermissionCertifyRepairs},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("created %+v, want %+v", got, want)
	}

	got = decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(got.Id), `{"roles":["mechanic","driver"],"permissions":[]}`), http.StatusOK)
	want.Roles, want.Permissions = []api.Role{api.RoleDriver, api.RoleMechanic}, []api.Permission{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("updated to %+v, want %+v", got, want)
	}

	page := decode[api.UserList](t, send(t, s, dana, http.MethodGet, usersPath, ""), http.StatusOK)
	if len(page.Items) != 2 || !reflect.DeepEqual(page.Items[1], want) || page.NextCursor != nil {
		t.Errorf("list = %+v, want Dana, then %+v", page, want)
	}
}

func TestLastActiveAdminStays(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	newOtherFleet(t, s) // whose admin does not count
	sam := addUser(t, s, dana, `{"name":"Sam","email":"sam@example.com","roles":["admin"]}`)
	decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(sam.Id), `{"active":false}`), http.StatusOK)

	for _, body := range []string{`{"active":false}`, `{"roles":["manager"]}`} {
		wantProblem(t, send(t, s, dana, http.MethodPatch, userPath(dana.UserID), body), http.StatusConflict, "last_admin")
	}
	page := decode[api.UserList](t, send(t, s, dana, http.MethodGet, usersPath, ""), http.StatusOK)
	if u := page.Items[0]; !u.Active || !slices.Equal(u.Roles, []api.Role{api.RoleAdmin}) {
		t.Errorf("refused changes were saved: %+v", u)
	}

	// Once someone else is an active admin, both are allowed.
	decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(sam.Id), `{"active":true}`), http.StatusOK)
	decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(dana.UserID), `{"roles":["manager"],"active":false}`), http.StatusOK)
}

func TestAdminsCannotRemoveEachOtherAtOnce(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	for i := range 5 {
		sam := addUser(t, s, dana, fmt.Sprintf(`{"name":"Sam","email":"sam%d@example.com","roles":["admin"]}`, i))
		statuses := make(chan int, 2)
		for _, id := range []uuid.UUID{dana.UserID, sam.Id} {
			go func() {
				statuses <- send(t, s, dana, http.MethodPatch, userPath(id), `{"active":false}`).Code
			}()
		}
		got := []int{<-statuses, <-statuses}
		slices.Sort(got)
		if !slices.Equal(got, []int{http.StatusOK, http.StatusConflict}) {
			t.Fatalf("statuses = %v, want one 200 and one 409", got)
		}
		// Start the next round with Dana as the only admin.
		decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(dana.UserID), `{"active":true}`), http.StatusOK)
		decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(sam.Id), `{"active":false}`), http.StatusOK)
	}
}

func TestUsersNeedAnAdmin(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	actor := newFleet(t, s)
	actor.Roles = []api.Role{api.RoleManager, api.RoleMechanic, api.RoleDriver}
	wantProblem(t, send(t, s, actor, http.MethodGet, usersPath, ""), http.StatusForbidden, "forbidden")
	wantProblem(t, send(t, s, actor, http.MethodPost, usersPath, `{"name":"Sam","email":"sam@example.com","roles":["admin"]}`), http.StatusForbidden, "forbidden")
	wantProblem(t, send(t, s, actor, http.MethodPatch, userPath(actor.UserID), `{"roles":["admin"]}`), http.StatusForbidden, "forbidden")
}

func TestUsersOfAnotherOrg(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newFleet(t, s), newOtherFleet(t, s)

	wantProblem(t, send(t, s, olga, http.MethodPatch, userPath(dana.UserID), `{"name":"Mine"}`), http.StatusNotFound, "not_found")
	wantProblem(t, send(t, s, olga, http.MethodPatch, userPath(uuid.Must(uuid.NewV7())), `{"name":"Mine"}`), http.StatusNotFound, "not_found")

	sam := addUser(t, s, olga, `{"name":"Sam","email":"sam@example.com","roles":["driver"]}`)
	page := decode[api.UserList](t, send(t, s, olga, http.MethodGet, usersPath, ""), http.StatusOK)
	if len(page.Items) != 2 || page.Items[0].Id != olga.UserID || page.Items[1].Id != sam.Id {
		t.Errorf("Olga sees %+v, want only her own org", page.Items)
	}
	page = decode[api.UserList](t, send(t, s, dana, http.MethodGet, usersPath, ""), http.StatusOK)
	if len(page.Items) != 1 || page.Items[0].Id != dana.UserID || page.Items[0].Name != "Dana" {
		t.Errorf("Dana sees %+v, want only herself, unchanged", page.Items)
	}
}

func TestPeople(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana, olga := newFleet(t, s), newOtherFleet(t, s)
	sam := addUser(t, s, dana, `{"name":"Sam","email":"sam@example.com","roles":["mechanic","driver"],"permissions":["certify_repairs"]}`)
	decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(sam.Id), `{"active":false}`), http.StatusOK)

	// The exact JSON, so that a new field, such as the email address, needs a change here.
	first := fmt.Sprintf(`{"active":true,"id":%q,"name":"Dana","roles":["admin"]}`, dana.UserID)
	second := fmt.Sprintf(`{"active":false,"id":%q,"name":"Sam","roles":["driver","mechanic"]}`, sam.Id)
	other := fmt.Sprintf(`{"active":true,"id":%q,"name":"Olga","roles":["admin"]}`, olga.UserID)
	list := func(actor access.Actor, query string) string {
		t.Helper()
		rec := send(t, s, actor, http.MethodGet, peoplePath+query, "")
		return string(decode[json.RawMessage](t, rec, http.StatusOK))
	}
	wantJSON := func(got, want string) {
		t.Helper()
		var g, w any
		if err := json.Unmarshal([]byte(got), &g); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(want), &w); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("got %s, want %s", got, want)
		}
	}

	for _, role := range []api.Role{api.RoleManager, api.RoleMechanic, api.RoleAdmin} {
		actor := access.Actor{OrgID: dana.OrgID, UserID: dana.UserID, Roles: []api.Role{role}}
		wantJSON(list(actor, ""), `{"items":[`+first+`,`+second+`],"next_cursor":null}`)
	}
	wantJSON(list(olga, ""), `{"items":[`+other+`],"next_cursor":null}`)

	page := decode[api.PersonList](t, send(t, s, dana, http.MethodGet, peoplePath+"?limit=1", ""), http.StatusOK)
	if page.NextCursor == nil {
		t.Fatal("the first of two pages has no cursor")
	}
	wantJSON(list(dana, "?limit=1&cursor="+*page.NextCursor), `{"items":[`+second+`],"next_cursor":null}`)

	driver := access.Actor{
		OrgID: dana.OrgID, UserID: sam.Id, Roles: []api.Role{api.RoleDriver},
		Permissions: []api.Permission{api.PermissionCertifyRepairs}, // which does not help
	}
	wantProblem(t, send(t, s, driver, http.MethodGet, peoplePath, ""), http.StatusForbidden, "forbidden")
}

func TestInvalidUsersAreRefused(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	for _, body := range []string{
		`{`,
		`{}`,
		`{"name":" ","email":"sam@example.com","roles":["driver"]}`,
		`{"name":"Sam\u0000","email":"sam@example.com","roles":["driver"]}`,
		`{"name":"` + strings.Repeat("x", 201) + `","email":"sam@example.com","roles":["driver"]}`,
		`{"name":"Sam","email":"sam","roles":["driver"]}`,
		`{"name":"Sam","email":"Sam <sam@example.com>","roles":["driver"]}`,
		`{"name":"Sam","email":"sam@example.com","roles":[]}`,
		`{"name":"Sam","email":"sam@example.com","roles":["owner"]}`,
		`{"name":"Sam","email":"sam@example.com","roles":["driver"],"permissions":["fly"]}`,
	} {
		rec := send(t, s, dana, http.MethodPost, usersPath, body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST %s = %d, want 400", body, rec.Code)
		}
	}
	taken := `{"name":"Second Dana","email":"DANA@example.com","roles":["driver"]}`
	wantProblem(t, send(t, s, dana, http.MethodPost, usersPath, taken), http.StatusConflict, "email_taken")
	sam := addUser(t, s, dana, `{"name":"Sam","email":"sam@example.com","roles":["driver"]}`)
	wantProblem(t, send(t, s, dana, http.MethodPatch, userPath(sam.Id), `{"email":"dana@example.com"}`), http.StatusConflict, "email_taken")
}

func TestUserPages(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	dana := newFleet(t, s)
	want := []uuid.UUID{dana.UserID}
	for i := range 4 {
		want = append(want, addUser(t, s, dana, fmt.Sprintf(`{"name":"Sam","email":"sam%d@example.com","roles":["driver"]}`, i)).Id)
	}
	var got []uuid.UUID
	target := usersPath + "?limit=2"
	for range 3 {
		page := decode[api.UserList](t, send(t, s, dana, http.MethodGet, target, ""), http.StatusOK)
		for _, u := range page.Items {
			got = append(got, u.Id)
		}
		if page.NextCursor == nil {
			break
		}
		target = usersPath + "?limit=2&cursor=" + *page.NextCursor
	}
	if !slices.Equal(got, want) {
		t.Errorf("pages hold %v, want %v", got, want)
	}
	for _, query := range []string{"?limit=0", "?limit=201", "?limit=x", "?cursor=x"} {
		wantProblem(t, send(t, s, dana, http.MethodGet, usersPath+query, ""), http.StatusBadRequest, "bad_request")
	}
}

type auditRow struct {
	OrgID         uuid.UUID
	At            time.Time
	ActorKind     string
	ActorID       *uuid.UUID
	Action        string
	TargetKind    string
	TargetID      uuid.UUID
	Before, After *string
}

func TestUserChangesAreAudited(t *testing.T) {
	t.Parallel()
	s := newUserServer(t)
	now := clock.NewFake(testTime)
	s.Clock = now
	dana := newFleet(t, s)
	now.Advance(time.Hour)
	sam := addUser(t, s, dana, `{"name":"Sam","email":"sam@example.com","roles":["driver"]}`)
	now.Advance(time.Hour)
	for _, body := range []string{
		`{"name":"Samira","roles":["driver","mechanic"],"permissions":["certify_repairs"]}`,
		`{"name":"Samira"}`, // changes nothing, so it adds no entry
		`{"active":false}`,
		`{"active":true}`,
	} {
		decode[api.User](t, send(t, s, dana, http.MethodPatch, userPath(sam.Id), body), http.StatusOK)
	}
	// A refused change adds no entry.
	wantProblem(t, send(t, s, dana, http.MethodPatch, userPath(dana.UserID), `{"active":false}`), http.StatusConflict, "last_admin")

	rows, _ := s.Pool.Query(t.Context(), `
		SELECT org_id, at, actor_kind, actor_id, action, target_kind, target_id, before::text, after::text
		FROM audit_entries ORDER BY id`)
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[auditRow])
	if err != nil {
		t.Fatal(err)
	}

	// The exact values, so that a new field in the log needs a change here.
	user := func(name, email, active, roles, permissions string) *string {
		v := fmt.Sprintf(`{"name": %q, "email": %q, "roles": [%s], "active": %s, "permissions": [%s]}`, name, email, roles, active, permissions)
		return &v
	}
	org := `{"name": "Example Freight"}`
	created := user("Sam", "sam@example.com", "true", `"driver"`, "")
	active := user("Samira", "sam@example.com", "true", `"driver", "mechanic"`, `"certify_repairs"`)
	inactive := user("Samira", "sam@example.com", "false", `"driver", "mechanic"`, `"certify_repairs"`)
	one, two := testTime.Add(time.Hour), testTime.Add(2*time.Hour)
	want := []auditRow{
		{dana.OrgID, testTime, "command_line", nil, "org.created", "org", dana.OrgID, nil, &org},
		{dana.OrgID, testTime, "command_line", nil, "user.created", "user", dana.UserID, nil, user("Dana", "dana@example.com", "true", `"admin"`, "")},
		{dana.OrgID, one, "user", &dana.UserID, "user.created", "user", sam.Id, nil, created},
		{dana.OrgID, two, "user", &dana.UserID, "user.updated", "user", sam.Id, created, active},
		{dana.OrgID, two, "user", &dana.UserID, "user.deactivated", "user", sam.Id, active, inactive},
		{dana.OrgID, two, "user", &dana.UserID, "user.reactivated", "user", sam.Id, inactive, active},
	}
	if len(got) != len(want) {
		t.Fatalf("found %d entries, want %d", len(got), len(want))
	}
	for i := range want {
		got[i].At = got[i].At.UTC()
		if !reflect.DeepEqual(got[i], want[i]) {
			g, _ := json.Marshal(got[i])
			w, _ := json.Marshal(want[i])
			t.Errorf("entry %d:\n got %s\nwant %s", i, g, w)
		}
	}
}
