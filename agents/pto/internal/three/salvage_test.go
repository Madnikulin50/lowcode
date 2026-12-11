package three

import (
	"encoding/json"
	"testing"
)

func TestSalvageTruncatedJSON(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			"cut mid string in array",
			`{"outputs":{"rows":[{"id":"r1","name":"Работа А"},{"id":"r2","name":"Раб`,
			`{"outputs":{"rows":[{"id":"r1","name":"Работа А"},{"id":"r2"}]}}`,
		},
		{
			"cut after comma with partial key",
			`{"outputs":{"rows":[{"id":"r1"}],"coverage":[{"fileId":"f1","page":1}],"unk`,
			`{"outputs":{"rows":[{"id":"r1"}],"coverage":[{"fileId":"f1","page":1}]}}`,
		},
		{
			"escaped quote and backslash",
			`{"a":["ООО \"Эксперт\" \\ тест","вто`,
			`{"a":["ООО \"Эксперт\" \\ тест"]}`,
		},
		{
			"trailing complete scalar",
			`{"a":[1, 2, 3`,
			`{"a":[1, 2, 3]}`,
		},
		{
			"cut mid keyword",
			`{"a":[1, 2, tru`,
			`{"a":[1, 2]}`,
		},
		{
			"nested object cut",
			`{"a":{"b":{"c":1},"d":{"e":`,
			`{"a":{"b":{"c":1},"d":{}}}`,
		},
	}
	for _, tc := range cases {
		got, ok := SalvageTruncatedJSON(tc.in)
		if !ok {
			t.Fatalf("%s: salvage failed", tc.name)
		}
		var gm, wm any
		if err := json.Unmarshal([]byte(got), &gm); err != nil {
			t.Fatalf("%s: invalid json %q: %v", tc.name, got, err)
		}
		if err := json.Unmarshal([]byte(tc.want), &wm); err != nil {
			t.Fatal(err)
		}
		gb, _ := json.Marshal(gm)
		wb, _ := json.Marshal(wm)
		if string(gb) != string(wb) {
			t.Fatalf("%s: got %s, want %s", tc.name, gb, wb)
		}
	}
}
