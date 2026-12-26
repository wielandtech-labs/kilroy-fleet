// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"io"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// Walks the API definition, so a new operation is closed until someone makes it public
// both there and in publicRoutes.
func TestOperationsNeedSignIn(t *testing.T) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = true
	doc, err := loader.LoadFromFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	h := newTestServer(io.Discard).Handler()
	public := map[string]bool{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if len(*op.Security) == 0 {
				public[method+" "+path] = true
				continue
			}
			target := strings.ReplaceAll(path, "{user_id}", "01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3")
			wantProblem(t, do(t, h, method, target), http.StatusUnauthorized, "unauthenticated")
		}
	}
	if !maps.Equal(public, publicRoutes) {
		t.Errorf("the API definition makes these public: %v, but the server these: %v", public, publicRoutes)
	}
}
