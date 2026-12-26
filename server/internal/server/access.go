// SPDX-License-Identifier: AGPL-3.0-or-later

package server

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
)

// publicRoutes are the operations that work before sign-in, which say `security: []` in
// the API definition. A test compares the two.
var publicRoutes = map[string]bool{"GET /api/v1/meta": true}

// requireActor turns away anyone who is not signed in, before their request is read.
func requireActor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := access.ActorFrom(r.Context()); !ok && !publicRoutes[r.Method+" "+chi.RouteContext(r.Context()).RoutePattern()] {
			writeProblem(w, http.StatusUnauthorized, "unauthenticated", "Sign in first", "")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// admin returns the actor, or an error for the client if they are not an admin.
func admin(ctx context.Context) (access.Actor, error) {
	actor, _ := access.ActorFrom(ctx)
	if !actor.IsAdmin() {
		return access.Actor{}, &problemError{status: http.StatusForbidden, code: "forbidden", title: "Not allowed", detail: "Only an admin can do this."}
	}
	return actor, nil
}
