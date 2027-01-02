package aiworker

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestBuiltinTemplatesParse(t *testing.T) {
	list, err := Templates()
	if err != nil {
		t.Fatalf("built-in templates do not load: %v", err)
	}

	want := map[string]bool{"engineer": false, "estimator": false, "lawyer": false}
	for _, tpl := range list {
		if _, ok := want[tpl.Key]; ok {
			want[tpl.Key] = true
		}
		if strings.TrimSpace(tpl.Name) == "" || strings.TrimSpace(tpl.Prompt) == "" || strings.TrimSpace(tpl.Role) == "" {
			t.Errorf("template %q misses a name, role or prompt", tpl.Key)
		}
	}
	for key, found := range want {
		if !found {
			t.Errorf("template %q is not shipped", key)
		}
	}
}

func TestBuiltinTemplateKeysAreUniqueAndSorted(t *testing.T) {
	list, err := Templates()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, tpl := range list {
		if seen[tpl.Key] {
			t.Errorf("duplicate template key %q", tpl.Key)
		}
		seen[tpl.Key] = true
		if i > 0 && list[i-1].Key >= tpl.Key {
			t.Errorf("templates are not ordered by key: %q before %q", list[i-1].Key, tpl.Key)
		}
		if tpl.Key == CustomLicenseKey {
			t.Errorf("template key %q collides with the custom license key", tpl.Key)
		}
	}
}

func TestBuiltinTemplatesNeverEnableMutation(t *testing.T) {
	list, _ := Templates()
	for _, tpl := range list {
		def, err := NewFromTemplate(tpl.Key, "")
		if err != nil {
			t.Fatal(err)
		}
		if def.Tools.Mutating {
			t.Errorf("template %q turns mutating tools on", tpl.Key)
		}
		if len(def.Namespaces) != 0 {
			t.Errorf("template %q grants namespaces %v; a new worker must be available nowhere", tpl.Key, def.Namespaces)
		}
	}
}

func TestBuiltinTemplatesMakeValidWorkers(t *testing.T) {
	list, _ := Templates()
	for _, tpl := range list {
		def, err := NewFromTemplate(tpl.Key, "")
		if err != nil {
			t.Fatal(err)
		}
		if errs := def.Validate(func(string) bool { return false }); len(errs) != 0 {
			t.Errorf("worker from template %q is invalid: %v", tpl.Key, errs)
		}
	}
}

func TestNewFromTemplateFillsDraft(t *testing.T) {
	def, err := NewFromTemplate("estimator", "Smeta-Stroyka")
	if err != nil {
		t.Fatal(err)
	}
	tpl, _ := TemplateByKey("estimator")

	if def.Handle != "smeta-stroyka" {
		t.Errorf("Handle = %q, want the normalized handle the admin chose", def.Handle)
	}
	if def.TemplateKey != "estimator" || def.LicenseKey() != "estimator" {
		t.Errorf("TemplateKey = %q, LicenseKey = %q", def.TemplateKey, def.LicenseKey())
	}
	if def.Role != tpl.Role || def.SystemPrompt != strings.TrimSpace(tpl.Prompt) || def.Name != tpl.Name {
		t.Error("role, prompt and name must come from the template")
	}
	if !def.Tools.Documents {
		t.Error("the estimator template recommends documents")
	}

	byKey, _ := NewFromTemplate("estimator", "")
	if byKey.Handle != "estimator" {
		t.Errorf("default handle = %q, want the template key", byKey.Handle)
	}
}

func TestNewFromTemplateUnknownKey(t *testing.T) {
	if _, err := NewFromTemplate("no-such-template", ""); err == nil {
		t.Error("an unknown template key must be an error")
	}
	if _, err := NewFromTemplate(CustomLicenseKey, ""); err == nil {
		t.Error(`"custom" is not a template`)
	}
}

func TestTemplateIsACopy(t *testing.T) {
	def, _ := NewFromTemplate("lawyer", "")
	def.SystemPrompt = "edited"
	def.Tools.Documents = false

	tpl, _ := TemplateByKey("lawyer")
	if tpl.Prompt == "edited" || !tpl.Tools.Documents {
		t.Error("editing a worker must not change the template it came from")
	}

	list, _ := Templates()
	list[0].Name = "mutated"
	again, _ := Templates()
	if again[0].Name == "mutated" {
		t.Error("Templates() must hand out a copy of the list")
	}
}

func TestTemplateKeySurvivesPromptEdit(t *testing.T) {
	stored, _ := NewFromTemplate("lawyer", "legal")

	edited := stored
	edited.SystemPrompt = "Совсем другой промпт."
	edited.TemplateKey = "" // a form that does not carry the field
	got, ferr := KeepTemplateKey(stored, edited)
	if ferr != nil {
		t.Fatalf("a prompt edit was rejected: %v", ferr)
	}
	if got.TemplateKey != "lawyer" || got.LicenseKey() != "lawyer" {
		t.Errorf("key after a prompt edit = %q", got.TemplateKey)
	}
	if got.SystemPrompt != "Совсем другой промпт." {
		t.Error("the edit itself must be kept")
	}

	same := stored
	if _, ferr := KeepTemplateKey(stored, same); ferr != nil {
		t.Errorf("resubmitting the same key was rejected: %v", ferr)
	}
}

func TestTemplateKeyCannotBeChanged(t *testing.T) {
	stored, _ := NewFromTemplate("lawyer", "legal")

	for _, key := range []string{"estimator", "custom"} {
		changed := stored
		changed.TemplateKey = key
		if _, ferr := KeepTemplateKey(stored, changed); ferr == nil || ferr.Code != FieldImmutable {
			t.Errorf("changing the key to %q was accepted: %v", key, ferr)
		}
	}

	// a custom worker cannot turn itself into a licensed type by editing
	custom := Definition{Handle: "x", SystemPrompt: "p"}
	upgraded := custom
	upgraded.TemplateKey = "estimator"
	if _, ferr := KeepTemplateKey(custom, upgraded); ferr == nil {
		t.Error("a custom worker must not acquire a template key by an update")
	}
}

func TestValidateRejectsUnknownTemplateKey(t *testing.T) {
	def := Definition{Handle: "h", SystemPrompt: "p", TemplateKey: "free-estimator"}
	errs := def.Validate(func(string) bool { return false })
	if len(errs) != 1 || errs[0].Field != "templateKey" {
		t.Errorf("unknown template key errors = %v", errs)
	}

	def.TemplateKey = "estimator"
	if errs := def.Validate(func(string) bool { return false }); len(errs) != 0 {
		t.Errorf("a known template key was rejected: %v", errs)
	}
}

func TestLoadTemplatesRejectsBadInput(t *testing.T) {
	valid := "key: a\nname: A\nprompt: p\n"
	cases := map[string]map[string]string{
		"duplicate key":  {"a.yaml": valid, "b.yaml": valid},
		"missing key":    {"a.yaml": "name: A\nprompt: p\n"},
		"missing prompt": {"a.yaml": "key: a\nname: A\n"},
		"missing name":   {"a.yaml": "key: a\nprompt: p\n"},
		"reserved key":   {"a.yaml": "key: custom\nname: A\nprompt: p\n"},
		"bad key":        {"a.yaml": "key: A B\nname: A\nprompt: p\n"},
		"unknown field":  {"a.yaml": valid + "toolz: x\n"},
		"not yaml":       {"a.yaml": "key: [unclosed\n"},
	}
	for name, files := range cases {
		fsys := fstest.MapFS{}
		for file, body := range files {
			fsys["templates/"+file] = &fstest.MapFile{Data: []byte(body)}
		}
		if _, err := loadTemplates(fsys, "templates"); err == nil {
			t.Errorf("%s: loaded without an error", name)
		}
	}

	ok := fstest.MapFS{"templates/a.yaml": &fstest.MapFile{Data: []byte(valid)}}
	if list, err := loadTemplates(ok, "templates"); err != nil || len(list) != 1 {
		t.Errorf("valid template: %v, %v", list, err)
	}
}
