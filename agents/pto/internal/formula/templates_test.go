package formula_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// manifestFixture — порт tests/test_rules.manifest.
func manifestFixture(scope string) pyx.M {
	reg := rules.Registry()
	var ruleIDs []string
	selected, err := rules.SelectRules(scope, "intake", reg)
	if err != nil {
		panic(err)
	}
	_ = selected
	for _, r := range pyx.GetL(reg, "rules") {
		rm := r.(pyx.M)
		if pyx.GetS(rm, "scope") == "Общие" || pyx.GetS(rm, "scope") == scope {
			ruleIDs = append(ruleIDs, pyx.GetS(rm, "id"))
		}
	}
	supported := false
	for _, s := range pyx.GetL(reg, "supportedScopes") {
		if pyx.Str(s) == scope {
			supported = true
		}
	}
	return pyx.M{"kit": pyx.M{"id": "kit", "discipline": scope},
		"files": pyx.L{pyx.M{"id": "f", "path": "sheet.pdf", "size": int64(3)}},
		"methodology": pyx.M{"status": "Для согласования", "ruleSet": pyx.M{
			"version": pyx.Get(reg, "version"), "bundleSha256": pyx.Get(reg, "bundleSha256"),
			"supported": supported, "approvalStatus": "pending", "ruleIds": toAny(ruleIDs)}}}
}

func toAny(in []string) pyx.L {
	out := make(pyx.L, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// bundleFixture — порт BUNDLE из test_formula_templates (25.1).
func bundleFixture(t *testing.T) pyx.M {
	t.Helper()
	if formula.TemplatesError() != nil {
		t.Fatalf("templates: %v", formula.TemplatesError())
	}
	for _, b := range formula.Registries() {
		if pyx.GetS(b, "version") == "INZH-FORMULAS-2026.10-25.1" {
			return b
		}
	}
	t.Fatal("bundle INZH-FORMULAS-2026.10-25.1 not found")
	return nil
}

var casesFixture = []struct {
	id    string
	params map[string][2]string // id → (value, unit)
	unit  string
	want  string
}{
	{"MEASURED-QUANTITY", map[string][2]string{"quantity": {"223.69", "m2"}}, "m2", "223.69"},
	{"RECT-AREA", map[string][2]string{"length": {"12.5", "m"}, "height": {"3.2", "m"}}, "m2", "40"},
	{"TRIANGLE-AREA", map[string][2]string{"base": {"10", "m"}, "height": {"4", "m"}}, "m2", "20"},
	{"TRAPEZOID-AREA", map[string][2]string{"base_a": {"10", "m"}, "base_b": {"6", "m"}, "height": {"4", "m"}}, "m2", "32"},
	{"NET-AREA", map[string][2]string{"gross_area": {"2400", "m2"}, "opening_area": {"200", "m2"}}, "m2", "2200"},
	{"AREA-SHARE", map[string][2]string{"area": {"2400", "m2"}, "percent": {"10", "%"}}, "m2", "240"},
	{"LAYER-VOLUME", map[string][2]string{"area": {"250", "m2"}, "thickness": {"0.05", "m"}}, "m3", "12.5"},
	{"PROCUREMENT-RESERVE", map[string][2]string{"quantity": {"100", "m2"}, "percent": {"15", "%"}}, "m2", "115"},
}

// caseFixture — порт tests/test_formula_templates.case.
func caseFixture(t *testing.T, id string, params map[string][2]string, unit string) (pyx.M, pyx.M, pyx.L) {
	t.Helper()
	b := bundleFixture(t)
	if params == nil {
		for _, c := range casesFixture {
			if c.id == id {
				params = c.params
			}
		}
	}
	if unit == "" {
		for _, c := range casesFixture {
			if c.id == id {
				unit = c.unit
			}
		}
	}
	m := manifestFixture("ОКН")
	m["calculationTemplates"] = formula.Pin(b)
	entities := pyx.L{}
	inputs := pyx.M{}
	bindings := pyx.M{}
	entityIDs := pyx.L{}
	keys := []string{}
	for k := range params {
		keys = append(keys, k)
	}
	sortStrings(keys)
	for _, k := range keys {
		vu := params[k]
		entities = append(entities, pyx.M{"id": k, "name": k, "kind": "geometry", "unit": vu[1],
			"values": pyx.M{"value": vu[0]}, "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1)}}})
		inputs[k] = vu[0]
		bindings[k] = pyx.M{"entityId": k, "field": "value"}
		entityIDs = append(entityIDs, k)
	}
	r := pyx.M{"id": "r", "name": "Работа", "kind": "work", "scope": "ОКН", "objectId": "object",
		"operationKey": "fixture", "section": "Фасады", "unit": unit, "quantity": nil,
		"inputs": inputs, "inputBindings": bindings, "entityIds": entityIDs,
		"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1)}}, "ruleRefs": pyx.L{"COMMON-SOURCE-01"},
		"remarkIds": pyx.L{}, "norm": nil, "requiresDesignerApproval": false, "forbiddenForHeritage": false,
		"coveredByNorm": false, "calculationTemplate": pyx.M{"id": id, "reason": "Параметры подтверждены в синтетическом чертеже.", "quantityParameterId": nil},
		"customFormula": nil}
	if id == "PROCUREMENT-RESERVE" {
		pyx.GetM(r, "calculationTemplate")["quantityParameterId"] = "base"
		m["projectContext"] = pyx.M{"payload": pyx.M{"parameters": pyx.L{
			pyx.M{"id": "base", "value": params["quantity"][0], "unit": unit, "basis": "engineer", "preliminary": false, "processingAndReserveIncluded": false}}}}
	}
	out, err := formula.Expand(m, pyx.M{"outputs": pyx.M{"rows": pyx.L{r}}})
	if err != nil {
		t.Fatalf("expand: %v", err)
	}
	r = pyx.GetL(pyx.GetM(out, "outputs"), "rows")[0].(pyx.M)
	return m, r, entities
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func calcFixture(m pyx.M, r pyx.M, e pyx.L) pyx.M {
	return vor.CalculateVor(m, pyx.L{r}, e, pyx.L{pyx.M{"fileId": "f", "page": int64(1)}}, nil, nil, nil)
}

func quantityOf(t *testing.T, out pyx.M, idx int) (string, []string) {
	t.Helper()
	row := pyx.GetL(out, "rows")[idx].(pyx.M)
	q, _ := pyx.Get(row, "quantity").(string)
	return q, pyx.ToStrList(pyx.Get(row, "checks"))
}

func TestEightHandCalculatedExamples(t *testing.T) {
	for _, c := range casesFixture {
		m, r, e := caseFixture(t, c.id, c.params, c.unit)
		out := calcFixture(m, r, e)
		q, checks := quantityOf(t, out, 0)
		qn, qerr := contracts.Number(q)
		wn, werr := contracts.Number(c.want)
		if qerr != nil || werr != nil || !qn.Equal(wn) || len(checks) != 0 {
			t.Errorf("%s: quantity=%q checks=%v want %q", c.id, q, checks, c.want)
		}
		if !canonEqualPub(out["calculationTemplates"], formula.Pin(bundleFixture(t))) {
			t.Errorf("%s: calculationTemplates pin mismatch", c.id)
		}
	}
}

func canonEqualPub(a, b any) bool {
	return canonjson.MustCanonical(a) == canonjson.MustCanonical(b)
}

func TestLongDecimalInputsKeepExactArithmetic(t *testing.T) {
	m, r, e := caseFixture(t, "RECT-AREA", map[string][2]string{"length": {"1.23456789012345678901", "m"}, "height": {"9.87654321098765432101", "m"}}, "m2")
	out := calcFixture(m, r, e)
	q, _ := quantityOf(t, out, 0)
	if q != "12.1932631137021795224857491221237463801001" {
		t.Errorf("quantity=%q", q)
	}
	if len(pyx.GetL(out, "issues")) != 0 {
		t.Errorf("issues=%v", pyx.GetL(out, "issues"))
	}
}

func TestSourcesAndValuesRemainMandatory(t *testing.T) {
	m, r, e := caseFixture(t, "RECT-AREA", nil, "")
	pyx.GetM(r, "inputs")["length"] = "99"
	out := calcFixture(m, r, e)
	_, checks := quantityOf(t, out, 0)
	if !containsCheck(checks, "quantity_input_not_verified") {
		t.Errorf("checks=%v", checks)
	}
	m, r, e = caseFixture(t, "RECT-AREA", nil, "")
	pyx.GetM(r, "inputs")["length"] = nil
	out = calcFixture(m, r, e)
	if q, _ := quantityOf(t, out, 0); q != "" {
		t.Errorf("quantity=%q", q)
	}
	m, r, e = caseFixture(t, "RECT-AREA", nil, "")
	e[0].(pyx.M)["kind"] = "project_quantity"
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "project_quantity_cannot_replace_self_calculation") {
		t.Errorf("checks=%v", checks)
	}
}

func TestUnitsRangesAndExpressionTampering(t *testing.T) {
	m, r, e := caseFixture(t, "RECT-AREA", nil, "")
	r["unit"] = "m3"
	out := calcFixture(m, r, e)
	_, checks := quantityOf(t, out, 0)
	if !containsCheck(checks, "template_output_unit_mismatch") {
		t.Errorf("unit tamper checks=%v", checks)
	}
	m, r, e = caseFixture(t, "RECT-AREA", nil, "")
	e[0].(pyx.M)["unit"] = "mm"
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "template_input_unit_mismatch") {
		t.Errorf("input unit checks=%v", checks)
	}
	m, r, e = caseFixture(t, "RECT-AREA", nil, "")
	r["formula"] = "length*height*100"
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "formula_reference_mismatch") {
		t.Errorf("expr tamper checks=%v", checks)
	}
	m, r, e = caseFixture(t, "AREA-SHARE", map[string][2]string{"area": {"100", "m2"}, "percent": {"101", "%"}}, "m2")
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "template_parameter_out_of_range") {
		t.Errorf("range checks=%v", checks)
	}
	m, r, e = caseFixture(t, "NET-AREA", map[string][2]string{"gross_area": {"100", "m2"}, "opening_area": {"200", "m2"}}, "m2")
	out = calcFixture(m, r, e)
	if q, _ := quantityOf(t, out, 0); q != "" {
		t.Errorf("net-area negative quantity=%q", q)
	}
}

func TestReserveNeverInventedOrAppliedTwice(t *testing.T) {
	for _, change := range []struct {
		key, code string
	}{
		{"processingAndReserveIncluded", "template_reserve_already_included"},
	} {
		m, r, e := caseFixture(t, "PROCUREMENT-RESERVE", nil, "")
		params := pyx.GetL(pyx.GetM(pyx.GetM(m, "projectContext"), "payload"), "parameters")
		params[0].(pyx.M)[change.key] = true
		out := calcFixture(m, r, e)
		_, checks := quantityOf(t, out, 0)
		if !containsCheck(checks, change.code) {
			t.Errorf("%s checks=%v", change.key, checks)
		}
	}
	m, r, e := caseFixture(t, "PROCUREMENT-RESERVE", nil, "")
	params := pyx.GetL(pyx.GetM(pyx.GetM(m, "projectContext"), "payload"), "parameters")
	params[0].(pyx.M)["preliminary"] = true
	out := calcFixture(m, r, e)
	_, checks := quantityOf(t, out, 0)
	if !containsCheck(checks, "template_reserve_confirmation_missing") {
		t.Errorf("preliminary checks=%v", checks)
	}
	m, r, e = caseFixture(t, "PROCUREMENT-RESERVE", nil, "")
	params = pyx.GetL(pyx.GetM(pyx.GetM(m, "projectContext"), "payload"), "parameters")
	params[0].(pyx.M)["value"] = "250"
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "template_reserve_base_mismatch") {
		t.Errorf("base mismatch checks=%v", checks)
	}
	m, r, e = caseFixture(t, "PROCUREMENT-RESERVE", nil, "")
	delete(m, "projectContext")
	out = calcFixture(m, r, e)
	_, checks = quantityOf(t, out, 0)
	if !containsCheck(checks, "template_reserve_confirmation_missing") {
		t.Errorf("no context checks=%v", checks)
	}
}

func TestCustomAndLegacyDoNotGainTrustedConstants(t *testing.T) {
	m, r, e := caseFixture(t, "RECT-AREA", nil, "")
	pyx.GetM(r, "calculationTemplate")["id"] = "custom"
	r["customFormula"] = "length*height/2"
	out, err := formula.Expand(m, pyx.M{"outputs": pyx.M{"rows": pyx.L{r}}})
	if err != nil {
		t.Fatal(err)
	}
	r = pyx.GetL(pyx.GetM(out, "outputs"), "rows")[0].(pyx.M)
	res := calcFixture(m, r, e)
	_, checks := quantityOf(t, res, 0)
	if !containsCheck(checks, "literal_quantity_input_forbidden") {
		t.Errorf("custom constant checks=%v", checks)
	}
	delete(m, "calculationTemplates")
	delete(r, "calculationReference")
	delete(r, "calculationTemplate")
	res = calcFixture(m, r, e)
	_, checks = quantityOf(t, res, 0)
	if !containsCheck(checks, "literal_quantity_input_forbidden") {
		t.Errorf("legacy constant checks=%v", checks)
	}
	if reg, _ := formula.Registry(m); reg != nil {
		t.Error("registry must be nil without pin")
	}
}

func containsCheck(checks []string, code string) bool {
	for _, c := range checks {
		if c == code {
			return true
		}
	}
	return false
}

var _ = contracts.Number
