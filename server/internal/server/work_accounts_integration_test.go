// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/webhooks"
)

func sendJSON(t *testing.T, s *Server, actor access.Actor, method, target string, body any) *httptest.ResponseRecorder {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return send(t, s, actor, method, target, string(encoded))
}

func (f signInFleet) auditCount(t *testing.T, action string) (n int) {
	t.Helper()
	if err := f.Pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_entries WHERE action = $1", action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSignInWithWorkAccount(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	if meta := decode[api.Meta](t, newClient(t, f.Server).send(http.MethodGet, "/api/v1/meta", nil), http.StatusOK); !meta.WorkAccounts {
		t.Error("the server does not say that it has work accounts")
	}

	browser, to := f.signInAt(t, "return_to=/defects%3Fstatus%3Dopen")
	if to != "/defects?status=open" {
		t.Errorf("came back at %q", to)
	}
	if got := decode[api.Session](t, browser.send(http.MethodGet, sessionPath, nil), http.StatusOK); got.User.Id != f.sam.Id {
		t.Errorf("signed in as %+v", got.User)
	}
	asked := f.provider.asked
	for name, want := range map[string]string{
		"response_type": "code", "client_id": testClientID, "code_challenge_method": "S256", "scope": "openid email",
		"redirect_uri": "https://kilroy.example.com/api/v1/oidc/callback", "prompt": "",
	} {
		if got := asked.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}

	// From now on the subject counts, and no longer the address.
	f.provider.claims = map[string]any{"email": "renamed@example.com", "email_verified": false}
	if browser, _ = f.signInAt(t, ""); browser.want(http.MethodGet, sessionPath, nil, http.StatusOK) == nil {
		t.Error("not signed in")
	}
	if n := f.auditCount(t, "user.work_account_linked"); n != 1 {
		t.Errorf("linked %d times, want once", n)
	}

	// Someone else who gets the address later does not get the account, until an admin unlinks it.
	f.provider.claims = map[string]any{"sub": "another-person"}
	if _, to := f.signInAt(t, ""); to != "/?problem=no_account" {
		t.Errorf("another subject with the address: %q", to)
	}
	path := userPath(f.sam.Id) + "/work-account"
	if rec := send(t, f.Server, f.dana, http.MethodDelete, path, ""); rec.Code != http.StatusNoContent {
		t.Fatalf("unlink = %d: %s", rec.Code, rec.Body)
	}
	browser.wantSignedOut()
	if _, to := f.signInAt(t, ""); to != "/" {
		t.Errorf("after unlinking: %q", to)
	}
	got := decode[api.UserSignIn](t, send(t, f.Server, f.dana, http.MethodGet, userPath(f.sam.Id)+"/sign-in", ""), http.StatusOK)
	if !got.WorkAccount {
		t.Error("the new work account is not linked")
	}
}

// Every answer here must sign nobody in, and link nothing.
func TestWrongProviderAnswers(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	hour := time.Hour
	at := func(d time.Duration) int64 { return f.now.Now().Add(d).Unix() }
	for name, tt := range map[string]struct {
		claims  map[string]any
		problem string
	}{
		"wrong issuer":            {map[string]any{"iss": "https://evil.example.com"}, "failed"},
		"no issuer":               {map[string]any{"iss": nil}, "failed"},
		"wrong audience":          {map[string]any{"aud": "another-client"}, "failed"},
		"no audience":             {map[string]any{"aud": nil}, "failed"},
		"another client's token":  {map[string]any{"aud": []string{testClientID, "other"}, "azp": "other"}, "failed"},
		"wrong nonce":             {map[string]any{"nonce": "another"}, "failed"},
		"no nonce":                {map[string]any{"nonce": nil}, "failed"},
		"expired":                 {map[string]any{"exp": at(-time.Second), "iat": at(-hour)}, "failed"},
		"no expiry":               {map[string]any{"exp": nil}, "failed"},
		"not valid yet":           {map[string]any{"nbf": at(hour)}, "failed"},
		"no subject":              {map[string]any{"sub": nil}, "failed"},
		"unverified address":      {map[string]any{"email_verified": false}, "email_not_verified"},
		"address without a claim": {map[string]any{"email_verified": nil}, "email_not_verified"},
		"unknown address":         {map[string]any{"email": "nobody@example.com"}, "no_account"},
	} {
		f.provider.claims = tt.claims
		browser, to := f.signInAt(t, "return_to=/defects")
		if to != "/defects?problem="+tt.problem {
			t.Errorf("%s leads to %q, want the problem %s", name, to, tt.problem)
		}
		browser.wantSignedOut()
	}
	f.provider.claims = nil
	f.provider.signWith = newKey(t)
	if _, to := f.signInAt(t, ""); to != "/?problem=failed" {
		t.Errorf("wrong signature leads to %q", to)
	}
	f.provider.signWith = nil

	send(t, f.Server, f.dana, http.MethodPatch, userPath(f.sam.Id), `{"active":false}`)
	if _, to := f.signInAt(t, ""); to != "/?problem=no_account" {
		t.Errorf("a deactivated user gets to %q", to)
	}
	if n := f.auditCount(t, "user.work_account_linked"); n != 0 {
		t.Errorf("%d accounts were linked", n)
	}
	send(t, f.Server, f.dana, http.MethodPatch, userPath(f.sam.Id), `{"active":true}`)
	if _, to := f.signInAt(t, ""); to != "/" {
		t.Errorf("the right answer leads to %q", to)
	}
}

func TestVerifiedAddressOutsideTheToken(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	f.provider.claims = map[string]any{"email": nil, "email_verified": nil}
	f.provider.userInfo = map[string]any{"sub": "someone-else", "email": "sam@example.com", "email_verified": true}
	if _, to := f.signInAt(t, ""); to != "/?problem=failed" {
		t.Errorf("user info of someone else leads to %q", to)
	}
	f.provider.userInfo["sub"] = "sam-at-provider"
	f.provider.userInfo["email_verified"] = "true" // as some providers write it
	if _, to := f.signInAt(t, ""); to != "/" {
		t.Errorf("verified user info leads to %q", to)
	}
}

func TestSignInBelongsToOneBrowser(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	begin := func(query string) (client, url.Values) {
		c, to := f.start(t, newClient(t, f.Server), query)
		f.provider.asked = to.Query()
		return c, url.Values{"state": {f.provider.asked.Get("state")}, "code": {"code"}}
	}
	const expired = "/?problem=expired"

	// A link with someone else's state would sign the victim in as the attacker.
	_, answer := begin("")
	if _, to := f.back(t, newClient(t, f.Server), answer); to != expired {
		t.Errorf("another browser gets to %q", to)
	}
	c, answer := begin("")
	if _, to := f.back(t, c, answer); to != "/" {
		t.Errorf("the same browser gets to %q", to)
	}
	if _, to := f.back(t, c, answer); to != expired {
		t.Errorf("the second use leads to %q", to)
	}
	c, answer = begin("")
	f.now.Advance(10 * time.Minute)
	if _, to := f.back(t, c, answer); to != expired {
		t.Errorf("after 10 minutes: %q", to)
	}
	if _, to := f.back(t, newClient(t, f.Server), url.Values{}); to != expired {
		t.Errorf("without a state: %q", to)
	}

	c, answer = begin("")
	answer.Set("iss", "https://evil.example.com")
	if _, to := f.back(t, c, answer); to != "/?problem=failed" {
		t.Errorf("an answer of another issuer leads to %q", to)
	}
	c, answer = begin("")
	if _, to := f.back(t, c, url.Values{"state": answer["state"], "error": {"access_denied"}}); to != "/?problem=cancelled" {
		t.Errorf("cancelling leads to %q", to)
	}

	// Two tabs can be under way at once.
	first, answer := begin("")
	_, to := f.start(t, first, "")
	second := to.Query()
	if _, to := f.back(t, first, answer); to != "/" {
		t.Errorf("the first tab gets to %q", to)
	}
	f.provider.asked = second
	if _, to := f.back(t, first, url.Values{"state": second["state"], "code": {"code"}}); to != "/" {
		t.Errorf("the second tab gets to %q", to)
	}
}

func TestSignInNeverLeadsToAnotherSite(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	for _, page := range []string{
		"https://evil.example.com", "//evil.example.com", `/\evil.example.com`, "/\t/evil.example.com", "javascript:alert(1)", "defects", "/api/v1/oidc/start",
	} {
		if _, to := f.signInAt(t, url.Values{"return_to": {page}}.Encode()); to != "/" {
			t.Errorf("%q leads to %q", page, to)
		}
	}
}

func TestRolesThatNeedAWorkAccount(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	mia := addUser(t, f.Server, f.dana, `{"name":"Mia","email":"mia@example.com","roles":["manager","driver"]}`)
	setPassword(t, f.Server, f.dana, mia.Id, testPassword)
	c := newClient(t, f.Server)
	manager, driver, admin := c.signIn("mia@example.com", testPassword), c.signIn("sam@example.com", testPassword), c.signIn("dana@example.com", testPassword)
	_, phone := c.signInApp("mia@example.com", testPassword)

	f.save(t, api.RoleManager, api.RoleAdmin)
	manager.wantSignedOut()
	c.wantProblem(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: phone.RefreshToken}, http.StatusUnauthorized, "unauthenticated")
	driver.want(http.MethodGet, sessionPath, nil, http.StatusOK)
	admin.want(http.MethodGet, sessionPath, nil, http.StatusOK) // the emergency admin
	credentials := api.Credentials{Email: "mia@example.com", Password: testPassword}
	c.wantProblem(http.MethodPost, sessionPath, credentials, http.StatusForbidden, "work_account_required")
	c.wantProblem(http.MethodPost, appPath, api.AppCredentials{Email: credentials.Email, Password: testPassword, DeviceName: "Pixel"}, http.StatusForbidden, "work_account_required")
	credentials.Password = "wrong" // which must not show that the account exists
	c.wantProblem(http.MethodPost, sessionPath, credentials, http.StatusForbidden, "invalid_credentials")
	c.signIn("dana@example.com", testPassword)

	f.provider.claims = map[string]any{"sub": "mia", "email": "mia@example.com"}
	browser, _ := f.signInAt(t, "")
	browser.want(http.MethodGet, sessionPath, nil, http.StatusOK)

	// A driver who becomes a manager needs one from then on.
	send(t, f.Server, f.dana, http.MethodPatch, userPath(f.sam.Id), `{"roles":["manager"]}`)
	driver.wantSignedOut()
	f.save(t)
	driver.want(http.MethodGet, sessionPath, nil, http.StatusOK)
}

func TestEmergencyAdminStays(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	ada := addUser(t, f.Server, f.dana, `{"name":"Ada","email":"ada@example.com","roles":["admin"]}`) // has no password
	put := func(change func(*api.SignInSettingsChange)) *httptest.ResponseRecorder {
		body := f.change(api.RoleAdmin)
		change(&body)
		return sendJSON(t, f.Server, f.dana, http.MethodPut, settingsPath, body)
	}
	olga := newOtherFleet(t, f.Server)
	for name, id := range map[string]*uuid.UUID{"nobody": nil, "no password": &ada.Id, "no admin": &f.sam.Id, "another org": &olga.UserID} {
		rec := put(func(c *api.SignInSettingsChange) { c.EmergencyAdminId = id })
		if wantProblem(t, rec, http.StatusConflict, "emergency_admin"); t.Failed() {
			t.Fatalf("with %s", name)
		}
	}
	f.save(t, api.RoleAdmin)
	for _, body := range []string{`{"active":false}`, `{"roles":["manager"]}`} {
		wantProblem(t, send(t, f.Server, f.actor(ada), http.MethodPatch, userPath(f.dana.UserID), body), http.StatusConflict, "emergency_admin")
	}
	f.save(t)
	if rec := send(t, f.Server, f.actor(ada), http.MethodPatch, userPath(f.dana.UserID), `{"roles":["manager"]}`); rec.Code != http.StatusOK {
		t.Errorf("without required work accounts = %d: %s", rec.Code, rec.Body)
	}
}

func (f workAccountFleet) actor(u api.User) access.Actor {
	return access.Actor{OrgID: f.dana.OrgID, UserID: u.Id, Roles: u.Roles}
}

func TestSignInSettings(t *testing.T) {
	t.Parallel()
	f := workAccountFleet{signInFleet: newSignInFleet(t)}
	f.provider = newFakeProvider(t, f.now.Now)
	f.Providers = &auth.Providers{HTTP: f.provider.Client()}

	got := decode[api.SignInSettings](t, send(t, f.Server, f.dana, http.MethodGet, settingsPath, ""), http.StatusOK)
	if got.Provider != nil || got.PinOfflineDays != 7 || len(got.WorkAccountRoles) != 0 || got.RedirectUri != "https://kilroy.example.com/api/v1/oidc/callback" {
		t.Errorf("settings at first = %+v", got)
	}
	if _, to := f.start(t, newClient(t, f.Server), "return_to=/tags"); to.String() != "/tags?problem=not_available" {
		t.Errorf("without a provider: %q", to)
	}

	put := func(change func(*api.SignInSettingsChange)) *httptest.ResponseRecorder {
		body := f.change()
		change(&body)
		return sendJSON(t, f.Server, f.dana, http.MethodPut, settingsPath, body)
	}
	for name, change := range map[string]func(*api.SignInSettingsChange){
		"http": func(c *api.SignInSettingsChange) {
			c.Provider.Issuer = strings.Replace(c.Provider.Issuer, "https", "http", 1)
		},
		"no address":      func(c *api.SignInSettingsChange) { c.Provider.Issuer = "" },
		"a query":         func(c *api.SignInSettingsChange) { c.Provider.Issuer += "?a=b" },
		"no client":       func(c *api.SignInSettingsChange) { c.Provider.ClientId = " " },
		"no secret":       func(c *api.SignInSettingsChange) { c.Provider.ClientSecret = nil },
		"too many days":   func(c *api.SignInSettingsChange) { c.PinOfflineDays = 31 },
		"an unknown role": func(c *api.SignInSettingsChange) { c.WorkAccountRoles = []api.Role{"boss"} },
		"a role without provider": func(c *api.SignInSettingsChange) {
			c.Provider, c.WorkAccountRoles, c.EmergencyAdminId = nil, []api.Role{api.RoleAdmin}, &f.dana.UserID
		},
	} {
		if rec := put(change); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d: %s", name, rec.Code, rec.Body)
		}
	}
	wantProblem(t, put(func(c *api.SignInSettingsChange) { c.Provider.Issuer += "/other" }), http.StatusUnprocessableEntity, "provider_unreachable")

	rec := put(func(*api.SignInSettingsChange) {})
	if strings.Contains(rec.Body.String(), testClientSecret) {
		t.Error("the answer has the client secret")
	}
	if got := decode[api.SignInSettings](t, rec, http.StatusOK); got.Provider == nil || got.Provider.Issuer != f.provider.URL {
		t.Errorf("settings = %+v", got)
	}
	// The secret stays if it is left out.
	decode[api.SignInSettings](t, put(func(c *api.SignInSettingsChange) { c.Provider.ClientSecret, c.PinOfflineDays = nil, 0 }), http.StatusOK)
	if _, to := f.signInAt(t, ""); to != "/" {
		t.Errorf("with the earlier secret: %q", to)
	}
	var secrets int
	err := f.Pool.QueryRow(t.Context(), "SELECT count(*) FROM audit_entries WHERE concat(before, after) LIKE '%' || $1 || '%'", testClientSecret).Scan(&secrets)
	if err != nil || secrets != 0 || f.auditCount(t, "sign_in_settings.updated") != 2 {
		t.Errorf("%d audit entries have the secret, %v", secrets, err)
	}

	// A provider that changes while someone signs in is not asked with the old code.
	c, to := f.start(t, newClient(t, f.Server), "")
	put(func(c *api.SignInSettingsChange) { c.Provider = nil })
	if _, end := f.back(t, c, url.Values{"state": {to.Query().Get("state")}, "code": {"code"}}); end != "/?problem=expired" {
		t.Errorf("after the provider was removed: %q", end)
	}
}

func TestProviderInPrivateNetwork(t *testing.T) {
	t.Parallel()
	f := workAccountFleet{signInFleet: newSignInFleet(t)}
	f.provider = newFakeProvider(t, f.now.Now)
	f.Providers = &auth.Providers{HTTP: webhooks.Network{}.Client(true)}
	wantProblem(t, sendJSON(t, f.Server, f.dana, http.MethodPut, settingsPath, f.change()), http.StatusUnprocessableEntity, "provider_unreachable")
}

func TestAppSignsInWithWorkAccount(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	const verifier = "a random text that only the app knows"
	sum := sha256.Sum256([]byte(verifier))
	query := "app_challenge=" + base64.RawURLEncoding.EncodeToString(sum[:])
	code := func() string {
		t.Helper()
		_, to := f.signInAt(t, query)
		code, ok := strings.CutPrefix(to, "kilroy-fleet://work-account?code=")
		if !ok {
			t.Fatalf("the browser gets to %q", to)
		}
		return code
	}
	c := newClient(t, f.Server)
	trade := func(code, verifier string) *httptest.ResponseRecorder {
		return c.send(http.MethodPost, "/api/v1/app-session/work-account", api.WorkAccountCode{Code: code, Verifier: verifier, DeviceName: "Pixel"})
	}
	good := code()
	session := decode[api.AppSession](t, trade(good, verifier), http.StatusOK)
	if session.User.Id != f.sam.Id || session.PinOfflineDays != nil {
		t.Errorf("session = %+v", session)
	}
	c.with("Authorization", "Bearer "+session.AccessToken).want(http.MethodGet, sessionPath, nil, http.StatusOK)
	decode[api.AppSession](t, c.send(http.MethodPost, refreshPath, api.RefreshRequest{RefreshToken: session.RefreshToken}), http.StatusOK)

	wantProblem(t, trade(good, verifier), http.StatusForbidden, "invalid_credentials")
	wantProblem(t, trade(code(), "another app"), http.StatusForbidden, "invalid_credentials")
	late := code()
	f.now.Advance(2 * time.Minute)
	wantProblem(t, trade(late, verifier), http.StatusForbidden, "invalid_credentials")

	f.provider.claims = map[string]any{"sub": "x", "email": "nobody@example.com"}
	if _, to := f.signInAt(t, query); to != "kilroy-fleet://work-account?problem=no_account" {
		t.Errorf("a problem leads to %q", to)
	}
}

func TestStartsAreLimited(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	c := newClient(t, f.Server)
	for range 200 {
		c.want(http.MethodGet, startPath, nil, http.StatusFound)
	}
	if _, to := f.start(t, c, ""); to.String() != "/?problem=too_many_attempts" {
		t.Errorf("start 201 leads to %q", to)
	}
	f.now.Advance(15 * time.Minute)
	f.start(t, c, "")
	var rows int
	if err := f.Pool.QueryRow(t.Context(), "SELECT count(*) FROM work_account_sign_ins").Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d sign-ins are kept, %v, want only the new one", rows, err)
	}
}

func TestSignInEndpointsOfAnotherOrg(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	olga := newOtherFleet(t, f.Server)
	phone := f.enroll(t)
	for _, r := range [][3]string{
		{http.MethodGet, userPath(f.sam.Id) + "/sign-in"},
		{http.MethodPut, userPath(f.sam.Id) + "/pin", `{"driver_code":"D1"}`},
		{http.MethodDelete, userPath(f.sam.Id) + "/pin"},
		{http.MethodDelete, userPath(f.sam.Id) + "/work-account"},
		{http.MethodDelete, phonesPath + "/" + phone.Phone.Id.String()},
	} {
		wantProblem(t, send(t, f.Server, olga, r[0], r[1], r[2]), http.StatusNotFound, "not_found")
	}
	if got := decode[api.SignInSettings](t, send(t, f.Server, olga, http.MethodGet, settingsPath, ""), http.StatusOK); got.Provider != nil {
		t.Errorf("another org sees %+v", got)
	}
	if got := decode[api.EnrolledPhoneList](t, send(t, f.Server, olga, http.MethodGet, phonesPath, ""), http.StatusOK); len(got.Items) != 0 {
		t.Errorf("another org sees %+v", got)
	}
}

func TestCertifyingWithAWorkAccount(t *testing.T) {
	t.Parallel()
	f := newWorkAccountFleet(t)
	send(t, f.Server, f.dana, http.MethodPatch, userPath(f.sam.Id), `{"permissions":["certify_repairs"]}`)
	truck := newYard(t, f.Server, f.dana).add("T-1", "")
	report := func() string {
		body := fmt.Sprintf(`{"vehicle_id":%q,"severity":"minor","note":"Leak"}`, truck.Id)
		return defectPath(decode[api.DefectDetail](t, send(t, f.Server, f.dana, http.MethodPost, defectsPath, body), http.StatusCreated).Defect.Id, "certifications")
	}
	sign := api.NewCertification{Revision: 1, Kind: "repaired", StatementVersion: 1}
	const needed = "work_account_confirmation_needed"
	long := f.now.Now().Add(-time.Hour).Unix()

	// Being signed in at the provider for a while is no proof of who is here now.
	for _, at := range []any{long, nil} {
		f.provider.claims = map[string]any{"auth_time": at}
		browser, _ := f.signInAt(t, "")
		browser.wantProblem(http.MethodPost, report(), sign, http.StatusForbidden, needed)
		browser.wantProblem(http.MethodPost, confirmPath, api.PasswordConfirmation{Password: testPassword}, http.StatusForbidden, "invalid_credentials")
		if _, to := f.signInAt(t, "confirm=true&return_to=/defects/1"); to != "/defects/1?problem=not_confirmed" {
			t.Errorf("a provider that did not ask again leads to %q", to)
		}
	}

	f.provider.claims = nil
	browser, to := f.signInAt(t, "confirm=true&return_to=/defects/1")
	if to != "/defects/1" || f.provider.asked.Get("prompt") != "login" || f.provider.asked.Get("max_age") != "0" {
		t.Errorf("came back at %q after asking for %v", to, f.provider.asked)
	}
	browser.want(http.MethodPost, report(), sign, http.StatusOK)
	f.now.Advance(5*time.Minute + time.Second)
	browser.wantProblem(http.MethodPost, report(), sign, http.StatusForbidden, needed)
}
