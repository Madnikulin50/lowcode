// Package aiworker — доменная логика ИИ-работников: определение, шаблоны,
// проверка доступа и лицензии, компиляция в aiagent.AgentConfig и запуск
// с журналом. Пакет не знает про хранилище и REST и не импортирует
// system и compose: связь с ними делают тонкие адаптеры снаружи.
package aiworker

import (
	"regexp"
	"strings"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

const (
	// CustomLicenseKey — ключ лицензии работников, созданных не из шаблона.
	CustomLicenseKey = "custom"

	// AllNamespaces — признак «любой namespace» в Definition.Namespaces.
	AllNamespaces = "*"

	maxHandleLen = 64
)

var handleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Definition — работник в терминах домена. Поля повторяют сохранённое
// определение, но не привязаны к схеме хранения.
type Definition struct {
	ID           uint64
	Handle       string
	Name         string
	Role         string
	SystemPrompt string

	// Model — пусто, роль-алиас пула (mcp.agent и др.) или конкретная модель.
	Model   string
	Enabled bool

	// TemplateKey неизменяем после создания и определяет ключ лицензии.
	TemplateKey string

	Tools ToolSet

	// Namespaces — ID namespace строками либо "*"; пусто означает «нигде».
	Namespaces []string

	MaxSteps  int
	MaxTokens int
}

// ToolSet — что работнику разрешено использовать.
type ToolSet struct {
	Modules   []ModuleRef
	Agents    []string
	Documents bool
	WebSearch bool
	// Mutating разрешает изменяющие инструменты. Они всё равно выполняются
	// только после подтверждения пользователя.
	Mutating bool
}

type ModuleRef struct {
	NamespaceID uint64
	ModuleID    uint64
}

// HasTools сообщает, нужны ли работнику инструменты, то есть нужна ли модели
// поддержка вызова инструментов.
func (t ToolSet) HasTools() bool {
	return len(t.Modules) > 0 || len(t.Agents) > 0 || t.Documents || t.WebSearch
}

// LicenseKey — ключ лицензии работника: шаблон или "custom".
func (d Definition) LicenseKey() string {
	if d.TemplateKey == "" {
		return CustomLicenseKey
	}
	return d.TemplateKey
}

// DisplayName — название для списков и журнала.
func (d Definition) DisplayName() string {
	if n := strings.TrimSpace(d.Name); n != "" {
		return n
	}
	return d.Handle
}

// NormalizeHandle приводит handle к виду, в котором он хранится и сравнивается.
func NormalizeHandle(handle string) string {
	return strings.ToLower(strings.TrimSpace(handle))
}

// ReservedHandle отвечает, занят ли handle другой сущностью платформы.
type ReservedHandle func(handle string) bool

// BuiltinAgentHandle — handle встроенных LLM-агентов, в том числе отключённых,
// плюс агенты из настроек и файлового каталога.
func BuiltinAgentHandle(handle string) bool {
	handle = NormalizeHandle(handle)
	for _, s := range aiagent.BuiltinSpecs() {
		if NormalizeHandle(s.Handle) == handle {
			return true
		}
	}
	for _, s := range aiagent.EffectiveSpecs() {
		if NormalizeHandle(s.Handle) == handle {
			return true
		}
	}
	return false
}

// FieldError — ошибка конкретного поля определения.
type FieldError struct {
	Field   string
	Code    string
	Message string
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Message }

// Коды ошибок полей определения.
const (
	FieldRequired  = "required"
	FieldInvalid   = "invalid"
	FieldReserved  = "reserved"
	FieldImmutable = "immutable"
)

// Validate проверяет определение без обращения к хранилищу. Уникальность
// среди работников проверяет хранилище (уникальный индекс по handle).
// reserved может быть nil — тогда проверяется только BuiltinAgentHandle.
func (d Definition) Validate(reserved ReservedHandle) []*FieldError {
	var errs []*FieldError

	handle := NormalizeHandle(d.Handle)
	switch {
	case handle == "":
		errs = append(errs, &FieldError{Field: "handle", Code: FieldRequired, Message: "handle не заполнен"})
	case len(handle) > maxHandleLen || !handleRe.MatchString(handle):
		errs = append(errs, &FieldError{Field: "handle", Code: FieldInvalid,
			Message: "handle: латиница в нижнем регистре, цифры, «-» и «_», до 64 символов, начинается с буквы или цифры"})
	default:
		if reserved == nil {
			reserved = BuiltinAgentHandle
		}
		if reserved(handle) {
			errs = append(errs, &FieldError{Field: "handle", Code: FieldReserved,
				Message: "handle совпадает с handle встроенного агента платформы"})
		}
	}

	if strings.TrimSpace(d.SystemPrompt) == "" {
		errs = append(errs, &FieldError{Field: "systemPrompt", Code: FieldRequired, Message: "системный промпт не заполнен"})
	}
	// the key selects the license grant, so it must name a real template
	if d.TemplateKey != "" && !templateExists(d.TemplateKey) {
		errs = append(errs, &FieldError{Field: "templateKey", Code: FieldInvalid, Message: "неизвестный шаблон работника"})
	}
	if d.MaxSteps < 0 {
		errs = append(errs, &FieldError{Field: "maxSteps", Code: FieldInvalid, Message: "лимит шагов не может быть отрицательным"})
	}
	if d.MaxTokens < 0 {
		errs = append(errs, &FieldError{Field: "maxTokens", Code: FieldInvalid, Message: "лимит токенов не может быть отрицательным"})
	}
	return errs
}

// CompileOptions — то, что вызывающий знает о конкретном запуске.
type CompileOptions struct {
	// Tools — все инструменты, которые вызывающий собрал под identity запуска
	// (обработчики замкнуты на его ctx и права). Работнику отдаётся только
	// допустимое подмножество.
	Tools []chat.ToolDef

	// ReadOnly принудительно убирает изменяющие инструменты независимо от
	// настроек работника (конвейер).
	ReadOnly bool
}

// Compile превращает определение в конфигурацию агента на один запуск.
func Compile(def Definition, opts CompileOptions) aiagent.AgentConfig {
	allowMutating := def.Tools.Mutating && !opts.ReadOnly

	description := strings.TrimSpace(def.Role)
	if description == "" {
		description = def.DisplayName()
	}
	return aiagent.AgentConfig{
		Name:         NormalizeHandle(def.Handle),
		Description:  description,
		SystemPrompt: WithDataBlockRule(def.SystemPrompt),
		Model:        aiagent.ResolveSpecModel(def.Model),
		Tools:        FilterTools(opts.Tools, allowMutating),
		MaxSteps:     def.MaxSteps,
	}
}

// FilterTools оставляет инструменты, допустимые работнику. Без allowMutating
// отбрасываются инструменты с Mutating=true, а также те, чьё имя по правилам
// платформы похоже на изменяющее: источники инструментов без явного признака
// не должны проскочить в режим «только чтение».
func FilterTools(tools []chat.ToolDef, allowMutating bool) []chat.ToolDef {
	if len(tools) == 0 {
		return nil
	}
	out := make([]chat.ToolDef, 0, len(tools))
	for _, t := range tools {
		if !allowMutating && (t.Mutating || aiagent.DefaultNeedsConfirm([]aiagent.Call{{Name: t.Name}})) {
			continue
		}
		out = append(out, t)
	}
	return out
}
