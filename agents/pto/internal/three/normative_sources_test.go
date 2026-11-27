// Порты tests/test_normative_sources.py: целостность корпуса, pin guards,
// bounded selection, validate reviewer/composer, pipeline с тремя ролями.
package three_test

import (
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

func TestNormativeSourceSpansExact(t *testing.T) {
	rest := pyx.M{}
	for k, v := range three.NormativeBundle {
		if k != "bundleSha256" {
			rest[k] = v
		}
	}
	if canonjson.MustSha256(rest) != pyx.GetS(three.NormativePolicy, "bundleSha256") {
		t.Fatal("bundle sha mismatch")
	}
	docs := map[string]pyx.M{}
	for _, d := range pyx.GetL(three.NormativeBundle, "documents") {
		dm := d.(pyx.M)
		docs[pyx.GetS(dm, "id")] = dm
	}
	for _, e := range pyx.GetL(three.NormativeBundle, "entries") {
		em := e.(pyx.M)
		doc := docs[pyx.GetS(em, "documentId")]
		var page pyx.M
		for _, p := range pyx.GetL(doc, "pages") {
			pm := p.(pyx.M)
			if pyx.Num(pyx.Get(pm, "page")) == pyx.Num(pyx.Get(em, "page")) {
				page = pm
			}
		}
		if page == nil {
			t.Fatalf("entry %v page missing", pyx.GetS(em, "id"))
		}
		text := []rune(pyx.GetS(page, "text"))
		start, end := int(pyx.Num(pyx.Get(em, "start"))), int(pyx.Num(pyx.Get(em, "end")))
		if end > len(text) || string(text[start:end]) != pyx.GetS(em, "text") {
			t.Fatalf("entry %v span mismatch", pyx.GetS(em, "id"))
		}
		if !pyx.GetB(em, "contextOnly") {
			t.Fatalf("entry %v must be contextOnly", pyx.GetS(em, "id"))
		}
	}
	for _, d := range docs {
		if pyx.GetS(d, "textStatus") != "extracted" {
			continue
		}
		pages := pyx.GetL(d, "pages")
		for i, p := range pages {
			if pyx.Num(pyx.Get(p.(pyx.M), "page")) != int64(i+1) {
				t.Fatalf("doc %v pages not sequential", pyx.GetS(d, "id"))
			}
		}
	}
}

func TestNormativePinAndBoundedSelection(t *testing.T) {
	if three.NormativeEnabled(pyx.M{}) {
		t.Fatal("off by default")
	}
	if !three.NormativeEnabled(pyx.M{"normativeSources": pyx.DeepCopy(three.NormativePolicy)}) {
		t.Fatal("must be on")
	}
	func() {
		defer func() {
			r := recover()
			if rb, ok := r.(*contracts.RuleBlock); !ok || rb.Code != "normative_pin_invalid" {
				t.Fatalf("panic=%v", r)
			}
		}()
		bad := pyx.DeepCopyM(three.NormativePolicy)
		bad["bundleSha256"] = "bad"
		three.NormativeEnabled(pyx.M{"normativeSources": bad})
	}()
	s := three.NormativeSelection(pyx.M{"normativeSources": pyx.DeepCopy(three.NormativePolicy)}, "composer",
		[]pyx.M{{"name": "ремонт фасада научное руководство"}})
	if len(pyx.GetL(s, "entries")) > 24 {
		t.Fatalf("entries=%d", len(pyx.GetL(s, "entries")))
	}
	chars := 0
	for _, e := range pyx.GetL(s, "entries") {
		chars += len(pyx.GetS(e.(pyx.M), "text"))
	}
	if chars > 32000 {
		t.Fatalf("chars=%d", chars)
	}
	if pyx.GetB(s, "complete") {
		t.Fatal("selection must not be complete")
	}
	for _, d := range pyx.GetL(s, "documents") {
		if pyx.GetS(d.(pyx.M), "kind") == "navigation" {
			t.Fatal("navigation doc in selection")
		}
	}
	func() {
		defer func() {
			r := recover()
			if rb, ok := r.(*contracts.RuleBlock); !ok || rb.Code != "normative_reference_outside_selection" {
				t.Fatalf("panic=%v", r)
			}
		}()
		three.NormativeReferences([]string{"foreign"}, s)
	}()
	// Неизвестный снимок недоступен в платформенном порту.
	func() {
		defer func() {
			r := recover()
			if rb, ok := r.(*contracts.RuleBlock); !ok || rb.Code != "normative_snapshot_unavailable" {
				t.Fatalf("panic=%v", r)
			}
		}()
		pin := pyx.M{"version": "INZH-NORMATIVE-SOURCES-2020.01-01.1",
			"bundleSha256": strings.Repeat("b", 64)}
		three.NormativeEnabled(pyx.M{"normativeSources": pin})
	}()
}

func normativeValidate(checks pyx.L, rows pyx.L, retain bool) map[string]bool {
	if rows == nil {
		rows = pyx.L{pyx.M{"id": "W50", "normativeProvisionIds": pyx.L{}}}
	}
	return three.ValidateNormative("reviewer", pyx.M{"outputs": pyx.M{"normativeChecks": checks}}, pyx.M{
		"rows": rows, "normativeSources": pyx.M{"entries": pyx.L{pyx.M{"id": "n1"}, pyx.M{"id": "n2"}}},
		"retainUnverifiedNormativeRemarks": retain})
}

func normativeCheck(pid string, rows []string) pyx.M {
	if rows == nil {
		rows = []string{"W50"}
	}
	ids := pyx.L{}
	for _, r := range rows {
		ids = append(ids, r)
	}
	return pyx.M{"provisionId": pid, "rowIds": ids, "verdict": "needs_review",
		"reason": "Applicability and edition require review."}
}

func mustContractPanic(t *testing.T, code string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		ce, ok := r.(*three.ContractError)
		if !ok || ce.Code != code {
			t.Fatalf("panic=%v, want %s", r, code)
		}
	}()
	fn()
}

func TestNormativeAdditionalReferencePreserved(t *testing.T) {
	checks := pyx.L{normativeCheck("n1", nil)}
	rows := pyx.L{pyx.M{"id": "W50", "normativeProvisionIds": pyx.L{}}}
	before := canonjson.MustCanonical(pyx.L{checks, rows})
	normativeValidate(checks, rows, false)
	if canonjson.MustCanonical(pyx.L{checks, rows}) != before {
		t.Fatal("inputs mutated")
	}
}

func TestNormativeSharedCheckPairs(t *testing.T) {
	normativeValidate(pyx.L{normativeCheck("n1", []string{"W01", "W50"})},
		pyx.L{pyx.M{"id": "W01", "normativeProvisionIds": pyx.L{"n1"}}, pyx.M{"id": "W50", "normativeProvisionIds": pyx.L{}}}, false)
}

func TestNormativeMissingRequiredPairsBlock(t *testing.T) {
	mustContractPanic(t, "normative_review_coverage", func() {
		normativeValidate(pyx.L{normativeCheck("n2", nil)},
			pyx.L{pyx.M{"id": "W50", "normativeProvisionIds": pyx.L{"n1"}}}, false)
	})
}

func TestNormativeDuplicatesBlock(t *testing.T) {
	for _, assigned := range []pyx.L{{}, {"n1"}} {
		mustContractPanic(t, "normative_review_scope", func() {
			normativeValidate(pyx.L{normativeCheck("n1", nil), normativeCheck("n1", nil)},
				pyx.L{pyx.M{"id": "W50", "normativeProvisionIds": assigned}}, false)
		})
	}
}

func TestNormativeForeignRowOrUnselectedBlock(t *testing.T) {
	mustContractPanic(t, "normative_review_scope", func() {
		normativeValidate(pyx.L{normativeCheck("n1", []string{"other"})}, nil, false)
	})
	mustContractPanic(t, "normative_review_reference", func() {
		normativeValidate(pyx.L{normativeCheck("foreign", nil)}, nil, false)
	})
	mustContractPanic(t, "normative_review_reference", func() {
		normativeValidate(pyx.L{normativeCheck("n1", []string{"W50", "W50"})}, nil, false)
	})
}

func TestNormativeEmptyReasonBlocks(t *testing.T) {
	c := normativeCheck("n1", nil)
	c["reason"] = " "
	mustContractPanic(t, "normative_review_reference", func() {
		normativeValidate(pyx.L{c}, nil, false)
	})
}

func TestNormativeUnverifiedRemarks(t *testing.T) {
	got := normativeValidate(pyx.L{normativeCheck("foreign", nil)}, nil, true)
	if len(got) != 1 || !got["foreign"] {
		t.Fatalf("unverified=%v", got)
	}
	mustContractPanic(t, "normative_review_coverage", func() {
		normativeValidate(pyx.L{normativeCheck("foreign", nil)},
			pyx.L{pyx.M{"id": "W50", "normativeProvisionIds": pyx.L{"n1"}}}, true)
	})
	mustContractPanic(t, "normative_review_reference", func() {
		normativeValidate(pyx.L{normativeCheck("foreign", nil)},
			pyx.L{pyx.M{"id": "W50", "normativeProvisionIds": pyx.L{"foreign"}}}, true)
	})
	mustContractPanic(t, "normative_review_scope", func() {
		normativeValidate(pyx.L{normativeCheck("foreign", []string{"other"})}, nil, true)
	})
}

func TestNormativeThreeRolesPipeline(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	m["normativeSources"] = pyx.DeepCopy(three.NormativePolicy)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, func(packet, wire pyx.M) {
		role := pyx.GetS(packet, "role")
		if role == "composer" {
			entries := pyx.GetL(pyx.GetM(packet, "normativeSources"), "entries")
			if len(entries) == 0 {
				t.Error("composer selection empty")
				return
			}
			first := pyx.Get(entries[0].(pyx.M), "id")
			for _, group := range []string{"rows", "materials"} {
				for _, r := range pyx.GetL(pyx.GetM(wire, "outputs"), group) {
					r.(pyx.M)["normativeProvisionIds"] = pyx.L{first}
				}
			}
		}
		if role == "reviewer" {
			checks := pyx.L{}
			for _, r := range pyx.GetL(pyx.GetM(packet, "data"), "rows") {
				rm := r.(pyx.M)
				for _, id := range pyx.GetL(rm, "normativeProvisionIds") {
					checks = append(checks, pyx.M{"provisionId": id, "rowIds": pyx.L{pyx.Get(rm, "id")},
						"verdict": "context_only",
						"reason":  "Synthetic review retains unverified source as context only."})
				}
			}
			pyx.GetM(wire, "outputs")["normativeChecks"] = checks
		}
	})
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v diagnostic=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"))
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d", len(requests))
	}
	for _, r := range requests {
		if pyx.Get(r, "normativeSources") == nil {
			t.Fatalf("packet %v missing normativeSources", pyx.GetS(r, "role"))
		}
	}
	result := pyx.GetM(outcome, "result")
	if pyx.Str(pyx.Get(pyx.GetL(result, "rows")[0].(pyx.M), "quantity")) != "10" {
		t.Fatalf("quantity=%v", pyx.Get(pyx.GetL(result, "rows")[0].(pyx.M), "quantity"))
	}
	refs := pyx.GetL(pyx.GetL(result, "rows")[0].(pyx.M), "normativeReferences")
	if len(refs) == 0 || pyx.GetS(refs[0].(pyx.M), "use") != "context_only" {
		t.Fatalf("normativeReferences=%v", refs)
	}
	if canonjson.MustCanonical(pyx.Get(result, "sourceFacts")) != canonjson.MustCanonical(pyx.Get(result, "effectiveFacts")) {
		t.Fatal("sourceFacts changed")
	}
}
