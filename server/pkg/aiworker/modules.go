package aiworker

import (
	"context"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

// ModuleDenied — ответ инструмента, когда модель запросила модуль вне списка
// работника. Это не ошибка выполнения: модель получает понятный текст.
const ModuleDenied = "access to this module is not allowed for this worker"

// takesModuleID сообщает, принимает ли инструмент аргумент moduleID.
func takesModuleID(t chat.ToolDef) bool {
	for _, p := range t.Params {
		if p.Name == "moduleID" {
			return true
		}
	}
	return false
}

// RestrictToModules оставляет только инструменты с аргументом moduleID и
// ограничивает их модулями работника в namespace вызывающего. Инструменты без
// такого аргумента не выдаются: допуск по модулям для них проверить нельзя.
//
// Это сужение, а не замена прав: после проверки списка исходный обработчик
// всё равно проверяет права вызывающего пользователя на модуль.
func RestrictToModules(tools []chat.ToolDef, refs []ModuleRef, namespaceID uint64) []chat.ToolDef {
	allowed := make(map[uint64]struct{}, len(refs))
	for _, r := range refs {
		if r.NamespaceID == namespaceID {
			allowed[r.ModuleID] = struct{}{}
		}
	}

	out := make([]chat.ToolDef, 0, len(tools))
	for _, t := range tools {
		if !takesModuleID(t) {
			continue
		}
		inner := t.Handler
		t.Handler = func(ctx context.Context, params map[string]string) string {
			id, err := strconv.ParseUint(strings.TrimSpace(params["moduleID"]), 10, 64)
			if err != nil || id == 0 {
				return ModuleDenied
			}
			if _, ok := allowed[id]; !ok {
				return ModuleDenied
			}
			return inner(ctx, params)
		}
		out = append(out, t)
	}
	return out
}
