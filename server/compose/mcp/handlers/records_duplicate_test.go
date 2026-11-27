package handlers

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
)

func TestMakeDuplicateRecordResult(t *testing.T) {
	mod := &types.Module{Fields: types.ModuleFieldSet{
		&types.ModuleField{Name: "title", Kind: "String"},
		&types.ModuleField{Name: "password", Kind: "Secret"},
	}}
	rec := &types.Record{ID: 42, Values: types.RecordValueSet{
		&types.RecordValue{Name: "title", Value: "Policy A (копия)"},
		&types.RecordValue{Name: "password", Value: "s3cr3t"},
	}}

	out := makeDuplicateRecordResult(mod, rec, []string{"file 'a.txt' was not copied: open failed"})

	if out.Record.Values.Get("password", 0).Value != secrets.Mask {
		t.Fatalf("secret must be masked, got %q", out.Record.Values.Get("password", 0).Value)
	}
	if out.Record.Values.Get("title", 0).Value != "Policy A (копия)" {
		t.Fatalf("plain value must pass through, got %q", out.Record.Values.Get("title", 0).Value)
	}
	// исходная запись не мутирует
	if rec.Values.Get("password", 0).Value != "s3cr3t" {
		t.Fatalf("source record mutated: %q", rec.Values.Get("password", 0).Value)
	}

	body, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"warnings":["file 'a.txt' was not copied: open failed"]`) {
		t.Fatalf("warnings missing in JSON: %s", body)
	}
	if strings.Contains(string(body), "s3cr3t") {
		t.Fatalf("plaintext secret leaked into JSON: %s", body)
	}

	// без warnings поле опускается
	out = makeDuplicateRecordResult(mod, rec, nil)
	body, err = json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "warnings") {
		t.Fatalf("empty warnings must be omitted: %s", body)
	}
}
