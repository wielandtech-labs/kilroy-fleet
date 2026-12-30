// SPDX-License-Identifier: AGPL-3.0-or-later

// Package access says who is making a request and what they may do.
package access

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

// How a session began.
const (
	MethodPassword    = "password"
	MethodWorkAccount = "work_account"
	MethodPIN         = "pin"
)

// Actor is the signed-in user behind a request.
type Actor struct {
	OrgID, UserID uuid.UUID
	SessionID     uuid.UUID // the browser or phone they use
	Roles         []api.Role
	Permissions   []api.Permission
	Method        string    // how the session began
	ConfirmedAt   time.Time // when they last proved there who they are; zero if never
}

// IsAdmin reports whether the actor holds the admin role.
func (a Actor) IsAdmin() bool { return slices.Contains(a.Roles, api.RoleAdmin) }

// ConfirmationAge is how long an entered password, or signing in at the provider, counts for signing something.
const ConfirmationAge = 5 * time.Minute

// ConfirmedRecently reports whether the actor proved who they are a short time ago, so that
// nobody can sign with a device that was left signed in.
func (a Actor) ConfirmedRecently(now time.Time) bool {
	age := now.Sub(a.ConfirmedAt)
	return age >= 0 && age <= ConfirmationAge
}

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

// Rule says who may use an operation. The zero value lets nobody in.
type Rule struct {
	public bool
	allows func(Actor) bool
}

var (
	// Public lets everyone in, signed in or not.
	Public = Rule{public: true}
	// SignedIn lets every user in. The operation itself checks whose records it may touch.
	SignedIn = Rule{allows: func(Actor) bool { return true }}
)

// Role lets in users who hold one of the roles. Admins can do everything that other roles
// can, so they need no mention.
func Role(roles ...api.Role) Rule {
	return Rule{allows: func(a Actor) bool {
		return a.IsAdmin() || slices.ContainsFunc(roles, func(r api.Role) bool { return slices.Contains(a.Roles, r) })
	}}
}

// Permission lets in users who were given the permission. No role includes one, not even
// admin.
func Permission(p api.Permission) Rule {
	return Rule{allows: func(a Actor) bool { return slices.Contains(a.Permissions, p) }}
}

// Or lets in users whom either rule lets in.
func (r Rule) Or(other Rule) Rule {
	return Rule{allows: func(a Actor) bool { return r.Allows(a) || other.Allows(a) }}
}

// IsPublic reports whether the operation works without signing in.
func (r Rule) IsPublic() bool { return r.public }

// Allows reports whether the actor may use the operation.
func (r Rule) Allows(a Actor) bool { return r.public || r.allows != nil && r.allows(a) }
