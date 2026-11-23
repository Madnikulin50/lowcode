// File is auto-generated, but we need to add this method
package service

import (
	"context"

	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/system/types"
)

// Vault access checks. The vault service layers its own ACL on top of
// these (owner + per-item shares); the RBAC rules exist so administrators
// can be granted wildcard access through the standard permissions UI.

// CanReadVaultItem checks if current user can read vault item metadata
func (svc accessControl) CanReadVaultItem(ctx context.Context, r *types.VaultItem) bool {
	return svc.can(ctx, "read", r)
}

// CanRevealVaultItem checks if current user can reveal the vault item secret
func (svc accessControl) CanRevealVaultItem(ctx context.Context, r *types.VaultItem) bool {
	return svc.can(ctx, "reveal", r)
}

// CanUpdateVaultItem checks if current user can update vault item
func (svc accessControl) CanUpdateVaultItem(ctx context.Context, r *types.VaultItem) bool {
	return svc.can(ctx, "update", r)
}

// CanDeleteVaultItem checks if current user can delete vault item
func (svc accessControl) CanDeleteVaultItem(ctx context.Context, r *types.VaultItem) bool {
	return svc.can(ctx, "delete", r)
}

// CanShareVaultItem checks if current user can manage vault item shares
func (svc accessControl) CanShareVaultItem(ctx context.Context, r *types.VaultItem) bool {
	return svc.can(ctx, "share", r)
}

// CanRotateVaultKeys checks if current user can rotate vault encryption keys
// (component-wide operation, checked against the wildcard vault resource)
func (svc accessControl) CanRotateVaultKeys(ctx context.Context) bool {
	return svc.can(ctx, "keys.rotate", rbac.NewResource(types.VaultItemRbacResource(0)))
}
