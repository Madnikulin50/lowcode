package three

import (
	"encoding/json"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func TestRecoverSpacedFileIDs(t *testing.T) {
	wire := pyx.M{"outputs": pyx.M{
		"documents": pyx.L{pyx.M{"id": "doc1", "sourceRefs": pyx.L{
			pyx.M{"fileId": " f 1", "page": int64(216), "region": nil},
			pyx.M{"fileId": "f1", "page": int64(215), "region": nil},
		}}},
		"pdComments": pyx.L{pyx.M{"id": "c1", "sourceRefs": pyx.L{
			pyx.M{"fileId": " f 1 ", "page": int64(216), "region": nil},
		}}},
		"entities": pyx.L{pyx.M{"id": "e0", "values": pyx.L{pyx.M{
			"field": "class_KS", "sourceTokens": pyx.L{pyx.M{"fileId": "f 1 ", "page": int64(216), "tokenId": "n7:0"}},
		}}}},
	}}
	got, journal := RecoverSpacedFileIDs(wire)
	if journal == nil || pyx.Num(journal["normalizedFileIds"]) != 3 {
		t.Fatalf("journal=%v, want 3 normalized fileIds", journal)
	}
	refs := references(got["outputs"])
	if len(refs) != 3 {
		t.Fatalf("refs=%d, want 3", len(refs))
	}
	known := map[pyx.RefKey]bool{{FileID: "f1", Page: 215}: true, {FileID: "f1", Page: 216}: true}
	for _, r := range refs {
		if !known[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(r["page"])}] {
			t.Fatalf("unknown ref after recovery: %v", r)
		}
	}
	if again, j2 := RecoverSpacedFileIDs(got); j2 != nil || again == nil {
		t.Fatalf("expected idempotent no-op, got %v", j2)
	}
}

func TestRecoverRowCheckCoverageForeignOriginal(t *testing.T) {
	wire := pyx.M{"outputs": pyx.M{
		"rowChecks": pyx.L{pyx.M{"rowId": "r1", "verdict": "pass", "checkedSourceRefs": pyx.L{}}},
	}}
	ctx := pyx.M{
		"rowContextHashes": pyx.M{"r1": "hash1"},
		"originalPages":    pyx.L{pyx.M{"fileId": "f1", "page": int64(120)}},
		"rows": pyx.L{pyx.M{"id": "r1", "entityIds": pyx.L{}, "sourceRefs": pyx.L{
			pyx.M{"fileId": "f1", "page": int64(64), "region": nil},
		}}},
	}
	got, _ := RecoverRowCheckCoverage(wire, ctx)
	checks := pyx.GetL(pyx.GetM(got, "outputs"), "rowChecks")
	if len(checks) != 1 {
		t.Fatalf("checks=%v", checks)
	}
	cm := checks[0].(pyx.M)
	if pyx.GetS(cm, "verdict") != "needs_review" || len(pyx.GetL(cm, "checkedSourceRefs")) != 0 {
		t.Fatalf("expected needs_review without foreign refs, got %v", cm)
	}
}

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
