package vor

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// fixture — порт tests/test_project_quantities.fixture.
func fixture(page int64, subject string) (pyx.M, pyx.M) {
	if subject == "" {
		subject = "work"
	}
	ref := pyx.M{"fileId": "project", "page": page, "region": nil}
	entity := pyx.M{"id": "q", "name": "Проектная операция", "kind": "project_quantity",
		"quantitySubject": subject, "unit": "м²", "values": pyx.M{"quantity": "465.33"},
		"valueRoles": pyx.M{"quantity": "design_selected"}, "sourceRefs": pyx.L{ref}}
	row := pyx.M{"id": "work", "kind": subject, "name": "Операция", "unit": "м²", "quantity": nil,
		"programCalculatedQuantity": nil, "status": "insufficient_data", "checks": pyx.L{"quantity_inputs_missing"},
		"objectId": "wall", "operationKey": "paint", "entityIds": pyx.L{"wall", "q"}, "sourceRefs": pyx.L{ref},
		"projectQuantityBinding": pyx.M{"entityId": "q", "field": "quantity"}}
	result := pyx.M{
		"rows": pyx.L{row},
		"effectiveFacts": pyx.L{entity, pyx.M{"id": "wall", "kind": "surface", "name": "Стена", "unit": "м²", "values": pyx.M{}, "sourceRefs": pyx.L{ref}}},
		"cabinetProof": pyx.M{"composerRows": pyx.L{pyx.DeepCopy(row)}, "pages": pyx.L{ref},
			"documents": pyx.L{pyx.M{"fileId": "project", "type": "design", "isCurrent": true, "readable": true}}},
		"numericSourceReview": pyx.M{"proposedCorrections": pyx.L{}, "checks": pyx.L{
			pyx.M{"entityId": "q", "field": "quantity", "value": "465.33", "status": "matched_native", "quantityInputAllowed": false, "sourceTokens": pyx.L{}}}},
		"sourceNameReview": pyx.M{"checks": pyx.L{
			pyx.M{"entityId": "q", "status": "source_name_native", "sourceName": pyx.M{"fileId": "project", "page": page, "lineId": "name"},
				"resolved": pyx.M{"text": pyx.GetS(entity, "name"), "source": ref}}}},
	}
	return pyx.M{"projectQuantityPolicy": pyx.DeepCopy(POLICY)}, result
}

// attach — порт project_quantities.attach (в Go уже экспортируется как AttachProjectQuantities).
func attach(result pyx.M, manifest pyx.M) { AttachProjectQuantities(result, manifest) }

func TestAnyPageAndNoFakeIndependentCalculation(t *testing.T) {
	for _, page := range []int64{1, 37, 131, 248} {
		m, r := fixture(page, "work")
		before := canonjson.MustCanonical(pyx.GetL(r, "rows")[0])
		attach(r, m)
		row := pyx.GetL(r, "rows")[0].(pyx.M)
		c, ok := row["projectDocumentQuantity"].(pyx.M)
		if !ok {
			t.Fatalf("page %d: no projectDocumentQuantity", page)
		}
		if pyx.GetS(c, "value") != "465.33" {
			t.Errorf("page %d: value %v", page, pyx.Get(c, "value"))
		}
		refs := pyx.GetL(c, "sourceRefs")
		if len(refs) == 0 || pyx.Num(pyx.Get(refs[0].(pyx.M), "page")) != page {
			t.Errorf("page %d: sourceRefs %v", page, refs)
		}
		if pyx.GetB(c, "independentMeasurement") {
			t.Errorf("page %d: independentMeasurement must be false", page)
		}
		if pyx.GetS(c, "reviewStatus") != "source_verified" {
			t.Errorf("page %d: reviewStatus %v", page, pyx.Get(c, "reviewStatus"))
		}
		delete(row, "projectDocumentQuantity")
		if canonjson.MustCanonical(row) != before {
			t.Errorf("page %d: row mutated beyond claim attach", page)
		}
		report := pyx.GetM(r, "projectQuantityReport")
		if pyx.Num(pyx.Get(report, "newModelCalls")) != 0 {
			t.Errorf("page %d: newModelCalls", page)
		}
	}
}

func TestMaterialIsNotWork(t *testing.T) {
	m, r := fixture(37, "material")
	attach(r, m)
	if pyx.Num(pyx.Get(pyx.GetM(r, "projectQuantityReport"), "assignedRows")) != 1 {
		t.Fatal("assignedRows")
	}
	pyx.GetL(r, "rows")[0].(pyx.M)["kind"] = "work"
	attach(r, m)
	row := pyx.GetL(r, "rows")[0].(pyx.M)
	if _, ok := row["projectDocumentQuantity"]; ok {
		t.Fatal("work row must not claim material quantity")
	}
	found := false
	for _, i := range pyx.ToStrList(pyx.Get(pyx.GetL(pyx.GetM(r, "projectQuantityReport"), "rows")[0].(pyx.M), "issues")) {
		if i == "quantity_subject_mismatch" {
			found = true
		}
	}
	if !found {
		t.Fatal("quantity_subject_mismatch expected")
	}
}

func TestBrokenSourcesAreLocalNotGlobal(t *testing.T) {
	mutations := []func(r pyx.M){
		func(r pyx.M) { pyx.GetL(r, "effectiveFacts")[0].(pyx.M)["unit"] = "м³" },
		func(r pyx.M) { pyx.GetL(r, "effectiveFacts")[0].(pyx.M)["quantitySubject"] = "unknown" },
		func(r pyx.M) { pyx.GetL(r, "effectiveFacts")[0].(pyx.M)["valueRoles"] = pyx.M{"quantity": "range_max"} },
		func(r pyx.M) { pyx.GetL(r, "effectiveFacts")[0].(pyx.M)["kind"] = "control_estimate" },
		func(r pyx.M) { pyx.GetL(pyx.GetM(r, "cabinetProof"), "documents")[0].(pyx.M)["type"] = "estimate" },
		func(r pyx.M) { pyx.GetL(pyx.GetM(r, "cabinetProof"), "documents")[0].(pyx.M)["isCurrent"] = false },
		func(r pyx.M) { pyx.GetM(r, "cabinetProof")["pages"] = pyx.L{} },
		func(r pyx.M) { pyx.GetL(pyx.GetM(r, "numericSourceReview"), "checks")[0].(pyx.M)["status"] = "source_value_mismatch" },
		func(r pyx.M) { pyx.GetL(pyx.GetM(r, "numericSourceReview"), "checks")[0].(pyx.M)["status"] = "matched_answer" },
		func(r pyx.M) { pyx.GetL(pyx.GetM(r, "sourceNameReview"), "checks")[0].(pyx.M)["status"] = "source_name_missing" },
		func(r pyx.M) { pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows")[0].(pyx.M)["objectId"] = nil },
	}
	for i, change := range mutations {
		m, r := fixture(37, "work")
		before := canonjson.MustCanonical(pyx.GetL(r, "rows")[0])
		change(r)
		attach(r, m)
		row := pyx.GetL(r, "rows")[0].(pyx.M)
		if _, ok := row["projectDocumentQuantity"]; ok {
			t.Errorf("mutation %d: claim must not be created", i)
		}
		delete(row, "projectDocumentQuantity")
		if canonjson.MustCanonical(row) != before {
			t.Errorf("mutation %d: row mutated", i)
		}
		wantUnassigned := 0
		if pyx.GetS(pyx.GetL(r, "effectiveFacts")[0].(pyx.M), "kind") != "control_estimate" {
			wantUnassigned = 1
		}
		if got := len(pyx.GetL(pyx.GetM(r, "projectQuantityReport"), "unassignedQuantities")); got != wantUnassigned {
			t.Errorf("mutation %d: unassigned %d want %d", i, got, wantUnassigned)
		}
	}
}

func TestDuplicatesReferenceAndReview(t *testing.T) {
	m, r := fixture(37, "work")
	src := pyx.GetL(r, "rows")[0].(pyx.M)
	extra := pyx.DeepCopyM(src)
	extra["id"] = "duplicate"
	pyx.GetL(r, "rows")[0] = src
	r["rows"] = append(pyx.GetL(r, "rows"), extra)
	pyx.GetM(r, "cabinetProof")["composerRows"] = append(pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows"), pyx.DeepCopy(extra))
	attach(r, m)
	if pyx.Num(pyx.Get(pyx.GetM(r, "projectQuantityReport"), "assignedRows")) != 0 {
		t.Fatal("duplicates must not be assigned")
	}
	pyx.GetL(r, "rows")[1].(pyx.M)["sectionReference"] = pyx.M{"countedRowId": "work"}
	attach(r, m)
	if pyx.Num(pyx.Get(pyx.GetM(r, "projectQuantityReport"), "assignedRows")) != 1 {
		t.Fatal("reference row must free the counted row")
	}
	ref := pyx.GetL(src, "sourceRefs")
	pyx.GetL(r, "rows")[0].(pyx.M)["threeAgentReview"] = nil
	r["threeAgentReview"] = pyx.M{"parts": pyx.L{pyx.M{
		"rowChecks":   pyx.L{pyx.M{"rowId": "work", "verdict": "pass", "checkedSourceRefs": ref}},
		"entityChecks": pyx.L{pyx.M{"entityId": "q", "field": "quantity", "verdict": "pass", "checkedSourceRefs": ref}}}}}
	attach(r, m)
	c := pyx.GetL(r, "rows")[0].(pyx.M)["projectDocumentQuantity"].(pyx.M)
	if pyx.GetS(c, "reviewStatus") != "reviewed" {
		t.Fatalf("reviewStatus %v", pyx.Get(c, "reviewStatus"))
	}
	pyx.GetM(r, "sourceNameReview")["checks"] = pyx.L{}
	attach(r, m)
	if _, ok := pyx.GetL(r, "rows")[0].(pyx.M)["projectDocumentQuantity"]; !ok {
		t.Fatal("reviewed stays without source name review")
	}
	parts := pyx.GetL(pyx.GetM(r, "threeAgentReview"), "parts")
	parts[0].(pyx.M)["entityChecks"] = pyx.L{pyx.M{"entityId": "q", "field": "quantity", "verdict": "needs_review", "checkedSourceRefs": ref}}
	attach(r, m)
	if _, ok := pyx.GetL(r, "rows")[0].(pyx.M)["projectDocumentQuantity"]; ok {
		t.Fatal("needs_review must suppress the claim")
	}
}

func TestLegacyUnchangedWithoutPin(t *testing.T) {
	_, r := fixture(37, "work")
	before := canonjson.MustCanonical(r)
	attach(r, pyx.M{})
	if canonjson.MustCanonical(r) != before {
		t.Fatal("result without pin must be unchanged")
	}
	if got := len(Register(pyx.GetL(r, "effectiveFacts"))); got != 1 {
		t.Fatalf("register %d", got)
	}
}

// compound — порт tests/test_quantity_accounting.compound.
func compound(mode string, reviewed bool) (pyx.M, pyx.M) {
	if mode == "" {
		mode = "parent"
	}
	m, r := fixture(37, "work")
	m["quantityAccountingPolicy"] = pyx.DeepCopy(QuantityAccountingPolicy)
	ref := pyx.GetL(pyx.GetL(r, "rows")[0].(pyx.M), "sourceRefs")
	parent := pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows")[0].(pyx.M)
	parent["quantityAccounting"] = pyx.M{"mode": mode, "parentRowId": nil, "componentRowIds": pyx.L{"child"},
		"reason": "Комплекс и его состав сохраняются без двойного начисления.", "sourceRefs": ref}
	parent["compositionScope"] = pyx.M{"objectIds": pyx.L{"wall"}}
	child := pyx.DeepCopyM(parent)
	child["id"] = "child"
	child["name"] = "Подоперация"
	child["operationKey"] = "prepare"
	child["unit"] = "м³"
	child["projectQuantityBinding"] = nil
	child["quantityAccounting"] = pyx.M{"mode": "component", "parentRowId": "work", "componentRowIds": pyx.L{},
		"reason": "Раскрывает состав комплекса.", "sourceRefs": ref}
	pyx.GetM(r, "cabinetProof")["composerRows"] = append(pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows"), child)
	decision := "assigned"
	if mode == "components" {
		decision = "reference"
	}
	pyx.GetM(r, "cabinetProof")["projectQuantityDecisions"] = pyx.L{pyx.M{"entityId": "q", "field": "quantity",
		"decision": decision, "rowIds": pyx.L{"work"}, "reason": "Итог учтён у комплекса в исходном измерителе.", "sourceRefs": ref}}
	rowChild := pyx.DeepCopyM(child)
	rowChild["quantity"] = "2"
	rowChild["programCalculatedQuantity"] = "2"
	rowChild["kind"] = "work"
	r["rows"] = append(pyx.GetL(r, "rows"), rowChild)
	if reviewed {
		r["threeAgentReview"] = pyx.M{"parts": pyx.L{pyx.M{
			"rowChecks": pyx.L{
				pyx.M{"rowId": "work", "verdict": "pass", "checkedSourceRefs": ref},
				pyx.M{"rowId": "child", "verdict": "pass", "checkedSourceRefs": ref}},
			"entityChecks": pyx.L{pyx.M{"entityId": "q", "field": "quantity", "verdict": "pass", "checkedSourceRefs": ref}}}}}}
	attach(r, m)
	return m, r
}

func TestComplexParentAndDifferentChildUnit(t *testing.T) {
	_, r := compound("parent", true)
	if pyx.Num(pyx.Get(pyx.GetM(r, "quantityAccountingReport"), "unresolvedQuantities")) != 0 {
		t.Fatal("unresolvedQuantities")
	}
	byRow := map[string]pyx.M{}
	for _, a := range pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "rows") {
		am := a.(pyx.M)
		byRow[pyx.GetS(am, "rowId")] = am
	}
	if pyx.GetS(byRow["work"], "status") != "counted" {
		t.Errorf("work status %v", pyx.Get(byRow["work"], "status"))
	}
	if pyx.GetS(byRow["child"], "status") != "reference" {
		t.Errorf("child status %v", pyx.Get(byRow["child"], "status"))
	}
	rows := pyx.GetL(r, "rows")
	if pyx.GetS(rows[1].(pyx.M), "quantity") != "2" {
		t.Error("child independent calculation retained")
	}
	if pyx.GetS(pyx.GetM(rows[0].(pyx.M), "projectDocumentQuantity"), "value") != "465.33" {
		t.Error("parent project quantity value")
	}
}

func TestComponentCountingKeepsParentReference(t *testing.T) {
	_, r := compound("components", true)
	byRow := map[string]pyx.M{}
	for _, a := range pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "rows") {
		am := a.(pyx.M)
		byRow[pyx.GetS(am, "rowId")] = am
	}
	if pyx.GetB(byRow["work"], "includedInQuantity") {
		t.Error("parent must not be included in components mode")
	}
	if !pyx.GetB(byRow["child"], "includedInQuantity") {
		t.Error("component must be included")
	}
	cov := pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "coverage")
	if pyx.GetS(cov[0].(pyx.M), "status") != "reference" {
		t.Errorf("coverage status %v", pyx.Get(cov[0].(pyx.M), "status"))
	}
}

func TestLocalReviewFailureAndStickyRejection(t *testing.T) {
	_, r := compound("parent", false)
	for _, a := range pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "rows") {
		if pyx.GetS(a.(pyx.M), "status") != "needs_review" {
			t.Errorf("status %v", pyx.Get(a.(pyx.M), "status"))
		}
	}
	if pyx.GetB(pyx.GetM(r, "quantityAccountingReport"), "blocksWholeProject") {
		t.Error("blocksWholeProject must be false")
	}
	m, r := compound("parent", true)
	parts := pyx.GetL(pyx.GetM(r, "threeAgentReview"), "parts")
	reject := pyx.M{"rowChecks": pyx.L{pyx.M{"rowId": "child", "verdict": "reject", "checkedSourceRefs": pyx.L{}}}, "entityChecks": pyx.L{}}
	pyx.GetM(r, "threeAgentReview")["parts"] = append(pyx.L{reject}, parts...)
	attach(r, m)
	groups := pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "groups")
	found := false
	for _, i := range pyx.ToStrList(pyx.Get(groups[0].(pyx.M), "issues")) {
		if i == "compound_review_pending" {
			found = true
		}
	}
	if !found {
		t.Error("compound_review_pending expected")
	}
}

func TestCopiedTotalDifferentOperationBlockedLocally(t *testing.T) {
	m, r := compound("parent", true)
	child := pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows")[1].(pyx.M)
	child["projectQuantityBinding"] = pyx.M{"entityId": "q", "field": "quantity"}
	child["unit"] = "м²"
	attach(r, m)
	for _, a := range pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "rows") {
		if pyx.GetB(a.(pyx.M), "includedInQuantity") {
			t.Error("copied total must not be included")
		}
	}
	found := false
	for _, i := range pyx.ToStrList(pyx.Get(pyx.GetL(r, "rows")[0].(pyx.M)["quantityAccounting"].(pyx.M), "issues")) {
		if i == "project_quantity_multiple_owners" {
			found = true
		}
	}
	if !found {
		t.Error("project_quantity_multiple_owners expected on row 0")
	}
}

func TestAllQuantitiesCoveredEvenWithoutDecision(t *testing.T) {
	m, r := compound("parent", true)
	for i := 0; i < 18; i++ {
		e := pyx.DeepCopyM(pyx.GetL(r, "effectiveFacts")[0])
		e["id"] = "unbound-" + pyx.Str(i)
		e["name"] = "Проектная позиция " + pyx.Str(i)
		pyx.GetL(r, "effectiveFacts")[0] = pyx.GetL(r, "effectiveFacts")[0]
		r["effectiveFacts"] = append(pyx.GetL(r, "effectiveFacts"), e)
	}
	attach(r, m)
	coverage := pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "coverage")
	if len(coverage) != 19 {
		t.Fatalf("coverage %d", len(coverage))
	}
	if pyx.Num(pyx.Get(pyx.GetM(r, "quantityAccountingReport"), "unresolvedQuantities")) != 18 {
		t.Fatal("unresolvedQuantities")
	}
	for _, c := range coverage {
		cm := c.(pyx.M)
		if pyx.GetS(cm, "reason") == "" || len(pyx.GetL(cm, "sourceRefs")) == 0 {
			t.Error("coverage reason/sourceRefs")
		}
	}
	if pyx.Num(pyx.Get(pyx.GetM(r, "quantityAccountingReport"), "newModelCalls")) != 0 {
		t.Error("newModelCalls must be 0")
	}
}

func TestMissingParentMixedMaterialAndForeignSources(t *testing.T) {
	mutations := []func(r pyx.M){
		func(r pyx.M) {
			pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows")[0].(pyx.M)["quantityAccounting"].(pyx.M)["componentRowIds"] = pyx.L{"missing"}
		},
		func(r pyx.M) { pyx.GetL(r, "rows")[1].(pyx.M)["kind"] = "material" },
		func(r pyx.M) {
			pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows")[1].(pyx.M)["quantityAccounting"].(pyx.M)["parentRowId"] = "missing"
		},
		func(r pyx.M) {
			pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows")[1].(pyx.M)["quantityAccounting"].(pyx.M)["sourceRefs"] =
				pyx.L{pyx.M{"fileId": "foreign", "page": int64(1)}}
		},
	}
	for i, mutate := range mutations {
		m, r := compound("parent", true)
		mutate(r)
		attach(r, m)
		for _, a := range pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "rows") {
			if pyx.GetB(a.(pyx.M), "includedInQuantity") {
				t.Errorf("mutation %d: must not be included", i)
			}
		}
	}
}

func TestAccountingNoPinLeavesResultUnchanged(t *testing.T) {
	m, r := fixture(37, "work")
	if ProjectQuantityReport(r, m) == nil {
		t.Fatal("report with pin")
	}
	m2, r2 := fixture(37, "work")
	before := canonjson.MustCanonical(r2)
	if ProjectQuantityReport(r2, m2) == nil {
		t.Fatal("report with pin present")
	}
	// report без пина — nil и результат не меняется.
	plain, r3 := fixture(37, "work")
	delete(plain, "projectQuantityPolicy")
	before3 := canonjson.MustCanonical(r3)
	if AccountingReport(r3, plain) != nil {
		t.Fatal("accounting without pins must be nil")
	}
	if canonjson.MustCanonical(r3) != before3 {
		t.Fatal("result without pin must be unchanged")
	}
	_ = before
}

func TestRelatedQuantityRows(t *testing.T) {
	_, r := compound("parent", true)
	out := pyx.M{"rows": pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows"),
		"projectQuantityDecisions": pyx.GetL(pyx.GetM(r, "cabinetProof"), "projectQuantityDecisions")}
	rel := RelatedQuantityRows(out, "child")
	rows := pyx.GetL(rel, "rows")
	if pyx.GetS(rows[0].(pyx.M), "id") != "work" {
		t.Fatalf("related rows[0] %v", pyx.GetS(rows[0].(pyx.M), "id"))
	}
}

func TestExclusionRequiresIndependentScopedReview(t *testing.T) {
	m, r := compound("parent", true)
	r["rows"] = pyx.L{}
	pyx.GetM(r, "cabinetProof")["composerRows"] = pyx.L{}
	d := pyx.GetL(pyx.GetM(r, "cabinetProof"), "projectQuantityDecisions")[0].(pyx.M)
	d["decision"] = "excluded"
	d["rowIds"] = pyx.L{}
	d["reason"] = "Эта проектная позиция относится к исключённой рабочей редакции."
	attach(r, m)
	cov := pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "coverage")
	if pyx.GetS(cov[0].(pyx.M), "status") != "needs_binding" {
		t.Fatalf("status %v", pyx.Get(cov[0].(pyx.M), "status"))
	}
	parts := pyx.GetL(pyx.GetM(r, "threeAgentReview"), "parts")
	parts[0].(pyx.M)["projectQuantityChecks"] = pyx.L{pyx.M{"entityId": "q", "field": "quantity", "verdict": "pass",
		"checkedSourceRefs": pyx.Get(d, "sourceRefs"), "reason": "Проверена неприменимость по оригиналу."}}
	attach(r, m)
	cov = pyx.GetL(pyx.GetM(r, "quantityAccountingReport"), "coverage")
	if pyx.GetS(cov[0].(pyx.M), "status") != "excluded" {
		t.Fatalf("status after review %v", pyx.Get(cov[0].(pyx.M), "status"))
	}
}
