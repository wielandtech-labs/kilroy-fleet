// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// placeholderID is an ID in the path of an operation.
var placeholderID = regexp.MustCompile(`\{\w+_id\}`)

// operations returns every operation in the API definition by its name, as in "GET /api/v1/users".
func operations(t *testing.T) map[string]*openapi3.Operation {
	t.Helper()
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]*openapi3.Operation{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			all[method+" "+path] = op
		}
	}
	return all
}

// Walks the API definition. A new operation is closed to everyone, and fails this test,
// until it has a rule. Public ones must say so in both places.
func TestOperationsHaveAccessRules(t *testing.T) {
	h := newTestServer(io.Discard).Handler()
	defined := operations(t)
	for name, op := range defined {
		method, path, _ := strings.Cut(name, " ")
		rule, ok := rules[name]
		if !ok {
			t.Errorf("%s declares no access rule", name)
			continue
		}
		if public := len(*op.Security) == 0; public != rule.IsPublic() {
			t.Errorf("%s: public in the API definition is %v, but in its rule %v", name, public, rule.IsPublic())
		}
		if rule.IsPublic() {
			continue
		}
		target := placeholderID.ReplaceAllString(path, "01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3")
		query := url.Values{}
		for _, p := range op.Parameters { // without the required ones, the answer is 400
			if p.Value.In == "query" && p.Value.Required {
				value := "x"
				if schema := p.Value.Schema.Value; schema.Type.Is(openapi3.TypeInteger) {
					value = strconv.Itoa(int(*schema.Min))
				}
				query.Set(p.Value.Name, value)
			}
		}
		target += "?" + query.Encode()
		wantProblem(t, do(t, h, method, target), http.StatusUnauthorized, "unauthenticated")

		// Someone without any role stands for every role that a rule does not name.
		if nobody := (access.Actor{}); !rule.Allows(nobody) {
			req := httptest.NewRequestWithContext(access.WithActor(t.Context(), nobody), method, target, nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			wantProblem(t, rec, http.StatusForbidden, "forbidden")
		}
	}
	for name := range rules {
		if defined[name] == nil {
			t.Errorf("%s has a rule, but is not in the API definition", name)
		}
	}
}

func TestOperationWithoutRuleIsClosed(t *testing.T) {
	const name = "GET /api/v1/users"
	saved := rules[name]
	delete(rules, name)
	defer func() { rules[name] = saved }()

	req := httptest.NewRequestWithContext(access.WithActor(t.Context(), access.Actor{Roles: []api.Role{api.RoleAdmin}}), http.MethodGet, "/api/v1/users", nil)
	rec := httptest.NewRecorder()
	newTestServer(io.Discard).Handler().ServeHTTP(rec, req)
	wantProblem(t, rec, http.StatusForbidden, "forbidden")
}

func TestOtherSitesAreRefused(t *testing.T) {
	h := newTestServer(io.Discard).Handler()
	for _, header := range [][2]string{
		{"Sec-Fetch-Site", "cross-site"},
		{"Sec-Fetch-Site", "same-site"}, // another subdomain
		{"Origin", "https://evil.example"},
	} {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/session", nil)
		req.Header.Set(header[0], header[1])
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		wantProblem(t, rec, http.StatusForbidden, "cross_origin")
	}
}
