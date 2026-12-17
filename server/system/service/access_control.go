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

// LLM pool access checks. Following Corteza RBAC conventions, collection-level
// operations (search/create/test-draft) live on the system Component resource
// so rules never mark the intermediate llm-server node as a leaf in ruleIndex;
// per-item operations live on corteza::system:llm-server/<id> (or /*).

func (svc accessControl) CanSearchLlmServers(ctx context.Context) bool {
	return svc.can(ctx, "llm-servers.search", &types.Component{})
}

func (svc accessControl) CanReadLlmServer(ctx context.Context, r *types.LlmServer) bool {
	if r == nil || r.ID == 0 {
		return svc.CanSearchLlmServers(ctx)
	}
	return svc.can(ctx, "read", r)
}

func (svc accessControl) CanCreateLlmServer(ctx context.Context) bool {
	return svc.can(ctx, "llm-server.create", &types.Component{})
}

func (svc accessControl) CanUpdateLlmServer(ctx context.Context, r *types.LlmServer) bool {
	return svc.can(ctx, "update", r)
}

func (svc accessControl) CanDeleteLlmServer(ctx context.Context, r *types.LlmServer) bool {
	return svc.can(ctx, "delete", r)
}

func (svc accessControl) CanTestLlmServer(ctx context.Context, r *types.LlmServer) bool {
	if r == nil || r.ID == 0 {
		return svc.can(ctx, "llm-server.test", &types.Component{})
	}
	return svc.can(ctx, "test", r)
}

func (svc accessControl) CanReadLlmModel(ctx context.Context, r *types.LlmModel) bool {
	if r == nil || r.ID == 0 {
		return svc.can(ctx, "llm-models.search", &types.Component{}) ||
			svc.can(ctx, "create", rbac.NewResource("corteza::automation:workflow"))
	}
	return svc.can(ctx, "read", r)
}

func (svc accessControl) CanUpdateLlmModel(ctx context.Context, r *types.LlmModel) bool {
	return svc.can(ctx, "update", r)
}
