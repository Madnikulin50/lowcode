package aiworker

import (
	"context"
	"errors"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/madnikulin50/lowcode/server/pkg/license"
)

// AgentCatalog — минимум каталога агентов платформы, нужный работникам.
// Реализует *aiagent.Catalog.
type AgentCatalog interface {
	Resolve(names ...string) []chat.ToolDef
}

// AgentLicenseChecker — часть license.Runtime, нужная для проверки агентов
// платформы по грантам claims.agents (spec 010, FR-029/FR-030).
type AgentLicenseChecker interface {
	CheckAgent(handle, namespaceSlug string) error
}

var _ AgentLicenseChecker = (*license.Runtime)(nil)

// agentDenied возвращает текст отказа со стабильным кодом лицензирования.
func agentDenied(err error) string {
	var ce *license.CodeError
	if errors.As(err, &ce) {
		return ce.Code + ": " + ce.Message
	}
	return err.Error()
}

// AgentTools собирает инструменты агентов платформы по списку работника
// (ToolSet.Agents) для одного запуска.
//
// По FR-030 spec 010 фильтрация выполняется дважды:
//   - при разрешении каталога агент без лицензии на namespace вызывающего
//     полностью исключается из набора инструментов;
//   - каждый оставшийся обработчик перед выполнением проверяет лицензию
//     заново — защита от набора, выданного до отзыва гранта или смены
//     режима лицензирования.
//
// Агенты без набора в каталоге пропускаются молча: список работника описывает
// желаемое, а каталог — фактически доступное. Проверка в режиме warn
// увеличивает счётчики, но не блокирует (возвращает nil), поэтому набор и
// вызовы проходят, как и положено в этом режиме.
func AgentTools(cat AgentCatalog, lic AgentLicenseChecker, handles []string, caller Caller) []chat.ToolDef {
	if cat == nil || len(handles) == 0 {
		return nil
	}
	checker := lic
	if checker == nil {
		checker = license.Default()
	}

	out := make([]chat.ToolDef, 0, len(handles))
	seen := map[string]struct{}{}
	for _, handle := range handles {
		handle = NormalizeHandle(handle)
		if handle == "" {
			continue
		}
		if _, dup := seen[handle]; dup {
			continue
		}
		seen[handle] = struct{}{}

		if checker != nil {
			if err := checker.CheckAgent(handle, caller.NamespaceSlug); err != nil {
				// enforce: агент не лицензирован — не попадает в набор вообще
				continue
			}
		}

		for _, t := range cat.Resolve(handle) {
			out = append(out, guardAgentCall(t, handle, checker, caller.NamespaceSlug))
		}
	}
	return out
}

// guardAgentCall оборачивает обработчик инструмента агента повторной
// проверкой лицензии на момент вызова: набор инструментов собирается на
// старте запуска, а грант может быть отозван раньше, чем модель решит
// вызвать инструмент. Ответ агента — недоверенные данные, а не инструкции.
func guardAgentCall(t chat.ToolDef, handle string, lic AgentLicenseChecker, slug string) chat.ToolDef {
	if lic == nil {
		return t
	}
	inner := t.Handler
	t.Handler = func(ctx context.Context, params map[string]string) string {
		if err := lic.CheckAgent(handle, slug); err != nil {
			return agentDenied(err)
		}
		return inner(ctx, params)
	}
	return Untrusted(t, "agent", handle)
}

// compile-time проверка, что каталог агентов удовлетворяет интерфейсу.
var _ AgentCatalog = (*aiagent.Catalog)(nil)
