// Порты tests/test_reviewer_context.py (unit-уровень): packed_data scope,
// split_packet, dependencies, should_pack, images_only_budget.
package three

import (
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func reviewerRef(page int64) pyx.M {
	return pyx.M{"fileId": "f", "page": page, "region": nil}
}

func TestReviewerPackedDataScope(t *testing.T) {
	facts := pyx.L{}
	for i := 0; i < 80; i++ {
		facts = append(facts, pyx.M{"id": "e" + itoa2(i), "values": pyx.M{"length": itoa2(i + 1)},
			"sourceRefs": pyx.L{reviewerRef(int64(i + 1))}})
	}
	a := pyx.M{"id": "a", "objectId": "e0", "entityIds": pyx.L{"e0"}, "inputs": pyx.L{},
		"constraintRefs": pyx.L{}, "remarkIds": pyx.L{}}
	b := pyx.M{"id": "b", "objectId": "e1", "entityIds": pyx.L{"e1"}, "inputs": pyx.L{},
		"constraintRefs": pyx.L{}, "remarkIds": pyx.L{}}
	checks := pyx.L{}
	for _, e := range facts {
		em := e.(pyx.M)
		checks = append(checks, pyx.M{"entityId": pyx.Get(em, "id"), "value": pyx.GetM(em, "values")["length"]})
	}
	report := pyx.M{"checks": checks, "proposedCorrections": pyx.L{}}
	report["sha256"] = Digest(report)
	coverage := pyx.L{}
	for i := 0; i < 80; i++ {
		coverage = append(coverage, reviewerRef(int64(i+1)))
	}
	broadIDs := pyx.L{}
	for _, e := range facts {
		broadIDs = append(broadIDs, pyx.Get(e.(pyx.M), "id"))
	}
	data := pyx.M{"rows": pyx.L{a}, "relatedObjectRows": pyx.L{b}, "entities": facts, "coverage": coverage,
		"constraints": pyx.L{
			pyx.M{"id": "global", "affectedObjectIds": pyx.L{}, "sourceRefs": pyx.L{reviewerRef(80)}, "text": "Global requirement"},
			pyx.M{"id": "linked", "affectedObjectIds": pyx.L{"e1"}, "entityId": "e2", "sourceRefs": pyx.L{reviewerRef(3)}},
			pyx.M{"id": "linked2", "affectedObjectIds": pyx.L{"e2"}, "entityId": "e3", "sourceRefs": pyx.L{reviewerRef(4)}},
			pyx.M{"id": "broad-scope", "affectedObjectIds": broadIDs, "sourceRefs": pyx.L{reviewerRef(80)}},
		},
		"unknowns": pyx.L{pyx.M{"id": "q", "rowIds": pyx.L{"a"},
			"parameterBindings": pyx.L{pyx.M{"entityId": "e4", "field": "length"}}}},
		"pdComments":          pyx.L{pyx.M{"id": "global-note", "affectedObjectIds": pyx.L{}, "text": "Global note"}},
		"parameterAnswers":    pyx.L{pyx.M{"entityId": "e0"}, pyx.M{"entityId": "e70"}},
		"formulaResearch":     pyx.L{pyx.M{"rowId": "a"}, pyx.M{"rowId": "b"}, pyx.M{"rowId": "foreign"}},
		"assignmentFacts":     pyx.L{pyx.M{"statement": "Whole project requirement"}},
		"documents":           pyx.L{pyx.M{"id": "approval", "type": "approval"}},
		"readingEvidence":     pyx.L{pyx.M{"text": "not sent twice"}},
		"numericSourceReview": report,
		"sourceNameReview":    pyx.M{"checks": checks, "sha256": "original"},
		"calculationTemplates": pyx.M{"bundleSha256": "pinned",
			"entries": pyx.L{pyx.M{"id": "template"}}},
	}
	before := canonjson.MustCanonical(data)
	got := PackedData(data, pyx.L{reviewerRef(1)}, pyx.L{reviewerRef(1), reviewerRef(80)}, ReviewerContextVersion)
	if canonjson.MustCanonical(data) != before {
		t.Fatal("input data mutated")
	}
	kept := map[string]bool{}
	for _, e := range pyx.GetL(got, "entities") {
		kept[pyx.GetS(e.(pyx.M), "id")] = true
	}
	for _, id := range []string{"e0", "e1", "e2", "e3", "e4"} {
		if !kept[id] {
			t.Fatalf("entity %s missing; kept=%v", id, kept)
		}
	}
	if len(kept) != 5 {
		t.Fatalf("kept=%v", kept)
	}
	for _, key := range []string{"constraints", "pdComments", "assignmentFacts", "documents", "calculationTemplates"} {
		if canonjson.MustCanonical(pyx.Get(got, key)) != canonjson.MustCanonical(pyx.Get(data, key)) {
			t.Fatalf("%s changed", key)
		}
	}
	if pyx.Has(got, "readingEvidence") {
		t.Fatal("readingEvidence must be dropped")
	}
	research := pyx.GetL(got, "formulaResearch")
	if len(research) != 2 {
		t.Fatalf("formulaResearch=%v", research)
	}
	if pyx.GetS(pyx.GetM(got, "numericSourceReview"), "sourceReportSha256") != pyx.GetS(report, "sha256") {
		t.Fatal("sourceReportSha256 mismatch")
	}
	packing := pyx.GetM(got, "contextPacking")
	if pyx.GetS(packing, "sourceDataSha256") != Digest(data) {
		t.Fatal("sourceDataSha256 mismatch")
	}
	if len(canonjson.MustCanonical(got)) >= 20000 {
		t.Fatal("packed data too large")
	}
	first := pyx.GetL(got, "entities")[0].(pyx.M)
	if canonjson.MustCanonical(pyx.Get(first, "values")) != canonjson.MustCanonical(pyx.Get(facts[0].(pyx.M), "values")) {
		t.Fatal("entity values changed")
	}
}

func TestReviewerSplitCoversEveryRowAndPageOnce(t *testing.T) {
	rows := []pyx.M{}
	for i := 0; i < 9; i++ {
		rows = append(rows, pyx.M{"id": itoa2(i)})
	}
	scope := pyx.L{}
	for i := 0; i < 11; i++ {
		scope = append(scope, reviewerRef(int64(i+1)))
	}
	pending := []ReviewerPacket{{rows, scope, "p0001"}}
	type leaf struct {
		rows  []pyx.M
		scope pyx.L
		key   string
	}
	leaves := []leaf{}
	for len(pending) > 0 {
		item := pending[0]
		pending = pending[1:]
		if len(item.Rows) > 1 || len(item.Scope) > 1 {
			pending = append(SplitPacket(item.Rows, item.Scope, item.PartID), pending...)
		} else {
			leaves = append(leaves, leaf{item.Rows, item.Scope, item.PartID})
		}
	}
	seenRows := map[string]int{}
	seenPages := map[int64]int{}
	seenKeys := map[string]int{}
	for _, l := range leaves {
		seenKeys[l.key]++
		for _, r := range l.rows {
			seenRows[pyx.GetS(r, "id")]++
		}
		for _, p := range l.scope {
			seenPages[pyx.Num(pyx.Get(p.(pyx.M), "page"))]++
		}
	}
	if len(seenRows) != 9 || len(seenPages) != 11 {
		t.Fatalf("rows=%v pages=%v", seenRows, seenPages)
	}
	for id, n := range seenRows {
		if n != 1 {
			t.Fatalf("row %s owned %d times", id, n)
		}
	}
	for p, n := range seenPages {
		if n != 1 {
			t.Fatalf("page %d owned %d times", p, n)
		}
	}
	if len(seenKeys) != len(leaves) {
		t.Fatal("packet keys must be unique")
	}
}

func TestReviewerNestedApplicability(t *testing.T) {
	got := dependencies(pyx.M{"sectionLinks": pyx.L{pyx.M{"objectIds": pyx.L{"far"},
		"affectedObjectIds": pyx.L{"far2"},
		"parameterBindings": pyx.L{pyx.M{"entityId": "needed", "field": "length"}}}}})
	if len(got) != 1 || !got["needed"] {
		t.Fatalf("dependencies=%v", got)
	}
}

func TestReviewerShouldPackUnknownFormat(t *testing.T) {
	if ShouldPack(pyx.M{"response_json": pyx.M{}}) {
		t.Fatal("unknown saved format must not be repacked")
	}
	if !ShouldPack(nil) {
		t.Fatal("new packet must be packed")
	}
	if !ShouldPack(pyx.M{"response_json": pyx.M{"reviewerContextPacking": pyx.M{"version": ReviewerContextVersion}}}) {
		t.Fatal("current version must be packed")
	}
	if ShouldPack(pyx.M{"response_json": pyx.M{"reviewerContextPacking": pyx.M{"version": "other"}}}) {
		t.Fatal("foreign version must not be repacked")
	}
}

func TestReviewerImagesOnlyBudget(t *testing.T) {
	for _, role := range []string{"reader", "composer"} {
		if ImagesOnlyBudget(role, pyx.M{"contextPacking": pyx.M{"version": ReviewerContextVersion}}) {
			t.Fatalf("%s must not use image-only budget", role)
		}
	}
	for _, version := range []any{nil, ReviewerContextVersionV1, ReviewerContextVersionV2, ReviewerContextVersionV3, "unknown"} {
		if ImagesOnlyBudget("reviewer", pyx.M{"contextPacking": pyx.M{"version": version}}) {
			t.Fatalf("version %v must not use image-only budget", version)
		}
	}
	if !ImagesOnlyBudget("reviewer", pyx.M{"contextPacking": pyx.M{"version": ReviewerContextVersion}}) {
		t.Fatal("v4 reviewer must use image-only budget")
	}
}

func TestPackedDataTrimsOversizedGlobalContext(t *testing.T) {
	padding := strings.Repeat("длинное описание общего вопроса без привязки к страницам ", 30)
	unknowns := pyx.L{}
	for i := 0; i < 40; i++ {
		unknowns = append(unknowns, pyx.M{
			"id": "g" + itoa2(i), "kind": "technical", "effect": "quantity",
			"rowIds": pyx.L{}, "parameterBindings": pyx.L{}, "checkedSourceRefs": pyx.L{},
			"missingItem": padding,
		})
	}
	row := pyx.M{"id": "r1", "objectId": "obj", "entityIds": pyx.L{"e1"}, "inputs": pyx.L{},
		"constraintRefs": pyx.L{}, "remarkIds": pyx.L{}}
	data := pyx.M{
		"rows": pyx.L{row}, "relatedObjectRows": pyx.L{},
		"entities":             pyx.L{pyx.M{"id": "e1", "values": pyx.M{"quantity": "50"}}},
		"unknowns":             unknowns,
		"constraints":          pyx.L{},
		"pdComments":           pyx.L{},
		"calculationTemplates": pyx.M{"bundleSha256": "pinned"},
	}
	if len(canonjson.MustCanonical(data)) <= packedDataByteBudget {
		t.Fatal("fixture must exceed packedDataByteBudget")
	}
	got := PackedData(data, pyx.L{reviewerRef(1)}, pyx.L{reviewerRef(1)}, ReviewerContextVersion)
	if sz := len(canonjson.MustCanonical(got)); sz > packedDataByteBudget {
		t.Fatalf("packed data still %d > %d", sz, packedDataByteBudget)
	}
	if len(pyx.GetL(got, "rows")) != 1 || pyx.GetS(pyx.GetL(got, "rows")[0].(pyx.M), "id") != "r1" {
		t.Fatal("scoped row lost")
	}
	if pyx.GetM(got, "calculationTemplates") == nil {
		t.Fatal("calculationTemplates lost")
	}
	if !pyx.GetB(pyx.GetM(got, "contextPacking"), "trimmedToBudget") {
		t.Fatal("expected trimmedToBudget marker")
	}
}

func TestCapReviewerOriginals(t *testing.T) {
	originals := pyx.L{}
	for p := int64(1); p <= 24; p++ {
		originals = append(originals, reviewerRef(p))
	}
	scope := pyx.L{reviewerRef(20), reviewerRef(21)}
	got := capReviewerOriginals(originals, scope, 5)
	if len(got) != 5 {
		t.Fatalf("got %d pages, want 5", len(got))
	}
	if pyx.Num(got[0].(pyx.M)["page"]) != 20 || pyx.Num(got[1].(pyx.M)["page"]) != 21 {
		t.Fatalf("scope pages not prioritized: %v", got)
	}
	seen := reviewerPages(got)
	if !seen[pyx.RefKey{FileID: "f", Page: 20}] || !seen[pyx.RefKey{FileID: "f", Page: 21}] {
		t.Fatal("missing scope page")
	}
}
