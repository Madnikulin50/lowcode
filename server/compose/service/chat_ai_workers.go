package service

import (
	"context"

	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/store"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
	systemTypes "github.com/madnikulin50/lowcode/server/system/types"
)

// aiWorkerGate — общий шлюз доступа работников: право call по RBAC +
// лицензия. Используется раннером и выбором работника в чате.
func aiWorkerGate() aiworker.Gate {
	return aiworker.Gate{
		CanCall: func(ctx context.Context, def aiworker.Definition) bool {
			w, err := store.LookupAiWorkerByHandle(ctx, systemService.DefaultStore, def.Handle)
			if err != nil || w == nil {
				return false
			}
			return systemService.DefaultAccessControl != nil && systemService.DefaultAccessControl.CanCallAiWorker(ctx, w)
		},
		License: license.Default(),
	}
}

// AiWorkerChatOptions — работники, которых вызывающий вправе вызывать в
// namespace чата: право call, включённость, namespace в списке работника и
// лицензия (в enforce нелицензированные не предлагаются). Переключатель
// «Работник» в окне чата строится по этому списку.
func AiWorkerChatOptions(ctx context.Context, namespaceID uint64) (systemTypes.AiWorkerSet, error) {
	caller := aiworker.Caller{NamespaceID: namespaceID}
	if id := auth.GetIdentityFromContext(ctx); id != nil && id.Valid() {
		caller.UserID = id.Identity()
	}
	if namespaceID != 0 && DefaultNamespace != nil {
		if ns, err := DefaultNamespace.FindByID(ctx, namespaceID); err == nil && ns != nil {
			caller.NamespaceSlug = ns.Slug
		}
	}

	set, _, err := store.SearchAiWorkers(ctx, systemService.DefaultStore, systemTypes.AiWorkerFilter{
		Deleted: filter.StateExcluded,
	})
	if err != nil {
		return nil, err
	}

	defs := make([]aiworker.Definition, 0, len(set))
	byID := map[uint64]*systemTypes.AiWorker{}
	for _, w := range set {
		def, err := systemService.DefaultAiWorkers.Get(ctx, w.Handle)
		if err != nil || def == nil {
			continue
		}
		defs = append(defs, *def)
		byID[w.ID] = w
	}

	callable := aiWorkerGate().Callable(ctx, defs, caller)
	out := make(systemTypes.AiWorkerSet, 0, len(callable))
	for _, def := range callable {
		if w, ok := byID[def.ID]; ok {
			out = append(out, w)
		}
	}
	return out, nil
}
