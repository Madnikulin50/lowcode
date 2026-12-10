// Порты tests/test_dimension_inventory.py: покрытие подписей, кэш страниц,
// связи видов, reconcile — без вызовов модели и мутаций входа.
package three

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func dimLine(id, text string, y, x float64, tokens ...[3]string) pyx.M {
	tokenList := pyx.L{}
	for _, t := range tokens {
		tokenList = append(tokenList, pyx.M{"id": t[0], "literal": t[1], "unit": t[2],
			"bboxPt": pyx.L{x, y, x + 30, y + 12}})
	}
	return pyx.M{"id": id, "text": text, "bboxPt": pyx.L{x, y, x + 140, y + 12}, "tokens": tokenList}
}

func dimPage(lines []pyx.M, number int64) pyx.M {
	nativeLines := pyx.L{dimLine("scale", "Масштаб 1:100", 40, 70)}
	for _, l := range lines {
		nativeLines = append(nativeLines, l)
	}
	return pyx.M{"fileId": "f", "page": number, "pagePdfSha256": Digest(pyx.L{"page", number}),
		"widthPt": 1000.0, "heightPt": 700.0, "nativeLines": nativeLines,
		"ocrLines": pyx.L{}, "ocrStatus": "not_required", "ocrDecision": pyx.M{"required": false}}
}

func dimFact(id string, number int64, value, token, kind string) pyx.M {
	return pyx.M{"id": id, "name": "Основание лестницы", "kind": kind, "unit": "mm",
		"values":       pyx.M{"width": value},
		"sourceRefs":   pyx.L{pyx.M{"fileId": "f", "page": number}},
		"sourceTokens": pyx.M{"width": pyx.L{pyx.M{"fileId": "f", "page": number, "tokenId": token}}}}
}

func dimCoverage(numbers ...int64) pyx.L {
	out := pyx.L{}
	for _, n := range numbers {
		out = append(out, pyx.M{"fileId": "f", "page": n, "status": "read"})
	}
	return out
}

func dimQuestion(cause string) pyx.M {
	return pyx.M{"id": "q", "kind": "technical", "effect": "quantity", "cause": cause,
		"objectId": "base", "rowIds": pyx.L{},
		"parameterBindings": pyx.L{pyx.M{"entityId": "e", "field": "width"}},
		"missingItem":       "Проверить охват граней основания лестницы",
		"checkedSourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1)}}, "decisionKey": "base:face_coverage"}
}

func TestDimensionRetainedPageChecksEqualFullScan(t *testing.T) {
	pages := []pyx.M{
		dimPage([]pyx.M{dimLine("n1", "1200 x 500", 100, 70, [3]string{"n1:0", "1200", ""}, [3]string{"n1:1", "500", ""})}, 1),
		dimPage([]pyx.M{dimLine("n1", "1200 x 500", 100, 70, [3]string{"n1:0", "1200", ""}, [3]string{"n1:1", "500", ""})}, 2),
	}
	entities := []pyx.M{dimFact("e1", 1, "1200", "n1:0", "geometry"), dimFact("e2", 2, "1200", "n1:0", "geometry")}
	cache := map[string]pyx.M{}
	stats := pyx.M{"checkedPages": int64(0), "reusedPages": int64(0)}
	loaded := []int64{}
	load := func(refs pyx.L) pyx.L {
		out := pyx.L{}
		for _, r := range refs {
			n := pyx.Num(pyx.Get(r.(pyx.M), "page"))
			loaded = append(loaded, n)
			out = append(out, pages[n-1])
		}
		return out
	}
	metadata := []pyx.M{}
	for _, p := range pages {
		metadata = append(metadata, pyx.M{"fileId": pyx.Get(p, "fileId"), "page": pyx.Get(p, "page"),
			"pagePdfSha256": pyx.Get(p, "pagePdfSha256")})
	}
	incremental := func() pyx.M {
		return BuildDimensionInventory(metadata, entities, nil, nil, dimCoverage(1, 2), nil, nil, false, cache, load, stats)
	}
	full := BuildDimensionInventory(pages, entities, nil, nil, dimCoverage(1, 2), nil, nil, false, nil, nil, nil)
	if canonjson.MustCanonical(incremental()) != canonjson.MustCanonical(full) {
		t.Fatal("incremental != full scan")
	}
	loaded = loaded[:0]
	if canonjson.MustCanonical(incremental()) != canonjson.MustCanonical(full) {
		t.Fatal("cached scan differs")
	}
	if len(loaded) != 0 {
		t.Fatalf("cache hit must not reload: %v", loaded)
	}
	// Изменение значения инвалидирует только свою страницу.
	entities[0]["values"].(pyx.M)["width"] = "1500"
	full = BuildDimensionInventory(pages, entities, nil, nil, dimCoverage(1, 2), nil, nil, false, nil, nil, nil)
	if canonjson.MustCanonical(incremental()) != canonjson.MustCanonical(full) {
		t.Fatal("after change: incremental != full")
	}
	if len(loaded) != 1 || loaded[0] != 1 {
		t.Fatalf("loaded=%v want [1]", loaded)
	}
	// Испорченный кэш пересобирается из источника (одна запись).
	loaded = loaded[:0]
	for _, entry := range cache {
		pyx.GetL(entry, "annotations")[0].(pyx.M)["status"] = "forged"
		break
	}
	if canonjson.MustCanonical(incremental()) != canonjson.MustCanonical(full) {
		t.Fatal("corrupt cache must be rebuilt")
	}
	if len(loaded) != 1 {
		t.Fatalf("loaded=%v", loaded)
	}
}

func TestDimensionCompoundSecondNumber(t *testing.T) {
	p := dimPage([]pyx.M{
		dimLine("label", "Основание эвакуационной", 85, 70),
		dimLine("n1", "лестницы 1200х500", 100, 70, [3]string{"n1:0", "1200", ""}),
	}, 1)
	before := canonjson.MustCanonical(p)
	report := BuildDimensionInventory([]pyx.M{p}, nil, []pyx.M{dimQuestion("measurement_not_performed")}, nil, dimCoverage(1), nil, nil, false, nil, nil, nil)
	candidate := pyx.GetL(report, "annotations")[0].(pyx.M)
	values := pyx.ToStrList(pyx.Get(candidate, "values"))
	if len(values) != 2 || values[0] != "1200" || values[1] != "500" {
		t.Fatalf("values=%v", values)
	}
	if pyx.Get(candidate, "unit") != nil {
		t.Fatal("unitless label must not become millimetres")
	}
	if pyx.GetS(candidate, "status") != "available_unbound" {
		t.Fatalf("status=%v", pyx.GetS(candidate, "status"))
	}
	if got := pyx.ToStrList(pyx.Get(candidate, "relatedQuestionIds")); len(got) != 1 || got[0] != "q" {
		t.Fatalf("relatedQuestionIds=%v", got)
	}
	if pyx.GetS(candidate, "relationshipStatus") != "candidate_only" {
		t.Fatalf("relationshipStatus=%v", pyx.GetS(candidate, "relationshipStatus"))
	}
	if pyx.GetB(candidate, "quantityUseAllowed") {
		t.Fatal("quantityUseAllowed must be false")
	}
	if pyx.Num(pyx.Get(report, "newModelCalls")) != 0 {
		t.Fatal("newModelCalls must be 0")
	}
	if canonjson.MustCanonical(p) != before {
		t.Fatal("page mutated")
	}
}

func TestDimensionEqualValueOnAnotherPage(t *testing.T) {
	p := dimPage([]pyx.M{dimLine("n1", "1200", 100, 70, [3]string{"n1:0", "1200", ""})}, 1)
	report := BuildDimensionInventory([]pyx.M{p}, []pyx.M{dimFact("e", 2, "1200", "n1:0", "geometry")}, nil, nil, dimCoverage(1), nil, nil, false, nil, nil, nil)
	if pyx.Num(pyx.GetM(report, "counts")["available_unbound"]) != 1 {
		t.Fatalf("counts=%v", pyx.GetM(report, "counts"))
	}
}

func TestDimensionExactAnchorAndDecimalEquivalence(t *testing.T) {
	p := dimPage([]pyx.M{dimLine("n1", "+7,430", 100, 70, [3]string{"n1:0", "+7,430", ""})}, 1)
	report := BuildDimensionInventory([]pyx.M{p}, []pyx.M{dimFact("e", 1, "7.43", "n1:0", "geometry")}, nil, nil, dimCoverage(1), nil, nil, false, nil, nil, nil)
	if pyx.Num(pyx.GetM(report, "counts")["linked"]) != 1 {
		t.Fatalf("counts=%v", pyx.GetM(report, "counts"))
	}
	report = BuildDimensionInventory([]pyx.M{p}, []pyx.M{dimFact("e", 1, "7.43", "other", "geometry")}, nil, nil, dimCoverage(1), nil, nil, false, nil, nil, nil)
	if pyx.Num(pyx.GetM(report, "counts")["available_unbound"]) != 1 {
		t.Fatalf("counts=%v", pyx.GetM(report, "counts"))
	}
	if dimensionDecimalValue("-0.000") != "0" {
		t.Fatalf("decimal(-0.000)=%v", dimensionDecimalValue("-0.000"))
	}
}

func TestDimensionDuplicateSquareSize(t *testing.T) {
	p := dimPage([]pyx.M{dimLine("n1", "1200 x 1200", 100, 70, [3]string{"n1:0", "1200", ""}, [3]string{"n1:1", "1200", ""})}, 1)
	report := BuildDimensionInventory([]pyx.M{p}, []pyx.M{dimFact("e", 1, "1200", "n1:0", "geometry")}, nil, nil, dimCoverage(1), nil, nil, false, nil, nil, nil)
	if pyx.Num(pyx.GetM(report, "counts")["partially_linked"]) != 1 {
		t.Fatalf("counts=%v", pyx.GetM(report, "counts"))
	}
}

func TestDimensionThicknessOutsideCompound(t *testing.T) {
	p := dimPage([]pyx.M{dimLine("n1", "Сотовый поликарбонат 6 мм 2,1х6м", 100, 70,
		[3]string{"n1:0", "6", "мм"}, [3]string{"n1:1", "2,1", ""})}, 1)
	report := BuildDimensionInventory([]pyx.M{p}, []pyx.M{dimFact("e", 1, "6", "n1:0", "geometry")}, nil, nil, dimCoverage(1), nil, nil, false, nil, nil, nil)
	if pyx.Num(pyx.GetM(report, "counts")["available_unbound"]) != 1 {
		t.Fatalf("counts=%v", pyx.GetM(report, "counts"))
	}
	if got := pyx.ToStrList(pyx.Get(pyx.GetL(report, "annotations")[0].(pyx.M), "tokenIds")); len(got) != 1 || got[0] != "n1:1" {
		t.Fatalf("tokenIds=%v", got)
	}
}

func TestDimensionStampPageNumberAndScaleNotSizes(t *testing.T) {
	p := dimPage([]pyx.M{
		dimLine("sheet", "132", 10, 940),
		dimLine("label", "3000", 100, 70, [3]string{"label:0", "3000", ""}),
		dimLine("stamp", "Разраб.", 600, 70),
		dimLine("date", "2026", 620, 70),
	}, 1)
	report := BuildDimensionInventory([]pyx.M{p}, nil, nil, nil, dimCoverage(1), nil, nil, false, nil, nil, nil)
	annotations := pyx.GetL(report, "annotations")
	if len(annotations) != 1 || pyx.GetS(annotations[0].(pyx.M), "literal") != "3000" {
		t.Fatalf("annotations=%v", annotations)
	}
}

func TestDimensionUnseenFuturePageNotScanned(t *testing.T) {
	p := dimPage([]pyx.M{dimLine("n1", "1200", 100, 70, [3]string{"n1:0", "1200", ""})}, 1)
	c := dimCoverage(1)
	c[0].(pyx.M)["status"] = "no_work"
	report := BuildDimensionInventory([]pyx.M{p, dimPage(nil, 2)}, nil, nil, nil, c, nil, nil, false, nil, nil, nil)
	if pyx.Num(pyx.Get(report, "pageCount")) != 1 || pyx.Num(pyx.Get(report, "annotationCount")) != 1 ||
		pyx.Num(pyx.Get(report, "readPageCount")) != 0 {
		t.Fatalf("report=%v", report)
	}
}

func TestDimensionControlQuantityCannotCover(t *testing.T) {
	p := dimPage([]pyx.M{dimLine("n1", "1200", 100, 70, [3]string{"n1:0", "1200", ""})}, 1)
	report := BuildDimensionInventory([]pyx.M{p}, []pyx.M{dimFact("e", 1, "1200", "n1:0", "project_quantity")}, nil, nil, dimCoverage(1), nil, nil, false, nil, nil, nil)
	if pyx.Num(pyx.GetM(report, "counts")["available_unbound"]) != 1 {
		t.Fatalf("counts=%v", pyx.GetM(report, "counts"))
	}
}

func TestDimensionDeclaredCrossViewLink(t *testing.T) {
	one := dimFact("base", 1, "1200", "n1:0", "geometry")
	two := dimFact("side", 2, "1200", "n1:0", "geometry")
	two["note"] = "objectId=base; отдельная грань"
	q := dimQuestion("measurement_not_performed")
	q["parameterBindings"] = pyx.L{pyx.M{"entityId": "base", "field": "width"}, pyx.M{"entityId": "side", "field": "width"}}
	q["checkedSourceRefs"] = append(pyx.GetL(q, "checkedSourceRefs"), pyx.M{"fileId": "f", "page": int64(2)})
	entities := []pyx.M{one, two}
	before := canonjson.MustCanonical(pyx.L{one, two})
	report := BuildDimensionInventory([]pyx.M{dimPage(nil, 1), dimPage(nil, 2)}, entities, []pyx.M{q}, nil, dimCoverage(1, 2), nil, nil, false, nil, nil, nil)
	if len(pyx.GetL(report, "objectLinks")) != 2 {
		t.Fatalf("objectLinks=%v", pyx.GetL(report, "objectLinks"))
	}
	for _, link := range pyx.GetL(report, "objectLinks") {
		if pyx.GetB(link.(pyx.M), "quantityUseAllowed") {
			t.Fatal("quantityUseAllowed must be false")
		}
	}
	if pyx.Num(pyx.Get(report, "resolvedQuestionCount")) != 0 {
		t.Fatalf("resolvedQuestionCount=%v", pyx.Get(report, "resolvedQuestionCount"))
	}
	if canonjson.MustCanonical(pyx.L{one, two}) != before {
		t.Fatal("entities mutated")
	}
}

func TestDimensionKnownLaterParameterReconciles(t *testing.T) {
	q := dimQuestion("missing_parameter")
	source := dimFact("e", 2, "1200", "n1:0", "geometry")
	original := canonjson.MustCanonical(q)
	report := BuildDimensionInventory([]pyx.M{dimPage(nil, 2)}, []pyx.M{source}, []pyx.M{q}, nil, dimCoverage(1, 2), nil, nil, false, nil, nil, nil)
	decisions := pyx.GetL(pyx.GetM(report, "questionReconciliation"), "decisions")
	if len(decisions) != 1 || pyx.GetS(decisions[0].(pyx.M), "status") != "found_in_project" {
		t.Fatalf("decisions=%v", decisions)
	}
	if canonjson.MustCanonical(q) != original {
		t.Fatal("question mutated")
	}
	if pyx.Num(pyx.Get(report, "newlyResolvedQuestionCount")) != 0 {
		t.Fatal("newlyResolvedQuestionCount must be 0")
	}
}
