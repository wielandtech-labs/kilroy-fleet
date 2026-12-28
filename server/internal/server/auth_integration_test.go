// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/clock"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/testdb"
)

const (
	sessionPath  = "/api/v1/session"
	appPath      = "/api/v1/app-session"
	refreshPath  = "/api/v1/app-session/refresh"
	passwordPath = "/api/v1/password"
	resetPath    = "/api/v1/password/reset"
	devicesPath  = "/api/v1/devices"

	testPassword  = "correct horse battery"
	otherPassword = "staple staple staple"
)

// client sends requests as a browser or the app would, with real credentials.
type client struct {
	t       *testing.T
	h       http.Handler
	headers http.Header
	from    string
}

func newClient(t *testing.T, s *Server) client {
	return client{t: t, h: s.Handler(), headers: http.Header{"User-Agent": {"Test Browser"}}, from: "192.0.2.1:1234"}
}

func (c client) with(name, value string) client {
	c.headers = c.headers.Clone()
	c.headers.Set(name, value)
	return c
}

func (c client) send(method, target string, body any) *httptest.ResponseRecorder {
	c.t.Helper()
	var encoded []byte
	if body != nil {
		var err error
		if encoded, err = json.Marshal(body); err != nil {
			c.t.Fatal(err)
		}
	}
	req := httptest.NewRequestWithContext(c.t.Context(), method, target, bytes.NewReader(encoded))
	req.Header = c.headers.Clone()
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = c.from
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

func (c client) want(method, target string, body any, status int) *httptest.ResponseRecorder {
	c.t.Helper()
	rec := c.send(method, target, body)
	if rec.Code != status {
		c.t.Fatalf("%s %s = %d, want %d: %s", method, target, rec.Code, status, rec.Body)
	}
	return rec
}

func (c client) wantProblem(method, target string, body any, status int, code string) {
	c.t.Helper()
	wantProblem(c.t, c.send(method, target, body), status, code)
}

// signIn returns a browser that is signed in.
func (c client) signIn(email, password string) client {
	c.t.Helper()
	rec := c.want(http.MethodPost, sessionPath, api.Credentials{Email: email, Password: password}, http.StatusOK)
	cookies := rec.Result().Cookies() //nolint:bodyclose // a recorder's body needs no closing
	if len(cookies) != 1 {
		c.t.Fatalf("cookies = %v, want one", cookies)
	}
	return c.with("Cookie", cookies[0].Name+"="+cookies[0].Value)
}

// signInApp returns a phone that is signed in, and its tokens.
func (c client) signInApp(email, password string) (client, api.AppSession) {
	c.t.Helper()
	body := api.AppCredentials{Email: email, Password: password, DeviceName: "Pixel"}
	session := decode[api.AppSession](c.t, c.send(http.MethodPost, appPath, body), http.StatusOK)
	return c.with("Authorization", "Bearer "+session.AccessToken), session
}

func (c client) wantSignedOut() {
	c.t.Helper()
	c.wantProblem(http.MethodGet, sessionPath, nil, http.StatusUnauthorized, "unauthenticated")
}

// setPassword makes a reset link as the admin and uses it.
func setPassword(t *testing.T, s *Server, admin access.Actor, userID uuid.UUID, password string) {
	t.Helper()
	token := resetToken(t, s, admin, userID)
	newClient(t, s).want(http.MethodPost, resetPath, api.PasswordReset{Token: token, NewPassword: password}, http.StatusNoContent)
}

func resetToken(t *testing.T, s *Server, admin access.Actor, userID uuid.UUID) string {
	t.Helper()
	link := decode[api.PasswordResetLink](t, send(t, s, admin, http.MethodPost, userPath(userID)+"/password-reset", ""), http.StatusCreated)
	token, ok := strings.CutPrefix(link.Url, "https://kilroy.example.com/reset-password#token=")
	if !ok || token == "" {
		t.Fatalf("link = %q", link.Url)
	}
	return token
}

type signInFleet struct {
	*Server
	now  *clock.Fake
	dana access.Actor // an admin
	sam  api.User     // a driver
}

// newSignInFleet has two users who can sign in with testPassword.
func newSignInFleet(t *testing.T) signInFleet {
	t.Helper()
	s := newTestServer(t.Output())
	s.Pool = testdb.New(t)
	now := clock.NewFake(testTime)
	s.Clock = now
	dana := newFleet(t, s)
	sam := addUser(t, s, dana, `{"name":"Sam","email":"sam@example.com","roles":["driver"]}`)
	setPassword(t, s, dana, dana.UserID, testPassword)
	setPassword(t, s, dana, sam.Id, testPassword)
	return signInFleet{s, now, dana, sam}
}

func TestDashboardSession(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	c := newClient(t, f.Server)

	rec := c.want(http.MethodPost, sessionPath, api.Credentials{Email: " SAM@example.com ", Password: testPassword}, http.StatusOK)
	header := rec.Header().Get("Set-Cookie")
	for _, part := range []string{"__Host-kilroy_session=", "; Path=/", "; HttpOnly", "; Secure", "; SameSite=Strict"} {
		if !strings.Contains(header, part) {
			t.Errorf("cookie %q lacks %q", header, part)
		}
	}
	if got := decode[api.Session](t, rec, http.StatusOK); got.User.Id != f.sam.Id {
		t.Errorf("signed in as %+v", got.User)
	}

	browser := c.signIn("sam@example.com", testPassword)
	if got := decode[api.Session](t, browser.send(http.MethodGet, sessionPath, nil), http.StatusOK); got.User.Id != f.sam.Id {
		t.Errorf("session = %+v", got.User)
	}
	browser.wantProblem(http.MethodGet, usersPath, nil, http.StatusForbidden, "forbidden")
	browser.with("Sec-Fetch-Site", "cross-site").wantProblem(http.MethodDelete, sessionPath, nil, http.StatusForbidden, "cross_origin")

	// The cookie is not an access token, so it works only where the cross-site check does.
	_, token, _ := strings.Cut(browser.headers.Get("Cookie"), "=")
	c.with("Authorization", "Bearer "+token).wantSignedOut()

	rec = browser.want(http.MethodDelete, sessionPath, nil, http.StatusNoContent)
	if got := rec.Header().Get("Set-Cookie"); !strings.Contains(got, "Max-Age=0") {
		t.Errorf("signing out set the cookie %q, want it removed", got)
	}
	browser.wantSignedOut()
}

func TestDashboardSessionExpires(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	idle := newClient(t, f.Server).signIn("sam@example.com", testPassword)
	busy := newClient(t, f.Server).signIn("sam@example.com", testPassword)
	for range 30*24/20 - 1 {
		f.now.Advance(20 * time.Hour)
		busy.want(http.MethodGet, sessionPath, nil, http.StatusOK)
	}
	idle.wantSignedOut()
	f.now.Advance(20 * time.Hour) // 30 days in all
	busy.wantSignedOut()
}

func TestWrongCredentials(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	addUser(t, f.Server, f.dana, `{"name":"New","email":"new@example.com","roles":["driver"]}`) // has no password yet
	c := newClient(t, f.Server)
	var first string
	for _, body := range []api.Credentials{
		{Email: "sam@example.com", Password: "wrong"},
		{Email: "sam@example.com"},
		{Email: "new@example.com"},
		{Email: "nobody@example.com", Password: testPassword},
		{Email: "sam\x00@example.com", Password: testPassword},
	} {
		rec := c.send(http.MethodPost, sessionPath, body)
		wantProblem(t, rec, http.StatusForbidden, "invalid_credentials")
		if first == "" {
			first = rec.Body.String()
		}
		if rec.Body.String() != first {
			t.Errorf("%s gets %s, which tells it apart from %s", body.Email, rec.Body, first)
		}
	}
	c.wantProblem(http.MethodPost, appPath, api.AppCredentials{Email: "sam@example.com", Password: "wrong", DeviceName: "Pixel"}, http.StatusForbidden, "invalid_credentials")
	c.wantProblem(http.MethodPost, appPath, api.AppCredentials{Email: "sam@example.com", Password: testPassword, DeviceName: " "}, http.StatusBadRequest, "bad_request")
}

func TestSignInLimits(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	attempt := func(c client, email, password string) *httptest.ResponseRecorder {
		return c.send(http.MethodPost, sessionPath, api.Credentials{Email: email, Password: password})
	}

	// By account, from any address, and for an account that does not exist too.
	for _, email := range []string{"sam@example.com", "nobody@example.com"} {
		statuses := make(chan int, 20)
		for i := range 20 {
			c := newClient(t, f.Server)
			c.from = fmt.Sprintf("198.51.100.%d:1", i)
			go func() { statuses <- attempt(c, email, "wrong").Code }()
		}
		refused := 0
		for range 20 {
			if <-statuses == http.StatusTooManyRequests {
				refused++
			}
		}
		if refused != 10 {
			t.Errorf("%s: %d of 20 simultaneous attempts were refused, want 10", email, refused)
		}
	}
	c := newClient(t, f.Server)
	rec := attempt(c, "SAM@example.com", testPassword)
	wantProblem(t, rec, http.StatusTooManyRequests, "too_many_attempts")
	if got := rec.Header().Get("Retry-After"); got != "900" {
		t.Errorf("Retry-After = %q, want 900 seconds", got)
	}
	c.signIn("dana@example.com", testPassword)

	// A reset link clears the account's failures, and so does waiting.
	setPassword(t, f.Server, f.dana, f.sam.Id, testPassword)
	c.signIn("sam@example.com", testPassword)
	f.now.Advance(15 * time.Minute)

	// By address, whichever accounts are tried.
	c.from = "203.0.113.9:1"
	for i := range 50 {
		wantProblem(t, attempt(c, fmt.Sprintf("user%d@example.com", i), "wrong"), http.StatusForbidden, "invalid_credentials")
	}
	wantProblem(t, attempt(c, "dana@example.com", testPassword), http.StatusTooManyRequests, "too_many_attempts")
	newClient(t, f.Server).signIn("dana@example.com", testPassword)
	f.now.Advance(15 * time.Minute)
	c.signIn("dana@example.com", testPassword)
}

func TestSignInLimitBehindProxy(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	fail := func(c client) int {
		return c.send(http.MethodPost, sessionPath, api.Credentials{Email: uuid.NewString() + "@example.com", Password: "wrong"}).Code
	}

	// Without a trusted proxy, making up the header does not help.
	for i := range 51 {
		c := newClient(t, f.Server).with("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", i))
		if got := fail(c); (got == http.StatusTooManyRequests) != (i == 50) {
			t.Fatalf("attempt %d = %d", i+1, got)
		}
	}
	f.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("192.0.2.1/32")}
	if got := fail(newClient(t, f.Server).with("X-Forwarded-For", "198.51.100.1")); got != http.StatusForbidden {
		t.Errorf("another client of the proxy = %d, want 403", got)
	}
	if got := fail(newClient(t, f.Server).with("X-Forwarded-For", "192.0.2.1")); got != http.StatusForbidden {
		t.Errorf("a request from the proxy itself = %d, want 403", got)
	}
}

func TestRefreshTokensRotate(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	c := newClient(t, f.Server)
	phone, first := c.signInApp("sam@example.com", testPassword)
	c.signInApp("sam@example.com", testPassword)
	phone.want(http.MethodGet, sessionPath, nil, http.StatusOK)

	f.now.Advance(time.Hour)
	phone.wantSignedOut() // the access token expired
	refresh := func(token string) *httptest.ResponseRecorder {
		return c.send(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: token})
	}
	second := decode[api.AppSession](t, refresh(first.RefreshToken), http.StatusOK)
	if second.User.Id != f.sam.Id || !second.AccessTokenExpiresAt.Equal(f.now.Now().Add(time.Hour)) {
		t.Errorf("refreshed session = %+v", second)
	}
	third := decode[api.AppSession](t, refresh(second.RefreshToken), http.StatusOK)
	c.with("Authorization", "Bearer "+second.AccessToken).wantSignedOut()
	phone = c.with("Authorization", "Bearer "+third.AccessToken)
	phone.want(http.MethodGet, sessionPath, nil, http.StatusOK)

	// Any old token, not only the last one, ends the session for everyone who has it.
	wantProblem(t, refresh(first.RefreshToken), http.StatusUnauthorized, "unauthenticated")
	phone.wantSignedOut()
	wantProblem(t, refresh(third.RefreshToken), http.StatusUnauthorized, "unauthenticated")

	// Sam's other phone stays signed in.
	devices := decode[api.DeviceList](t, send(t, f.Server, f.dana, http.MethodGet, devicesPath+"?user_id="+f.sam.Id.String(), ""), http.StatusOK)
	if len(devices.Items) != 1 {
		t.Errorf("devices = %+v, want only the other phone", devices.Items)
	}

	for _, token := range []string{"", ".", "x", "x.y", third.AccessToken} {
		wantProblem(t, refresh(token), http.StatusUnauthorized, "unauthenticated")
	}
}

func TestSimultaneousRefreshHasOneWinner(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	c := newClient(t, f.Server)
	_, session := c.signInApp("sam@example.com", testPassword)
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() {
			results <- c.send(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: session.RefreshToken})
		}()
	}
	statuses := []int{(<-results).Code, (<-results).Code}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{http.StatusOK, http.StatusUnauthorized}) {
		t.Errorf("statuses = %v, want one 200 and one 401", statuses)
	}
}

func TestRefreshTokenExpires(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	c := newClient(t, f.Server)
	_, session := c.signInApp("sam@example.com", testPassword)
	f.now.Advance(89 * 24 * time.Hour)
	session = decode[api.AppSession](t, c.send(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: session.RefreshToken}), http.StatusOK)
	f.now.Advance(90 * 24 * time.Hour)
	c.wantProblem(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: session.RefreshToken}, http.StatusUnauthorized, "unauthenticated")
}

func TestDeactivatingEndsSessions(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	c := newClient(t, f.Server)
	browser := c.signIn("sam@example.com", testPassword)
	phone, session := c.signInApp("sam@example.com", testPassword)
	token := resetToken(t, f.Server, f.dana, f.sam.Id)

	set := func(body string) {
		t.Helper()
		decode[api.User](t, send(t, f.Server, f.dana, http.MethodPatch, userPath(f.sam.Id), body), http.StatusOK)
	}
	wantEnded := func() {
		t.Helper()
		browser.wantSignedOut()
		phone.wantSignedOut()
		c.wantProblem(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: session.RefreshToken}, http.StatusUnauthorized, "unauthenticated")
		c.wantProblem(http.MethodPost, resetPath, api.PasswordReset{Token: token, NewPassword: otherPassword}, http.StatusBadRequest, "invalid_reset_link")
	}
	set(`{"active":false}`)
	wantEnded()
	c.wantProblem(http.MethodPost, sessionPath, api.Credentials{Email: "sam@example.com", Password: testPassword}, http.StatusForbidden, "invalid_credentials")
	wantProblem(t, send(t, f.Server, f.dana, http.MethodPost, userPath(f.sam.Id)+"/password-reset", ""), http.StatusConflict, "user_inactive")

	set(`{"active":true}`)
	wantEnded()
	browser = c.signIn("sam@example.com", testPassword)

	// Role changes count from the next request too.
	set(`{"roles":["admin"]}`)
	browser.want(http.MethodGet, usersPath, nil, http.StatusOK)
}

func TestResetLink(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	c := newClient(t, f.Server)
	browser := c.signIn("sam@example.com", testPassword)
	reset := func(token, password string) *httptest.ResponseRecorder {
		return c.send(http.MethodPost, resetPath, api.PasswordReset{Token: token, NewPassword: password})
	}

	replaced := resetToken(t, f.Server, f.dana, f.sam.Id)
	token := resetToken(t, f.Server, f.dana, f.sam.Id)
	browser.want(http.MethodGet, sessionPath, nil, http.StatusOK) // a link alone changes nothing
	wantProblem(t, reset(replaced, otherPassword), http.StatusBadRequest, "invalid_reset_link")
	for _, password := range []string{"", "eleven char", strings.Repeat("x", 129)} {
		wantProblem(t, reset(token, password), http.StatusBadRequest, "bad_request")
	}
	if rec := reset(token, otherPassword); rec.Code != http.StatusNoContent {
		t.Fatalf("reset = %d: %s", rec.Code, rec.Body)
	}
	wantProblem(t, reset(token, otherPassword), http.StatusBadRequest, "invalid_reset_link")
	browser.wantSignedOut()
	c.wantProblem(http.MethodPost, sessionPath, api.Credentials{Email: "sam@example.com", Password: testPassword}, http.StatusForbidden, "invalid_credentials")
	c.signIn("sam@example.com", otherPassword)

	token = resetToken(t, f.Server, f.dana, f.sam.Id)
	f.now.Advance(24 * time.Hour)
	wantProblem(t, reset(token, testPassword), http.StatusBadRequest, "invalid_reset_link")
}

func TestChangePassword(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	c := newClient(t, f.Server)
	browser, other := c.signIn("sam@example.com", testPassword), c.signIn("sam@example.com", testPassword)
	token := resetToken(t, f.Server, f.dana, f.sam.Id)

	browser.wantProblem(http.MethodPut, passwordPath, api.PasswordChange{CurrentPassword: "wrong", NewPassword: otherPassword}, http.StatusForbidden, "invalid_credentials")
	browser.wantProblem(http.MethodPut, passwordPath, api.PasswordChange{CurrentPassword: testPassword, NewPassword: "short"}, http.StatusBadRequest, "bad_request")
	browser.want(http.MethodPut, passwordPath, api.PasswordChange{CurrentPassword: testPassword, NewPassword: otherPassword}, http.StatusNoContent)

	browser.want(http.MethodGet, sessionPath, nil, http.StatusOK)
	other.wantSignedOut()
	c.wantProblem(http.MethodPost, resetPath, api.PasswordReset{Token: token, NewPassword: testPassword}, http.StatusBadRequest, "invalid_reset_link")
	c.signIn("sam@example.com", otherPassword)

	for range 10 {
		browser.wantProblem(http.MethodPut, passwordPath, api.PasswordChange{CurrentPassword: "wrong", NewPassword: testPassword}, http.StatusForbidden, "invalid_credentials")
	}
	browser.wantProblem(http.MethodPut, passwordPath, api.PasswordChange{CurrentPassword: otherPassword, NewPassword: testPassword}, http.StatusTooManyRequests, "too_many_attempts")
}

func TestDevices(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	c := newClient(t, f.Server)
	browser := c.signIn("sam@example.com", testPassword)
	f.now.Advance(time.Minute)
	phone, _ := c.signInApp("sam@example.com", testPassword)
	danas := c.signIn("dana@example.com", testPassword)

	list := func(c client, query string) api.DeviceList {
		t.Helper()
		return decode[api.DeviceList](t, c.send(http.MethodGet, devicesPath+query, nil), http.StatusOK)
	}
	got := list(phone, "").Items
	want := []api.Device{
		{Id: got[0].Id, Kind: api.DeviceKindBrowser, Name: "Test Browser", SignedInAt: testTime, LastSeenAt: testTime},
		{Id: got[1].Id, Kind: api.DeviceKindApp, Name: "Pixel", SignedInAt: testTime.Add(time.Minute), LastSeenAt: testTime.Add(time.Minute), Current: true},
	}
	if !slices.Equal(got, want) {
		t.Errorf("devices = %+v, want %+v", got, want)
	}
	first := list(danas, "?limit=1&user_id="+f.sam.Id.String())
	if len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := list(danas, "?limit=1&user_id="+f.sam.Id.String()+"&cursor="+*first.NextCursor)
	if len(second.Items) != 1 || second.Items[0].Id != want[1].Id || second.NextCursor != nil {
		t.Errorf("second page = %+v", second)
	}

	// Sam may not touch Dana's devices, but Dana may touch Sam's.
	danasID := list(danas, "").Items[0].Id
	browser.wantProblem(http.MethodGet, devicesPath+"?user_id="+f.dana.UserID.String(), nil, http.StatusForbidden, "forbidden")
	browser.wantProblem(http.MethodDelete, devicesPath+"/"+danasID.String(), nil, http.StatusForbidden, "forbidden")
	danas.want(http.MethodDelete, devicesPath+"/"+want[1].Id.String(), nil, http.StatusNoContent)
	phone.wantSignedOut()
	browser.want(http.MethodDelete, devicesPath+"/"+want[0].Id.String(), nil, http.StatusNoContent)
	browser.wantSignedOut()
	danas.wantProblem(http.MethodDelete, devicesPath+"/"+want[0].Id.String(), nil, http.StatusNotFound, "not_found")
}

func TestSignInRecordsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	olga := newOtherFleet(t, f.Server)
	browser := newClient(t, f.Server).signIn("sam@example.com", testPassword)
	device := decode[api.DeviceList](t, browser.send(http.MethodGet, devicesPath, nil), http.StatusOK).Items[0]

	for _, request := range [][2]string{
		{http.MethodGet, devicesPath + "?user_id=" + f.sam.Id.String()},
		{http.MethodDelete, devicesPath + "/" + device.Id.String()},
		{http.MethodPost, userPath(f.sam.Id) + "/password-reset"},
	} {
		wantProblem(t, send(t, f.Server, olga, request[0], request[1], ""), http.StatusNotFound, "not_found")
	}
	browser.want(http.MethodGet, sessionPath, nil, http.StatusOK)
}

func TestLargeBodyIsRefused(t *testing.T) {
	t.Parallel()
	f := newSignInFleet(t)
	newClient(t, f.Server).wantProblem(http.MethodPost, sessionPath,
		api.Credentials{Email: "sam@example.com", Password: strings.Repeat("x", maxBody)}, http.StatusBadRequest, "bad_request")
}

func TestSecretsStayOutOfDatabaseAuditAndLogs(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	s := newTestServer(&out)
	s.Pool = testdb.New(t)
	dana := newFleet(t, s)
	c := newClient(t, s)
	token := resetToken(t, s, dana, dana.UserID)
	c.want(http.MethodPost, resetPath, api.PasswordReset{Token: token, NewPassword: testPassword}, http.StatusNoContent)
	browser := c.signIn("dana@example.com", testPassword)
	phone, session := c.signInApp("dana@example.com", testPassword)
	browser.want(http.MethodPut, passwordPath, api.PasswordChange{CurrentPassword: testPassword, NewPassword: otherPassword}, http.StatusNoContent)
	phone.wantSignedOut()
	phone, session2 := c.signInApp("dana@example.com", otherPassword)
	device := decode[api.DeviceList](t, phone.send(http.MethodGet, devicesPath, nil), http.StatusOK).Items[0]
	phone.want(http.MethodDelete, devicesPath+"/"+device.Id.String(), nil, http.StatusNoContent)
	_, session3 := c.signInApp("dana@example.com", otherPassword) // stays in the database
	pending := resetToken(t, s, dana, dana.UserID)

	stored := out.String()
	for _, table := range []string{"users", "sessions", "password_resets", "audit_entries"} {
		rows, _ := s.Pool.Query(t.Context(), "SELECT x::text FROM "+table+" x")
		lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(lines) == 0 {
			t.Fatalf("read %s: %d rows, %v", table, len(lines), err)
		}
		stored += strings.Join(lines, "\n")
	}
	_, cookie, _ := strings.Cut(browser.headers.Get("Cookie"), "=")
	for _, secret := range []string{
		testPassword, otherPassword, token, pending, cookie,
		session.AccessToken, session.RefreshToken, session2.AccessToken, session3.AccessToken, session3.RefreshToken,
	} {
		if strings.Contains(stored, secret) {
			t.Errorf("found the secret %q", secret)
		}
	}

	rows, _ := s.Pool.Query(t.Context(), "SELECT action FROM audit_entries ORDER BY id")
	actions, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{
		"org.created", "user.created", "user.password_reset_issued", "user.password_reset",
		"user.password_changed", "device.revoked", "user.password_reset_issued",
	}
	if err != nil || !slices.Equal(actions, want) {
		t.Errorf("audited %q (%v), want %q", actions, err, want)
	}
}
