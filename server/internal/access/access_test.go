// SPDX-License-Identifier: AGPL-3.0-or-later

package access_test

import (
	"testing"

	"github.com/wielandtech-labs/kilroy-fleet/server/internal/access"
	"github.com/wielandtech-labs/kilroy-fleet/server/internal/api"
)

func TestRules(t *testing.T) {
	admin := access.Actor{Roles: []api.Role{api.RoleAdmin}}
	driver := access.Actor{Roles: []api.Role{api.RoleDriver}}
	both := access.Actor{Roles: []api.Role{api.RoleDriver, api.RoleManager}}
	certifier := access.Actor{Roles: []api.Role{api.RoleMechanic}, Permissions: []api.Permission{api.PermissionCertifyRepairs}}

	managers := access.Role(api.RoleManager)
	certifiers := access.Permission(api.PermissionCertifyRepairs)
	tests := []struct {
		name  string
		rule  access.Rule
		actor access.Actor
		want  bool
	}{
		{"no rule", access.Rule{}, admin, false},
		{"public", access.Public, access.Actor{}, true},
		{"signed in", access.SignedIn, driver, true},
		{"role held", managers, both, true},
		{"role not held", managers, driver, false},
		{"admin for another role", managers, admin, true},
		{"admins only", access.Role(), both, false},
		{"permission held", certifiers, certifier, true},
		{"permission not held", certifiers, admin, false},
	}
	for _, tt := range tests {
		if got := tt.rule.Allows(tt.actor); got != tt.want {
			t.Errorf("%s: allowed = %v, want %v", tt.name, got, tt.want)
		}
	}
}
