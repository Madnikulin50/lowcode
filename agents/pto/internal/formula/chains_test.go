package formula_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

func chainInp(parameter string, entity string, node string, conversion string, unknown bool) pyx.M {
	source := "entity"
	switch {
	case unknown:
		source = "unknown"
	case node != "":
		source = "node"
	}
	field := "length"
	if entity == "share" || entity == "reserve" {
		field = "percent"
	} else if entity == "thickness" {
		field = "thickness"
	}
	if node != "" {
		field = ""
	}
	return pyx.M{"parameter": parameter, "source": source, "entityId": entity, "field": field,
		"nodeId": node, "conversion": conversion}
}

func chainNode(id, t, unit string, inputs pyx.L) pyx.M {
	return pyx.M{"id": id, "templateId": t, "unit": unit, "reason": "Участок и параметры подтверждены исходным чертежом.", "inputs": inputs}
}

// chainFixture — порт tests/test_calculation_chains.fixture.
func chainFixture(t *testing.T) (pyx.M, pyx.M, pyx.L) {
	t.Helper()
	m, r, es := selectedFixture(t, "LAYER-VOLUME", "")
	m["calculationChainsPolicy"] = pyx.DeepCopy(formula.ChainsPolicy)
	m["formulaInputsPolicy"] = pyx.M{"version": "INZH-VERIFIED-FORMULA-INPUTS-2026.10-27.1", "enabled": true}
	r = expandedSelection(t, m, r)
	values := []struct {
		id, v, u string
	}{
		{"width", "10", "m"}, {"height", "4", "m"}, {"ow", "2", "m"}, {"oh", "2", "m"},
		{"share", "50", "%"}, {"thickness", "20", "mm"},
	}
	entities := pyx.L{}
	for _, item := range values {
		field := "length"
		if item.id == "share" {
			field = "percent"
		} else if item.id == "thickness" {
			field = "thickness"
		}
		entities = append(entities, pyx.M{"id": item.id, "name": item.id, "kind": "dimension", "unit": item.u,
			"values": pyx.M{field: item.v}, "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": item.id}}})
	}
	_ = es
	nodes := pyx.L{
		chainNode("wall", "RECT-AREA", "m2", pyx.L{chainInp("length", "width", "", "none", false), chainInp("height", "height", "", "none", false)}),
		chainNode("opening", "RECT-AREA", "m2", pyx.L{chainInp("length", "ow", "", "none", false), chainInp("height", "oh", "", "none", false)}),
		chainNode("net", "NET-AREA", "m2", pyx.L{chainInp("gross_area", "", "wall", "none", false), chainInp("opening_area", "", "opening", "none", false)}),
		chainNode("share", "AREA-SHARE", "m2", pyx.L{chainInp("area", "", "net", "none", false), chainInp("percent", "share", "", "none", false)}),
		chainNode("volume", "LAYER-VOLUME", "m3", pyx.L{chainInp("area", "", "share", "none", false), chainInp("thickness", "thickness", "", "mm_to_m", false)}),
	}
	r["entityIds"] = pyx.L{"width", "height", "ow", "oh", "share", "thickness"}
	r["sourceRefs"] = pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": "width"}}
	r["inputs"] = pyx.M{}
	r["inputBindings"] = pyx.M{}
	r["inputModes"] = pyx.M{}
	r["calculationChain"] = pyx.M{"outputNodeId": "volume", "nodes": nodes}
	r["operationKey"] = "plaster-volume"
	return m, r, entities
}

var chainPages = pyx.L{pyx.M{"fileId": "f", "page": int64(1)}}

func chainCalc(m pyx.M, rows pyx.L, e pyx.L, cache map[string]pyx.M) pyx.M {
	return vor.CalculateVor(m, rows, e, chainPages, nil, nil, cache)
}

func chainRow(out pyx.M, idx int) pyx.M {
	return pyx.GetL(out, "rows")[idx].(pyx.M)
}

func stepValues(row pyx.M) []string {
	var out []string
	for _, s := range pyx.GetL(pyx.GetM(row, "chainReport"), "steps") {
		out = append(out, pyx.Str(pyx.Get(s.(pyx.M), "value")))
	}
	return out
}

func TestChainExactStepsAndExplicitUnits(t *testing.T) {
	m, r, e := chainFixture(t)
	out := chainCalc(m, pyx.L{r}, e, nil)
	row := chainRow(out, 0)
	if checks := pyx.ToStrList(pyx.Get(row, "checks")); len(checks) != 0 {
		t.Fatalf("checks=%v", checks)
	}
	if q := pyx.Str(pyx.Get(row, "quantity")); q != "0.36" {
		t.Errorf("quantity=%q", q)
	}
	want := []string{"40", "4", "36", "18", "0.36"}
	got := stepValues(row)
	if canonjson.MustCanonical(got) != canonjson.MustCanonical(want) {
		t.Errorf("steps=%v want %v", got, want)
	}
	if pyx.Str(pyx.Get(pyx.GetM(row, "inputs"), "v5")) != "20" {
		t.Errorf("inputs.v5=%v", pyx.Get(pyx.GetM(row, "inputs"), "v5"))
	}
	details := pyx.GetL(row, "inputDetails")
	if len(details) < 6 || pyx.Str(pyx.Get(details[5].(pyx.M), "unit")) != "mm" {
		t.Errorf("inputDetails[5]=%v", details)
	}
	report := pyx.GetM(row, "chainReport")
	if pyx.Str(pyx.Get(report, "netQuantity")) != "0.36" {
		t.Errorf("netQuantity=%v", pyx.Get(report, "netQuantity"))
	}
	if pyx.Get(report, "procurementQuantity") != nil {
		t.Errorf("procurementQuantity=%v", pyx.Get(report, "procurementQuantity"))
	}
}

func TestChainMissingParameterKeepsOtherRow(t *testing.T) {
	m, r, e := chainFixture(t)
	e[5].(pyx.M)["values"].(pyx.M)["thickness"] = nil
	other := pyx.DeepCopyM(r)
	other["id"] = "area"
	other["unit"] = "m2"
	other["operationKey"] = "plaster-area"
	pyx.GetM(other, "operationChoice")["method"] = "AREA-SHARE"
	pyx.GetM(other, "calculationTemplate")["id"] = "AREA-SHARE"
	pyx.GetM(other, "operationReference")["templateId"] = "AREA-SHARE"
	b := bundleForSha(t, pyx.GetS(pyx.GetM(m, "calculationTemplates"), "bundleSha256"))
	var tmpl pyx.M
	for _, tt := range pyx.GetL(b, "entries") {
		tm := tt.(pyx.M)
		if pyx.GetS(tm, "id") == "AREA-SHARE" {
			tmpl = tm
		}
	}
	canonjson.MustSha256(tmpl) // keep import
	ref := pyx.GetM(other, "calculationReference")
	ref["templateId"] = pyx.Get(tmpl, "id")
	ref["title"] = pyx.Get(tmpl, "title")
	ref["expression"] = pyx.Get(tmpl, "expression")
	other["formula"] = pyx.Get(tmpl, "expression")
	pyx.GetM(other, "calculationChain")["nodes"] = pyx.GetL(pyx.GetM(other, "calculationChain"), "nodes")[:4]
	pyx.GetM(other, "calculationChain")["outputNodeId"] = "share"
	out := chainCalc(m, pyx.L{r, other}, e, nil)
	if q := pyx.Get(chainRow(out, 0), "quantity"); q != nil {
		t.Errorf("row0 quantity=%v", q)
	}
	if q := pyx.Str(pyx.Get(chainRow(out, 1), "quantity")); q != "18" {
		t.Errorf("row1 quantity=%q", q)
	}
	steps := pyx.GetL(pyx.GetM(chainRow(out, 0), "chainReport"), "steps")
	if pyx.Str(pyx.Get(steps[2].(pyx.M), "value")) != "36" {
		t.Errorf("intermediate step=%v", pyx.Get(steps[2].(pyx.M), "value"))
	}
}

func bundleForSha(t *testing.T, sha string) pyx.M {
	t.Helper()
	b := formula.Registries()[sha]
	if b == nil {
		t.Fatalf("bundle %s not found", sha)
	}
	return b
}

func TestChainCyclesUnknownUnitsDisconnectedBlock(t *testing.T) {
	mutations := []struct {
		mut  func(r pyx.M)
		code string
	}{
		{func(r pyx.M) {
			pyx.GetL(pyx.GetL(pyx.GetM(r, "calculationChain"), "nodes")[0].(pyx.M), "inputs")[0].(pyx.M)["source"] = "node"
			pyx.GetL(pyx.GetL(pyx.GetM(r, "calculationChain"), "nodes")[0].(pyx.M), "inputs")[0].(pyx.M)["nodeId"] = "volume"
			pyx.GetL(pyx.GetL(pyx.GetM(r, "calculationChain"), "nodes")[0].(pyx.M), "inputs")[0].(pyx.M)["entityId"] = ""
			pyx.GetL(pyx.GetL(pyx.GetM(r, "calculationChain"), "nodes")[0].(pyx.M), "inputs")[0].(pyx.M)["field"] = ""
		}, "cycle"},
		{func(r pyx.M) {
			pyx.GetL(pyx.GetL(pyx.GetM(r, "calculationChain"), "nodes")[3].(pyx.M), "inputs")[0].(pyx.M)["nodeId"] = "outside"
		}, "reference"},
		{func(r pyx.M) {
			n := pyx.GetL(pyx.GetM(r, "calculationChain"), "nodes")
			last := n[len(n)-1].(pyx.M)
			inputs := pyx.GetL(last, "inputs")
			inputs[len(inputs)-1].(pyx.M)["conversion"] = "none"
		}, "unit"},
		{func(r pyx.M) {
			nodes := pyx.GetM(r, "calculationChain")["nodes"].(pyx.L)
			pyx.GetM(r, "calculationChain")["nodes"] = append(nodes, chainNode("unused", "RECT-AREA", "m2",
				pyx.L{chainInp("length", "width", "", "none", false), chainInp("height", "height", "", "none", false)}))
		}, "unused_node"},
	}
	for _, tc := range mutations {
		m, r, e := chainFixture(t)
		tc.mut(r)
		out := chainCalc(m, pyx.L{r}, e, nil)
		row := chainRow(out, 0)
		if pyx.Get(row, "quantity") != nil {
			t.Errorf("%s: quantity must be nil", tc.code)
		}
		if !containsCheck(pyx.ToStrList(pyx.Get(row, "checks")), "calculation_chain_"+tc.code) {
			t.Errorf("%s: checks=%v", tc.code, pyx.Get(row, "checks"))
		}
	}
}

func TestChainNegativeNetAreaNotHidden(t *testing.T) {
	m, r, e := chainFixture(t)
	e[2].(pyx.M)["values"].(pyx.M)["length"] = "30"
	out := chainCalc(m, pyx.L{r}, e, nil)
	row := chainRow(out, 0)
	if pyx.Get(row, "quantity") != nil {
		t.Error("quantity must be nil")
	}
	steps := pyx.GetL(pyx.GetM(row, "chainReport"), "steps")
	issues := pyx.ToStrList(pyx.Get(steps[2].(pyx.M), "issues"))
	if !containsCheck(issues, "negative_quantity") {
		t.Errorf("step2 issues=%v", issues)
	}
}

func TestChainReserveRequiresBasis(t *testing.T) {
	m, r, e := chainFixture(t)
	r["kind"] = "material"
	r["unit"] = "m3"
	pyx.GetM(r, "operationChoice")["id"] = "MATERIAL-PROCURE"
	pyx.GetM(r, "operationChoice")["method"] = "PROCUREMENT-RESERVE"
	pyx.GetM(r, "operationChoice")["quantityParameterId"] = "base"
	pyx.GetM(r, "calculationTemplate")["id"] = "PROCUREMENT-RESERVE"
	pyx.GetM(r, "calculationTemplate")["quantityParameterId"] = "base"
	b := bundleForSha(t, pyx.GetS(pyx.GetM(m, "calculationTemplates"), "bundleSha256"))
	var op, tmpl pyx.M
	for _, o := range pyx.GetL(b, "operations") {
		om := o.(pyx.M)
		if pyx.GetS(om, "id") == "MATERIAL-PROCURE" {
			op = om
		}
	}
	for _, tt := range pyx.GetL(b, "entries") {
		tm := tt.(pyx.M)
		if pyx.GetS(tm, "id") == "PROCUREMENT-RESERVE" {
			tmpl = tm
		}
	}
	_ = op
	oref := pyx.GetM(r, "operationReference")
	oref["operationId"] = "MATERIAL-PROCURE"
	oref["templateId"] = "PROCUREMENT-RESERVE"
	oref["title"] = pyx.Get(op, "title")
	cref := pyx.GetM(r, "calculationReference")
	cref["templateId"] = pyx.Get(tmpl, "id")
	cref["title"] = pyx.Get(tmpl, "title")
	cref["expression"] = pyx.Get(tmpl, "expression")
	r["formula"] = pyx.Get(tmpl, "expression")
	e = append(e, pyx.M{"id": "reserve", "kind": "dimension", "unit": "%", "values": pyx.M{"percent": "10"},
		"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": "reserve"}}})
	r["entityIds"] = append(pyx.GetL(r, "entityIds"), "reserve")
	nodes := pyx.GetM(r, "calculationChain")["nodes"].(pyx.L)
	pyx.GetM(r, "calculationChain")["nodes"] = append(nodes, chainNode("buy", "PROCUREMENT-RESERVE", "m3",
		pyx.L{chainInp("quantity", "", "volume", "none", false), chainInp("percent", "reserve", "", "none", false)}))
	pyx.GetM(r, "calculationChain")["outputNodeId"] = "buy"
	if q := pyx.Get(chainRow(chainCalc(m, pyx.L{r}, e, nil), 0), "quantity"); q != nil {
		t.Errorf("reserve without context quantity=%v", q)
	}
	m["projectContext"] = pyx.M{"payload": pyx.M{"parameters": pyx.L{
		pyx.M{"id": "base", "unit": "m3", "value": "0.36", "basis": "engineer", "preliminary": false, "processingAndReserveIncluded": false}}}}
	out := chainCalc(m, pyx.L{r}, e, nil)
	row := chainRow(out, 0)
	if q := pyx.Str(pyx.Get(row, "quantity")); q != "0.396" {
		t.Errorf("quantity=%q want 0.396", q)
	}
	report := pyx.GetM(row, "chainReport")
	if pyx.Str(pyx.Get(report, "netQuantity")) != "0.36" || pyx.Str(pyx.Get(report, "procurementQuantity")) != "0.396" {
		t.Errorf("net=%v procurement=%v", pyx.Get(report, "netQuantity"), pyx.Get(report, "procurementQuantity"))
	}
	params := pyx.GetL(pyx.GetM(pyx.GetM(m, "projectContext"), "payload"), "parameters")
	params[0].(pyx.M)["processingAndReserveIncluded"] = true
	out = chainCalc(m, pyx.L{r}, e, nil)
	if q := pyx.Get(chainRow(out, 0), "quantity"); q != nil {
		t.Errorf("included reserve quantity=%v", q)
	}
	m, r, e = chainFixture(t)
	r["kind"] = "material"
	r["unit"] = "m3"
	pyx.GetM(r, "operationChoice")["id"] = "MATERIAL-PROCURE"
	pyx.GetM(r, "operationChoice")["method"] = "PROCUREMENT-RESERVE"
	pyx.GetM(r, "operationChoice")["quantityParameterId"] = "base"
	pyx.GetM(r, "calculationTemplate")["id"] = "PROCUREMENT-RESERVE"
	pyx.GetM(r, "calculationTemplate")["quantityParameterId"] = "base"
	oref = pyx.GetM(r, "operationReference")
	oref["operationId"] = "MATERIAL-PROCURE"
	oref["templateId"] = "PROCUREMENT-RESERVE"
	cref = pyx.GetM(r, "calculationReference")
	cref["templateId"] = "PROCUREMENT-RESERVE"
	r["formula"] = "quantity*(1+percent/100)"
	e = append(e, pyx.M{"id": "reserve", "kind": "dimension", "unit": "%", "values": pyx.M{"percent": "10"},
		"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": "reserve"}}})
	r["entityIds"] = append(pyx.GetL(r, "entityIds"), "reserve")
	nodes = pyx.GetM(r, "calculationChain")["nodes"].(pyx.L)
	nodes = append(nodes, chainNode("buy", "PROCUREMENT-RESERVE", "m3",
		pyx.L{chainInp("quantity", "", "volume", "none", false), chainInp("percent", "reserve", "", "none", false)}))
	nodes = append(nodes, chainNode("buyAgain", "PROCUREMENT-RESERVE", "m3",
		pyx.L{chainInp("quantity", "", "buy", "none", false), chainInp("percent", "reserve", "", "none", false)}))
	pyx.GetM(r, "calculationChain")["nodes"] = nodes
	pyx.GetM(r, "calculationChain")["outputNodeId"] = "buyAgain"
	out = chainCalc(m, pyx.L{r}, e, nil)
	_, checks := quantityOf(t, out, 0)
	if !containsCheck(checks, "calculation_chain_reserve_repeated") {
		t.Errorf("repeated reserve checks=%v", checks)
	}
}

func TestChainHighPrecisionAndNoPolicyNoGraph(t *testing.T) {
	m, r, e := chainFixture(t)
	e[0].(pyx.M)["values"].(pyx.M)["length"] = "10.000000000000000001"
	out := chainCalc(m, pyx.L{r}, e, nil)
	if q := pyx.Str(pyx.Get(chainRow(out, 0), "quantity")); q != "0.36000000000000000004" {
		t.Errorf("quantity=%q", q)
	}
	delete(m, "calculationChainsPolicy")
	out = chainCalc(m, pyx.L{r}, e, nil)
	if q := pyx.Get(chainRow(out, 0), "quantity"); q != nil {
		t.Errorf("no policy quantity=%v", q)
	}
}

func TestChainDivisionAndUnapprovedFormula(t *testing.T) {
	if _, err := rules.FractionEval("a/b", map[string]string{"a": "1", "b": "0"}); err == nil {
		t.Error("division by zero must fail")
	}
	m, r, e := chainFixture(t)
	pyx.GetL(pyx.GetM(r, "calculationChain"), "nodes")[0].(pyx.M)["templateId"] = "custom"
	out := chainCalc(m, pyx.L{r}, e, nil)
	if q := pyx.Get(chainRow(out, 0), "quantity"); q != nil {
		t.Errorf("custom template quantity=%v", q)
	}
}

var _ = contracts.Number
