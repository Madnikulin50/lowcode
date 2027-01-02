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

// AI worker access checks. Collection-level operations (search/create) live on
// the system Component resource; per-item operations (read/update/delete/call)
// on corteza::system:ai-worker/<id> (or /*). "call" is deny-by-default: only
// roles explicitly granted it may invoke a worker.

func (svc accessControl) CanSearchAiWorkers(ctx context.Context) bool {
	return svc.can(ctx, "ai-workers.search", &types.Component{})
}

func (svc accessControl) CanCreateAiWorker(ctx context.Context) bool {
	return svc.can(ctx, "ai-worker.create", &types.Component{})
}

func (svc accessControl) CanReadAiWorker(ctx context.Context, r *types.AiWorker) bool {
	if r == nil || r.ID == 0 {
		return svc.CanSearchAiWorkers(ctx)
	}
	return svc.can(ctx, "read", r)
}

func (svc accessControl) CanUpdateAiWorker(ctx context.Context, r *types.AiWorker) bool {
	return svc.can(ctx, "update", r)
}

func (svc accessControl) CanDeleteAiWorker(ctx context.Context, r *types.AiWorker) bool {
	return svc.can(ctx, "delete", r)
}

func (svc accessControl) CanCallAiWorker(ctx context.Context, r *types.AiWorker) bool {
	return svc.can(ctx, "call", r)
}

func (svc accessControl) CanSearchAiWorkerPipelines(ctx context.Context) bool {
	return svc.can(ctx, "ai-worker-pipelines.search", &types.Component{})
}

func (svc accessControl) CanCreateAiWorkerPipeline(ctx context.Context) bool {
	return svc.can(ctx, "ai-worker-pipeline.create", &types.Component{})
}

func (svc accessControl) CanReadAiWorkerPipeline(ctx context.Context, r *types.AiWorkerPipeline) bool {
	if r == nil || r.ID == 0 {
		return svc.CanSearchAiWorkerPipelines(ctx)
	}
	return svc.can(ctx, "read", r)
}

func (svc accessControl) CanUpdateAiWorkerPipeline(ctx context.Context, r *types.AiWorkerPipeline) bool {
	return svc.can(ctx, "update", r)
}

func (svc accessControl) CanDeleteAiWorkerPipeline(ctx context.Context, r *types.AiWorkerPipeline) bool {
	return svc.can(ctx, "delete", r)
}

func (svc accessControl) CanCallAiWorkerPipeline(ctx context.Context, r *types.AiWorkerPipeline) bool {
	return svc.can(ctx, "call", r)
}

// CanReadAiWorkerRuns checks the audit-journal permission (all users' runs).
func (svc accessControl) CanReadAiWorkerRuns(ctx context.Context) bool {
	return svc.can(ctx, "ai-worker-runs.read", &types.Component{})
}

// License access checks. Операции висят на wildcard-ресурсе
// corteza::system:license-state/* (codegen Rbac в def системы); проверки
// выполняются сервером на каждой операции независимо от UI.

func (svc accessControl) CanReadLicense(ctx context.Context) bool {
	return svc.can(ctx, "read", rbac.NewResource(types.LicenseStateRbacResource(0)))
}

func (svc accessControl) CanActivateLicense(ctx context.Context) bool {
	return svc.can(ctx, "activate", rbac.NewResource(types.LicenseStateRbacResource(0)))
}

func (svc accessControl) CanAssignLicenseNamespaces(ctx context.Context) bool {
	return svc.can(ctx, "assign", rbac.NewResource(types.LicenseStateRbacResource(0)))
}
