package aiworker

import (
	"strings"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

// FieldToolsUnsupported — выбранная модель не умеет вызывать инструменты, а
// у работника они заданы.
const FieldToolsUnsupported = "tools_unsupported"

// ToolsSupport отвечает, умеет ли модель вызывать инструменты.
type ToolsSupport func(model string) bool

// EffectiveModel возвращает имя модели, на которую будет направлен запуск:
// роль-алиас раскрывается, пустое значение означает роль агента по умолчанию.
func EffectiveModel(def Definition) string {
	if m := aiagent.ResolveSpecModel(def.Model); m != "" {
		return m
	}
	return chat.ModelForRole(chat.RoleMCPAgent)
}

// CheckModel проверяет при сохранении, что модель работника подходит для его
// набора инструментов. supports == nil берёт chat.ModelSupportsTools.
func CheckModel(def Definition, supports ToolsSupport) *FieldError {
	if !def.Tools.HasTools() {
		return nil
	}
	if supports == nil {
		supports = chat.ModelSupportsTools
	}
	model := EffectiveModel(def)
	if supports(model) {
		return nil
	}
	return &FieldError{
		Field:   "model",
		Code:    FieldToolsUnsupported,
		Message: "модель «" + model + "» не поддерживает вызов инструментов; выберите другую модель или уберите инструменты",
	}
}

// IsFallback сообщает, что запуск ответил не той моделью, которую запрашивал
// работник: пул переключился на резервную. Пустое имя фактической модели не
// считается подменой — клиент мог её не сообщить.
func IsFallback(def Definition, actualModel string) bool {
	actual := strings.TrimSpace(actualModel)
	if actual == "" {
		return false
	}
	return !strings.EqualFold(EffectiveModel(def), actual)
}
