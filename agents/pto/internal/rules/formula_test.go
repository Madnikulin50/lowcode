package rules

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
)

func TestRegistryLoadsWithHashes(t *testing.T) {
	if RegistryError() != nil {
		t.Fatalf("registry: %v", RegistryError())
	}
	reg := Registry()
	if len(pyxs(reg, "rules")) == 0 || len(pyxs(reg, "stages")) == 0 {
		t.Fatal("registry empty")
	}
	if len(Registries()) < 2 {
		t.Fatal("versioned registries missing")
	}
}

func pyxs(m map[string]any, key string) []any {
	v, _ := m[key].([]any)
	return v
}

func TestFormulaBasic(t *testing.T) {
	cases := []struct {
		expr string
		in   map[string]any
		want string
	}{
		{"a*b", map[string]any{"a": "2", "b": "5"}, "10"},
		{"length*height", map[string]any{"length": "12.5", "height": "3.2"}, "40.00"},
		{"a/b", map[string]any{"a": "1", "b": "4"}, "0.25"},
		{"a+b*c", map[string]any{"a": "1", "b": "2", "c": "3"}, "7"},
		{"-a+b", map[string]any{"a": "1", "b": "2"}, "1"},
	}
	for _, tc := range cases {
		got, err := Formula(tc.expr, tc.in, nil)
		if err != nil {
			t.Fatalf("%s: %v", tc.expr, err)
		}
		if FormatF(got) != tc.want {
			t.Errorf("%s: got %s want %s", tc.expr, FormatF(got), tc.want)
		}
	}
}

func TestFormulaBlocks(t *testing.T) {
	if _, err := Formula("a/b", map[string]any{"a": "1", "b": "0"}, nil); err == nil || err.(*contracts.RuleBlock).Code != "zero_denominator" {
		t.Errorf("zero denom: %v", err)
	}
	if _, err := Formula("a+1", map[string]any{}, nil); err == nil || err.(*contracts.RuleBlock).Code != "missing_numeric_input" {
		t.Errorf("missing input: %v", err)
	}
	if _, err := Formula("a)", map[string]any{"a": "1"}, nil); err == nil {
		t.Error("syntax must fail")
	}
	if _, err := Formula("2^3", map[string]any{}, nil); err == nil {
		t.Error("power unsupported")
	}
}

func TestFormulaPrecision(t *testing.T) {
	p := 250
	got, err := Formula("length*height", map[string]any{"length": "1.23456789012345678901", "height": "9.87654321098765432101"}, &p)
	if err != nil {
		t.Fatal(err)
	}
	// Эталон CPython prec=250: точное произведение (40 значащих цифр).
	want := "12.1932631137021795224857491221237463801001"
	if FormatF(got) != want {
		t.Errorf("got %s want %s", FormatF(got), want)
	}
	// Дефолтный контекст 28 цифр округляет (эталон CPython prec=28).
	got, err = Formula("length*height", map[string]any{"length": "1.23456789012345678901", "height": "9.87654321098765432101"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if FormatF(got) != "12.19326311370217952248574912" {
		t.Errorf("default precision: got %s", FormatF(got))
	}
}

func TestFractionEval(t *testing.T) {
	r, err := FractionEval("a/b", map[string]string{"a": "1", "b": "4"})
	if err != nil {
		t.Fatal(err)
	}
	if r.RatString() != "1/4" {
		t.Errorf("got %s", r.RatString())
	}
	if _, err := FractionEval("a/b", map[string]string{"a": "1", "b": "0"}); err == nil || err.(*contracts.RuleBlock).Code != "formula_invalid" {
		t.Errorf("div zero: %v", err)
	}
}

func TestDecimalText(t *testing.T) {
	cases := map[string]string{"0": "0", "40.000": "40", "0.3600": "0.36", "465.33": "465.33"}
	for in, want := range cases {
		d, _ := contracts.Number(in)
		if got := DecimalText(d); got != want {
			t.Errorf("DecimalText(%s) = %s want %s", in, got, want)
		}
	}
}
