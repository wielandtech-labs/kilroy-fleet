// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build integration

package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/auth"
)

const (
	testClientID     = "kilroy-fleet"
	testClientSecret = "a secret for tests"
	startPath        = "/api/v1/oidc/start"
	settingsPath     = "/api/v1/sign-in-settings"
)

// fakeProvider is an OpenID Connect provider where one person is always signed in.
type fakeProvider struct {
	*httptest.Server
	t   *testing.T
	key *rsa.PrivateKey
	now func() time.Time

	// claims change the ID token of the next sign-in. A nil value leaves one out.
	claims map[string]any
	// signWith is another key than the published one, if it is set.
	signWith *rsa.PrivateKey
	// userInfo is what the provider says outside the token.
	userInfo map[string]any
	// asked is the query with which the browser came last.
	asked url.Values
}

func newFakeProvider(t *testing.T, now func() time.Time) *fakeProvider {
	t.Helper()
	p := &fakeProvider{t: t, key: newKey(t), now: now, claims: map[string]any{}}
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	}
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/keys", "userinfo_endpoint": p.URL + "/userinfo",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: p.key.Public(), KeyID: "1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("GET /userinfo", func(w http.ResponseWriter, _ *http.Request) { answer(w, p.userInfo) })
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if id != testClientID || secret != url.QueryEscape(testClientSecret) || r.FormValue("code") != "code" ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != p.asked.Get("code_challenge") {
			w.WriteHeader(http.StatusBadRequest)
			answer(w, map[string]string{"error": "invalid_grant"})
			return
		}
		answer(w, map[string]any{"access_token": "access", "token_type": "Bearer", "id_token": p.token()})
	})
	p.Server = httptest.NewTLSServer(mux)
	t.Cleanup(p.Close)
	return p
}

func newKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func (p *fakeProvider) token() string {
	claims := map[string]any{
		"iss": p.URL, "aud": testClientID, "sub": "sam-at-provider", "nonce": p.asked.Get("nonce"),
		"iat": p.now().Unix(), "exp": p.now().Add(time.Hour).Unix(),
		"email": "Sam@example.com", "email_verified": true, "auth_time": p.now().Unix(),
	}
	maps.Copy(claims, p.claims)
	maps.DeleteFunc(claims, func(_ string, v any) bool { return v == nil })
	key := p.key
	if p.signWith != nil {
		key = p.signWith
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: key, KeyID: "1"}}, nil)
	if err != nil {
		p.t.Error(err)
		return ""
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		p.t.Error(err)
		return ""
	}
	signed, err := signer.Sign(payload)
	if err != nil {
		p.t.Error(err)
		return ""
	}
	token, err := signed.CompactSerialize()
	if err != nil {
		p.t.Error(err)
	}
	return token
}

type workAccountFleet struct {
	signInFleet
	provider *fakeProvider
}

// newWorkAccountFleet has a provider where Sam is signed in. Nobody has to use it.
func newWorkAccountFleet(t *testing.T) workAccountFleet {
	t.Helper()
	f := workAccountFleet{signInFleet: newSignInFleet(t)}
	f.provider = newFakeProvider(t, f.now.Now)
	f.Providers = &auth.Providers{HTTP: f.provider.Client()}
	f.save(t)
	return f
}

func (f workAccountFleet) change(roles ...api.Role) api.SignInSettingsChange {
	secret := testClientSecret
	change := api.SignInSettingsChange{
		Provider:         &api.WorkAccountProviderChange{Issuer: f.provider.URL, ClientId: testClientID, ClientSecret: &secret},
		WorkAccountRoles: append([]api.Role{}, roles...), PinOfflineDays: 7,
	}
	if len(roles) > 0 {
		change.EmergencyAdminId = &f.dana.UserID
	}
	return change
}

// save makes the roles need a work account.
func (f workAccountFleet) save(t *testing.T, roles ...api.Role) api.SignInSettings {
	t.Helper()
	return decode[api.SignInSettings](t, sendJSON(t, f.Server, f.dana, http.MethodPut, settingsPath, f.change(roles...)), http.StatusOK)
}

// start opens the sign-in in a browser and returns the browser and where it ends up.
func (f workAccountFleet) start(t *testing.T, c client, query string) (client, *url.URL) {
	t.Helper()
	rec := c.want(http.MethodGet, startPath+"?"+query, nil, http.StatusFound)
	cookies := rec.Result().Cookies() //nolint:bodyclose // a recorder's body needs no closing
	if len(cookies) != 1 || cookies[0].Name != signInCookie || cookies[0].SameSite != http.SameSiteLaxMode || !cookies[0].Secure || !cookies[0].HttpOnly {
		t.Fatalf("cookies = %v", cookies)
	}
	to, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return c.with("Cookie", cookies[0].Name+"="+cookies[0].Value), to
}

// back sends the browser from the provider to the callback, and returns where that leads. The
// returned browser has the new session, if there is one.
func (f workAccountFleet) back(t *testing.T, c client, query url.Values) (client, string) {
	t.Helper()
	rec := c.want(http.MethodGet, "/api/v1/oidc/callback?"+query.Encode(), nil, http.StatusFound)
	cookies := rec.Result().Cookies() //nolint:bodyclose // a recorder's body needs no closing
	if len(cookies) == 1 && cookies[0].Name == sessionCookie {
		c = c.with("Cookie", cookies[0].Name+"="+cookies[0].Value)
	}
	return c, rec.Header().Get("Location")
}

// signInAt goes through the whole sign-in and returns where it leads.
func (f workAccountFleet) signInAt(t *testing.T, query string) (client, string) {
	t.Helper()
	c, to := f.start(t, newClient(t, f.Server), query)
	if to.Host != f.provider.Listener.Addr().String() {
		return c, to.String()
	}
	f.provider.asked = to.Query()
	return f.back(t, c, url.Values{"state": {f.provider.asked.Get("state")}, "code": {"code"}, "iss": {f.provider.URL}})
}
