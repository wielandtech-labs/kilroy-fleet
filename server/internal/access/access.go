// SPDX-License-Identifier: AGPL-3.0-or-later

// Package access says who is making a request and what they may do.
package access

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// Actor is the signed-in user behind a request.
type Actor struct {
	OrgID, UserID uuid.UUID
	Roles         []api.Role
}

// IsAdmin reports whether the actor holds the admin role.
func (a Actor) IsAdmin() bool { return slices.Contains(a.Roles, api.RoleAdmin) }

type contextKey struct{}

// WithActor returns a context for a request that a makes.
func WithActor(ctx context.Context, a Actor) context.Context {
	return context.WithValue(ctx, contextKey{}, a)
}

// ActorFrom returns the actor, or false if nobody is signed in.
func ActorFrom(ctx context.Context) (Actor, bool) {
	a, ok := ctx.Value(contextKey{}).(Actor)
	return a, ok
}
