package formula_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// selectionBundle — порт B из test_operation_selection (реестр с selectionContract).
func selectionBundle(t *testing.T) pyx.M {
	t.Helper()
	for _, b := range formula.Registries() {
		if b["selectionContract"] != nil {
			return b
		}
	}
	t.Fatal("no selectionContract bundle")
	return nil
}

var operationFor = map[string]string{
	"MEASURED-QUANTITY":   "FACADE-PAINT",
	"RECT-AREA":           "FACADE-PAINT",
	"TRIANGLE-AREA":       "FACADE-PAINT",
	"TRAPEZOID-AREA":      "FACADE-PAINT",
	"NET-AREA":            "FACADE-PAINT",
	"AREA-SHARE":          "FACADE-PLASTER",
	"LAYER-VOLUME":        "FACADE-PLASTER",
	"PROCUREMENT-RESERVE": "MATERIAL-PROCURE",
}

// selectedFixture — порт tests/test_operation_selection.selected.
func selectedFixture(t *testing.T, id string, operation string) (pyx.M, pyx.M, pyx.L) {
	t.Helper()
	m, r, e := caseFixture(t, id, nil, "")
	m["calculationTemplates"] = formula.Pin(selectionBundle(t))
	for _, k := range []string{"scope", "kind", "quantity", "formula", "calculationTemplate", "calculationReference"} {
		delete(r, k)
	}
	if operation == "" {
		operation = operationFor[id]
	}
	r["operationChoice"] = pyx.M{"id": operation, "method": id, "reason": "Подтверждённая операция и геометрия синтетического примера.",
		"quantityParameterId": map[bool]any{true: "base", false: nil}[id == "PROCUREMENT-RESERVE"]}
	return m, r, e
}

func expandedSelection(t *testing.T, m pyx.M, r pyx.M) pyx.M {
	t.Helper()
	key := "rows"
	if op := pyx.GetS(pyx.GetM(r, "operationChoice"), "id"); op == "MATERIAL-PROCURE" || op == "OTHER-MATERIAL" {
		key = "materials"
	}
	out, err := formula.Expand(m, pyx.M{"outputs": pyx.M{key: pyx.L{r}}})
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	return pyx.GetL(pyx.GetM(out, "outputs"), key)[0].(pyx.M)
}

func TestAllTemplatesUseValidOperation(t *testing.T) {
	for _, c := range casesFixture {
		m, r, e := selectedFixture(t, c.id, "")
		r = expandedSelection(t, m, r)
		out := calcFixture(m, r, e)
		q, checks := quantityOf(t, out, 0)
		qn, _ := contracts.Number(q)
		wn, _ := contracts.Number(c.want)
		if !qn.Equal(wn) || len(checks) != 0 {
			t.Errorf("%s: quantity=%q checks=%v", c.id, q, checks)
		}
		ref := pyx.GetM(pyx.GetL(out, "rows")[0].(pyx.M), "operationReference")
		if pyx.GetS(ref, "operationId") != operationFor[c.id] {
			t.Errorf("%s: operationId=%v", c.id, pyx.Get(ref, "operationId"))
		}
	}
}

func TestIncompatibleFormulaKindAndUnitBlockOnlyAffectedRow(t *testing.T) {
	m, r, e := selectedFixture(t, "AREA-SHARE", "ROOF-INSTALL")
	r = expandedSelection(t, m, r)
	out := calcFixture(m, r, e)
	_, checks := quantityOf(t, out, 0)
	if !containsCheck(checks, "operation_template_mismatch") {
		t.Errorf("template mismatch checks=%v", checks)
	}
	m, r, e = selectedFixture(t, "RECT-AREA", "")
	r = expandedSelection(t, m, r)
	r["kind"] = "material"
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "operation_kind_mismatch") {
		t.Errorf("kind mismatch checks=%v", checks)
	}
	m, r, e = selectedFixture(t, "RECT-AREA", "")
	r = expandedSelection(t, m, r)
	r["unit"] = "m3"
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "operation_unit_mismatch") {
		t.Errorf("unit mismatch checks=%v", checks)
	}
	m, r, e = selectedFixture(t, "RECT-AREA", "")
	good := expandedSelection(t, m, r)
	bad := pyx.DeepCopyM(good)
	bad["id"] = "bad"
	bad["unit"] = "m3"
	out = calcFixture(m, good, e)
	q, _ := quantityOf(t, out, 0)
	qn, _ := contracts.Number(q)
	wn, _ := contracts.Number("40")
	if !qn.Equal(wn) {
		t.Errorf("good row quantity=%q", q)
	}
	out = calcFixture(m, bad, e)
	if q, _ := quantityOf(t, out, 0); q != "" {
		t.Errorf("bad row quantity=%q", q)
	}
}

func TestOperationAndTemplateProvenanceTamperingRejected(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"title", "Подмена"},
		{"version", "old"},
		{"operationId", "ROOF-INSTALL"},
	} {
		m, r, e := selectedFixture(t, "RECT-AREA", "")
		r = expandedSelection(t, m, r)
		pyx.GetM(r, "operationReference")[tc.key] = tc.value
		out := calcFixture(m, r, e)
		_, checks := quantityOf(t, out, 0)
		if !containsCheck(checks, "operation_reference_mismatch") {
			t.Errorf("%s checks=%v", tc.key, checks)
		}
	}
	m, r, e := selectedFixture(t, "RECT-AREA", "")
	r = expandedSelection(t, m, r)
	pyx.GetM(r, "operationChoice")["reason"] = ""
	out := calcFixture(m, r, e)
	_, checks := quantityOf(t, out, 0)
	if !containsCheck(checks, "operation_selection_invalid") {
		t.Errorf("empty reason checks=%v", checks)
	}
}

func TestMissingFactsAndReserveRestrictionsNotBypassed(t *testing.T) {
	m, r, e := selectedFixture(t, "RECT-AREA", "")
	pyx.GetM(r, "inputs")["length"] = nil
	r = expandedSelection(t, m, r)
	out := calcFixture(m, r, e)
	if q, _ := quantityOf(t, out, 0); q != "" {
		t.Errorf("missing fact quantity=%q", q)
	}
	m, r, e = selectedFixture(t, "PROCUREMENT-RESERVE", "")
	params := pyx.GetL(pyx.GetM(pyx.GetM(m, "projectContext"), "payload"), "parameters")
	params[0].(pyx.M)["processingAndReserveIncluded"] = true
	r = expandedSelection(t, m, r)
	out = calcFixture(m, r, e)
	_, checks := quantityOf(t, out, 0)
	if !containsCheck(checks, "template_reserve_already_included") {
		t.Errorf("reserve included checks=%v", checks)
	}
}

func TestNonstandardFormulaRequiresExplicitOtherOperation(t *testing.T) {
	m, r, e := selectedFixture(t, "RECT-AREA", "OTHER-WORK")
	pyx.GetM(r, "operationChoice")["method"] = "custom"
	r["customFormula"] = "length+height"
	r = expandedSelection(t, m, r)
	out := calcFixture(m, r, e)
	q, checks := quantityOf(t, out, 0)
	if q != "15.7" || len(checks) != 0 {
		t.Errorf("OTHER-WORK quantity=%q checks=%v", q, checks)
	}
	m, r, e = selectedFixture(t, "RECT-AREA", "")
	pyx.GetM(r, "operationChoice")["method"] = "custom"
	r["customFormula"] = "length+height"
	r = expandedSelection(t, m, r)
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "operation_template_mismatch") {
		t.Errorf("custom without OTHER checks=%v", checks)
	}
}
