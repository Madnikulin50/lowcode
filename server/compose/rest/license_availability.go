package rest

// GET /license/availability — доступные текущему пользователю пространства
// compose (RBAC + лицензионный слот) для навигации и переключателя
// (contracts/rest-api.md §6). Метаданные всех пространств читаются по RBAC;
// лицензионная фильтрация — через снимок (off/warn — без фильтра).

import (
	"net/http"

	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	composeType "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/api"
	"github.com/madnikulin50/lowcode/server/pkg/license"
)

func licenseAvailabilityGet(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// namespaceService читается через compose-сервис (доступен как package
	// default); фильтр с лицензионной композицией Check применяется в Find.
	set, _, err := composeService.DefaultNamespace.Find(ctx, composeType.NamespaceFilter{})
	if err != nil {
		api.Send(w, r, err)
		return
	}

	rt := license.Default()
	out := make([]map[string]any, 0, len(set))
	for _, ns := range set {
		out = append(out, map[string]any{
			"namespaceID":    ns.ID,
			"slug":           ns.Slug,
			"name":           ns.Name,
			"enabled":        ns.Enabled,
			"licenseAllowed": rt.AllowsNamespaceInList(ns.ID),
			"meta":           ns.Meta,
		})
	}

	api.Send(w, r, map[string]any{
		"items":   out,
		"set":     out,
		"allowed": true,
	})
}
