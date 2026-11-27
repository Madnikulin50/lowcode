package auth

import (
	"testing"

	"github.com/madnikulin50/lowcode/server/system/types"
)

func TestHasBypassRole(t *testing.T) {
	defer func() {
		bypassRoles = nil
	}()

	SetSystemRoles(types.RoleSet{{ID: 42, Handle: BypassRoleHandle}})

	tests := []struct {
		name string
		i    Identifiable
		want bool
	}{
		{"nil identity", nil, false},
		{"identity without roles", Authenticated(100), false},
		{"identity with bypass role", Authenticated(100, 42), true},
		{"identity with other roles", Authenticated(100, 1, 2), false},
		{"service-like identity", Authenticated(1, 42), true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := HasBypassRole(tc.i); got != tc.want {
				t.Errorf("HasBypassRole() = %v, want %v", got, tc.want)
			}
		})
	}
}
