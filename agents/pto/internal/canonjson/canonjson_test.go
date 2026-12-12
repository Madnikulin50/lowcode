package canonjson

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"testing"
)

// TestGoldenAgainstPython — эталонные векторы сгенерированы CPython:
//
//	json.dumps(v, ensure_ascii=False, sort_keys=True, separators=(',',':'), allow_nan=False)
//
// Байт-совместимость обязательна: sha256 канонической формы — это manifestHash
// и квитанции сохранённых ответов старой системы.
func TestGoldenAgainstPython(t *testing.T) {
	raw, err := os.ReadFile("testdata/golden.json")
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	var cases []struct {
		Value     json.RawMessage `json:"value"`
		Canonical string          `json:"canonical"`
		Sha256    string          `json:"sha256"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatalf("parse golden: %v", err)
	}
	if len(cases) == 0 {
		t.Fatal("no golden cases")
	}
	for i, tc := range cases {
		v, err := ParseCanonical(tc.Value)
		if err != nil {
			t.Fatalf("case %d: parse: %v", i, err)
		}
		got, err := Canonical(v)
		if err != nil {
			t.Fatalf("case %d: canonical: %v", i, err)
		}
		if got != tc.Canonical {
			t.Errorf("case %d canonical:\n got  %q\n want %q", i, got, tc.Canonical)
		}
		sum := sha256.Sum256([]byte(got))
		if d := hex.EncodeToString(sum[:]); d != tc.Sha256 {
			t.Errorf("case %d sha256: got %s want %s", i, d, tc.Sha256)
		}
	}
}

func TestFloatRepr(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{1.0, "1.0"},
		{100.0, "100.0"},
		{0.1, "0.1"},
		{1.5, "1.5"},
		{math.Copysign(0, -1), "-0.0"},
	}
	for _, tc := range cases {
		got, err := Canonical(map[string]any{"n": tc.in})
		if err != nil {
			t.Fatalf("%v: %v", tc.in, err)
		}
		if got != `{"n":`+tc.want+`}` {
			t.Errorf("float %v: got %s want %s", tc.in, got, tc.want)
		}
	}
}

func TestRawNumber(t *testing.T) {
	got, err := Canonical(map[string]any{"v": RawNumber("4.44"), "i": json.Number("123")})
	if err != nil {
		t.Fatal(err)
	}
	if got != `{"i":123,"v":4.44}` {
		t.Errorf("got %s", got)
	}
	if _, err := Canonical(RawNumber("01")); err == nil {
		t.Error("expected error for invalid literal 01")
	}
}

func TestNaNRejected(t *testing.T) {
	nan := math.NaN()
	if _, err := Canonical(nan); err != ErrNaN {
		t.Errorf("NaN: got %v want ErrNaN", err)
	}
	inf := math.Inf(1)
	if _, err := Canonical(inf); err != ErrNaN {
		t.Errorf("Inf: got %v want ErrNaN", err)
	}
}

func TestMarshalCleanStripsNULAndInvalidUTF8(t *testing.T) {
	in := map[string]any{
		"text": "стена\x00 из кирпича\xff\xfe",
		"list": []any{"a\x00b", "\\\\u0000"},
	}
	raw, err := MarshalClean(in)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if back["text"] != "стена из кирпича\uFFFD" {
		t.Fatalf("text = %q", back["text"])
	}
	lst := back["list"].([]any)
	if lst[0] != "ab" || lst[1] != `\\u0000` {
		t.Fatalf("list = %q", lst)
	}
}
