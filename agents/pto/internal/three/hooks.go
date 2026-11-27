package three

import (
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
)

func init() {
	// Мосты обратно в базовые пакеты (избегаем циклов импортов).
	rules.ThreeRoleRegistry = ThreeRoleRegistry
	processing.ThreeRoleReusableCalls = func(parent, child map[string]any, calls []map[string]any) map[string]bool {
		return ReusableCalls(parent, child, calls)
	}
}
