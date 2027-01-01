// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// endless is a body that never ends, and counts what the server reads of it.
type endless struct {
	start io.Reader
	read  int64
}

func (e *endless) Read(p []byte) (int, error) {
	n, err := e.start.Read(p)
	if err == io.EOF {
		for i := range p {
			p[i] = 'x'
		}
		n = len(p)
	}
	e.read += int64(n)
	return n, nil
}

// Sends a body without an end to every operation that takes one. The server must stop reading at
// its limit, and must not read any of it before it knows that the sender may use the operation.
// This server has no database, so it also shows that such a request does not get that far.
func TestEndlessBodies(t *testing.T) {
	t.Parallel()
	everyone := access.Actor{
		Roles:       []api.Role{api.RoleAdmin, api.RoleManager, api.RoleMechanic, api.RoleDriver},
		Permissions: []api.Permission{api.PermissionCertifyRepairs},
	}
	h := newTestServer(io.Discard).Handler()
	tried := 0
	for name, op := range operations(t) {
		if op.RequestBody == nil {
			continue
		}
		tried++
		method, path, _ := strings.Cut(name, " ")
		target := placeholderID.ReplaceAllString(path, "01932c07-9a3e-7b52-8f4d-2c6e1a90b7d3")
		if name == "PUT /api/v1/photos/{photo_id}" {
			target += "?sha256=" + strings.Repeat("0", 64)
		}
		for mediaType := range op.RequestBody.Value.Content {
			request := func(actor *access.Actor) (status int, read int64) {
				body := &endless{start: strings.NewReader("")}
				if mediaType == "application/json" {
					body.start = strings.NewReader(`{"note":"`)
				}
				ctx := t.Context()
				if actor != nil {
					ctx = access.WithActor(ctx, *actor)
				}
				req := httptest.NewRequestWithContext(ctx, method, target, body)
				req.Header.Set("Content-Type", mediaType)
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				return rec.Code, body.read
			}
			limit, ok := largeBodies[name]
			if !ok {
				limit = maxBody
			}
			// Reading one byte too many is how the server notices.
			if status, read := request(&everyone); status < 400 || status >= 500 || read > limit+1 {
				t.Errorf("%s answers %d after reading %d bytes, and may read %d", name, status, read, limit)
			}
			if rules[name].IsPublic() {
				continue
			}
			if status, read := request(nil); status != 401 || read > 0 {
				t.Errorf("%s answers %d to someone who is not signed in, after reading %d bytes", name, status, read)
			}
			if nobody := (access.Actor{}); !rules[name].Allows(nobody) {
				if status, read := request(&nobody); status != 403 || read > 0 {
					t.Errorf("%s answers %d to someone without a role, after reading %d bytes", name, status, read)
				}
			}
		}
	}
	if tried < 40 {
		t.Errorf("only %d operations take a body, so the test misses some", tried)
	}
}
