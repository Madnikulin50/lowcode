package aiworker

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed templates/*.yaml
var templatesFS embed.FS

// Template — встроенный шаблон работника. Шаблоны только для чтения: из них
// создаётся копия определения, после чего работник живёт независимо, так что
// новая версия шаблона не меняет ранее созданных работников.
type Template struct {
	Key         string        `yaml:"key"`
	Name        string        `yaml:"name"`
	Description string        `yaml:"description"`
	Role        string        `yaml:"role"`
	Prompt      string        `yaml:"prompt"`
	Model       string        `yaml:"model"`
	MaxSteps    int           `yaml:"maxSteps"`
	Tools       TemplateTools `yaml:"tools"`
}

// TemplateTools — рекомендуемые инструменты. Модули и агенты зависят от
// конкретного namespace и платформы заказчика, поэтому шаблон их не задаёт, а
// изменяющие инструменты шаблоны никогда не включают.
type TemplateTools struct {
	Documents bool `yaml:"documents"`
	WebSearch bool `yaml:"webSearch"`
}

var (
	templatesOnce sync.Once
	templatesList []Template
	templatesErr  error
)

// Templates возвращает встроенные шаблоны, упорядоченные по ключу.
func Templates() ([]Template, error) {
	templatesOnce.Do(func() {
		templatesList, templatesErr = loadTemplates(templatesFS, "templates")
	})
	if templatesErr != nil {
		return nil, templatesErr
	}
	out := make([]Template, len(templatesList))
	copy(out, templatesList)
	return out, nil
}

// TemplateByKey ищет шаблон по ключу.
func TemplateByKey(key string) (Template, bool) {
	list, err := Templates()
	if err != nil {
		return Template{}, false
	}
	for _, t := range list {
		if t.Key == key {
			return t, true
		}
	}
	return Template{}, false
}

func templateExists(key string) bool {
	_, ok := TemplateByKey(key)
	return ok
}

func loadTemplates(fsys fs.FS, dir string) ([]Template, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, err
	}

	var out []Template
	seen := map[string]string{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := fs.ReadFile(fsys, dir+"/"+e.Name())
		if err != nil {
			return nil, err
		}
		tpl, err := parseTemplate(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if prev, dup := seen[tpl.Key]; dup {
			return nil, fmt.Errorf("%s: key %q is already used by %s", e.Name(), tpl.Key, prev)
		}
		seen[tpl.Key] = e.Name()
		out = append(out, tpl)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func parseTemplate(raw []byte) (Template, error) {
	var t Template
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	if err := dec.Decode(&t); err != nil {
		return t, err
	}

	t.Key = strings.TrimSpace(t.Key)
	switch {
	case t.Key == "":
		return t, fmt.Errorf("template has no key")
	case !handleRe.MatchString(t.Key) || len(t.Key) > maxHandleLen:
		return t, fmt.Errorf("template key %q is not a valid identifier", t.Key)
	case t.Key == CustomLicenseKey:
		// the key doubles as the license key; "custom" means "no template"
		return t, fmt.Errorf("template key %q is reserved", t.Key)
	}
	if strings.TrimSpace(t.Name) == "" {
		return t, fmt.Errorf("template %q has no name", t.Key)
	}
	if strings.TrimSpace(t.Prompt) == "" {
		return t, fmt.Errorf("template %q has no prompt", t.Key)
	}
	return t, nil
}

// NewFromTemplate возвращает черновик работника из шаблона. Администратор
// может изменить его до сохранения; handle по умолчанию равен ключу шаблона.
// Namespace не заданы: пока администратор их не выберет, работник недоступен
// нигде.
func NewFromTemplate(key, handle string) (Definition, error) {
	tpl, ok := TemplateByKey(key)
	if !ok {
		return Definition{}, fmt.Errorf("unknown worker template %q", key)
	}
	if strings.TrimSpace(handle) == "" {
		handle = tpl.Key
	}
	return Definition{
		Handle:       NormalizeHandle(handle),
		Name:         tpl.Name,
		Role:         tpl.Role,
		SystemPrompt: strings.TrimSpace(tpl.Prompt),
		Model:        tpl.Model,
		Enabled:      true,
		TemplateKey:  tpl.Key,
		MaxSteps:     tpl.MaxSteps,
		Tools: ToolSet{
			Documents: tpl.Tools.Documents,
			WebSearch: tpl.Tools.WebSearch,
		},
	}, nil
}

// KeepTemplateKey переносит неизменяемый ключ шаблона из сохранённого
// определения в обновлённое. Пустой ключ в обновлении означает «не менялся»;
// другое значение отклоняется, потому что ключ определяет лицензию работника.
func KeepTemplateKey(stored, updated Definition) (Definition, *FieldError) {
	if updated.TemplateKey != "" && updated.TemplateKey != stored.TemplateKey {
		return updated, &FieldError{Field: "templateKey", Code: FieldImmutable,
			Message: "ключ шаблона нельзя изменить после создания работника"}
	}
	updated.TemplateKey = stored.TemplateKey
	return updated, nil
}
