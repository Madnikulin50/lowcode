// Порты tests/test_composer_chain_recovery.py (unit-уровень): lossless
// projection, rejection cases, exclusive schema, saved gate.
package three_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

// chainRecoveryFixture — манифест с chains/inputs политиками и валидная
// цепочка RECT-AREA из двух entity-измерений.
func chainRecoveryFixture(t *testing.T) (pyx.M, pyx.M, []pyx.M) {
	t.Helper()
	m := pyx.M{"kit": pyx.M{"id": "kit", "discipline": "ОКН"},
		"methodology":             pyx.M{"status": "Для согласования", "ruleSet": pyx.M{}},
		"calculationChainsPolicy": pyx.DeepCopy(formula.ChainsPolicy),
		"formulaInputsPolicy":     pyx.M{"version": "INZH-VERIFIED-FORMULA-INPUTS-2026.10-27.1", "enabled": true}}
	for _, b := range formula.Registries() {
		if b["selectionContract"] != nil {
			m["calculationTemplates"] = formula.Pin(b)
			break
		}
	}
	if m["calculationTemplates"] == nil {
		t.Fatal("no selection bundle")
	}
	inputs := pyx.L{
		pyx.M{"variable": "length", "valueSource": "entity", "entityId": "width", "field": "length"},
		pyx.M{"variable": "height", "valueSource": "entity", "entityId": "height", "field": "length"},
	}
	chainInputs := pyx.L{}
	for _, i := range inputs {
		im := i.(pyx.M)
		chainInputs = append(chainInputs, pyx.M{"parameter": pyx.Get(im, "variable"), "source": "entity",
			"entityId": pyx.Get(im, "entityId"), "field": pyx.Get(im, "field"), "nodeId": "", "conversion": "none"})
	}
	row := pyx.M{"id": "synthetic-row", "name": "Работа", "objectId": "wall", "operationKey": "paint",
		"unit": "m2", "kind": "work",
		"operationChoice": pyx.M{"id": "FACADE-PAINT", "method": "RECT-AREA", "reason": "r", "quantityParameterId": nil},
		"entityIds":       pyx.L{"width", "height"}, "inputs": inputs,
		"calculationChain": pyx.M{"outputNodeId": "area", "nodes": pyx.L{
			pyx.M{"id": "area", "templateId": "RECT-AREA", "unit": "m2",
				"reason": "Synthetic source-bound rectangle", "inputs": chainInputs}}}}
	facts := []pyx.M{
		{"id": "width", "name": "width", "kind": "dimension", "unit": "m", "values": pyx.M{"length": "10"},
			"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": "width"}}},
		{"id": "height", "name": "height", "kind": "dimension", "unit": "m", "values": pyx.M{"length": "4"},
			"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": "height"}}},
	}
	return m, row, facts
}

func TestChainRecoveryLosslessProjection(t *testing.T) {
	m, row, facts := chainRecoveryFixture(t)
	wire := pyx.M{"outputs": pyx.M{"rows": pyx.L{row}, "materials": pyx.L{}}}
	before := canonjson.MustCanonical(wire)
	got, report := three.NormalizeChainInputs(wire, m, facts)
	if canonjson.MustCanonical(wire) != before {
		t.Fatal("wire mutated")
	}
	if report == nil {
		t.Fatal("report missing")
	}
	gotRow := pyx.GetL(pyx.GetM(got, "outputs"), "rows")[0].(pyx.M)
	if len(pyx.GetL(gotRow, "inputs")) != 0 {
		t.Fatalf("inputs=%v", pyx.GetL(gotRow, "inputs"))
	}
	if pyx.GetB(report, "chainChanged") || pyx.GetB(report, "valuesChanged") {
		t.Fatalf("report=%v", report)
	}
	changes := pyx.GetL(report, "changes")
	if len(changes) != 1 || len(pyx.GetL(changes[0].(pyx.M), "removedInputs")) != 2 {
		t.Fatalf("changes=%v", changes)
	}
	if len(pyx.GetL(report, "rejected")) != 0 {
		t.Fatalf("rejected=%v", pyx.GetL(report, "rejected"))
	}
	// Исходная цепочка сохранена байт-в-байт.
	if canonjson.MustCanonical(pyx.Get(gotRow, "calculationChain")) != canonjson.MustCanonical(pyx.Get(row, "calculationChain")) {
		t.Fatal("chain changed")
	}
}

func TestChainRecoveryRejections(t *testing.T) {
	for _, mutation := range []string{"unknown", "foreign", "extra", "duplicate", "cycle", "unit"} {
		t.Run(mutation, func(t *testing.T) {
			m, row, facts := chainRecoveryFixture(t)
			inputs := pyx.GetL(row, "inputs")
			switch mutation {
			case "unknown":
				inputs[0].(pyx.M)["valueSource"] = "unknown"
				inputs[0].(pyx.M)["entityId"] = nil
				inputs[0].(pyx.M)["field"] = nil
			case "foreign":
				inputs[0].(pyx.M)["entityId"] = "foreign"
			case "extra":
				inputs[0].(pyx.M)["field"] = "unused"
			case "duplicate":
				row["inputs"] = append(inputs, pyx.DeepCopy(inputs[0]))
			case "cycle":
				node := pyx.GetL(pyx.GetM(row, "calculationChain"), "nodes")[0].(pyx.M)
				ci := pyx.GetL(node, "inputs")[0].(pyx.M)
				ci["source"] = "node"
				ci["nodeId"] = "volume"
				ci["entityId"] = ""
				ci["field"] = ""
			case "unit":
				pyx.GetL(pyx.GetM(row, "calculationChain"), "nodes")[0].(pyx.M)["unit"] = "kg"
			}
			wire := pyx.M{"outputs": pyx.M{"rows": pyx.L{row}}}
			before := canonjson.MustCanonical(wire)
			got, report := three.NormalizeChainInputs(wire, m, facts)
			if canonjson.MustCanonical(got) != before || canonjson.MustCanonical(wire) != before {
				t.Fatalf("%s: wire changed", mutation)
			}
			if report == nil || len(pyx.GetL(report, "changes")) != 0 || len(pyx.GetL(report, "rejected")) != 1 {
				t.Fatalf("%s: report=%v", mutation, report)
			}
		})
	}
}

func TestChainRecoveryNoChainNoReport(t *testing.T) {
	m, row, facts := chainRecoveryFixture(t)
	delete(row, "calculationChain")
	wire := pyx.M{"outputs": pyx.M{"rows": pyx.L{row}}}
	got, report := three.NormalizeChainInputs(wire, m, facts)
	if report != nil {
		t.Fatalf("report=%v", report)
	}
	if canonjson.MustCanonical(got) != canonjson.MustCanonical(wire) {
		t.Fatal("wire changed")
	}
}

func TestExclusiveChainSchema(t *testing.T) {
	base := three.ResponseSchema("composer")
	out := three.ExclusiveChainSchema(base)
	row := pyx.GetM(pyx.GetM(out, "$defs"), "row")
	if pyx.GetM(row, "anyOf") == nil && pyx.Get(row, "anyOf") == nil {
		t.Fatalf("row=%v", row)
	}
	variants := pyx.GetL(row, "anyOf")
	if len(variants) != 2 {
		t.Fatalf("anyOf=%d", len(variants))
	}
	direct := pyx.GetM(pyx.GetM(variants[0].(pyx.M), "properties"), "calculationChain")
	if pyx.GetS(direct, "type") != "null" {
		t.Fatalf("direct=%v", direct)
	}
	chainedProps := pyx.GetM(variants[1].(pyx.M), "properties")
	if pyx.Num(pyx.Get(pyx.GetM(chainedProps, "inputs"), "maxItems")) != 0 {
		t.Fatalf("chained inputs=%v", pyx.GetM(chainedProps, "inputs"))
	}
	nodeID := pyx.GetM(pyx.GetM(pyx.GetM(pyx.GetM(out, "$defs"), "chainNode"), "properties"), "id")
	if pyx.GetS(nodeID, "pattern") == "" {
		t.Fatal("chainNode id pattern missing")
	}
	// Базовая схема без политики неизменна.
	if canonjson.MustCanonical(pyx.GetM(pyx.GetM(base, "$defs"), "row")) == canonjson.MustCanonical(row) {
		t.Fatal("base row must differ after extension")
	}
}

func TestSavedDiagnosticSupportedNarrow(t *testing.T) {
	if !three.SavedDiagnosticSupported(pyx.M{"role": "composer", "paidResponseSaved": true,
		"code": "chain_has_duplicate_direct_inputs"}) {
		t.Fatal("duplicate inputs must be supported")
	}
	if !three.SavedDiagnosticSupported(pyx.M{"role": "composer", "paidResponseSaved": true,
		"code": "response_schema_invalid", "path": "outputs/rows/0/customFormula"}) {
		t.Fatal("customFormula schema path must be supported")
	}
	for _, d := range []pyx.M{
		{"role": "reader", "paidResponseSaved": true, "code": "chain_has_duplicate_direct_inputs"},
		{"role": "composer", "paidResponseSaved": false, "code": "chain_has_duplicate_direct_inputs"},
		{"role": "composer", "paidResponseSaved": true, "code": "response_schema_invalid", "path": "outputs/rows/0/inputs"},
		{"role": "composer", "paidResponseSaved": true, "code": "other"},
	} {
		if three.SavedDiagnosticSupported(d) {
			t.Fatalf("must not be supported: %v", d)
		}
	}
}

func TestCanonicalNodeIDsRenaming(t *testing.T) {
	chain := pyx.M{"outputNodeId": "M05.area", "nodes": pyx.L{
		pyx.M{"id": "M05.area", "templateId": "RECT-AREA", "unit": "m2", "reason": "r",
			"inputs": pyx.L{pyx.M{"parameter": "length", "source": "entity", "entityId": "w", "field": "length", "nodeId": "", "conversion": "none"}}},
		pyx.M{"id": "ok_node", "templateId": "RECT-AREA", "unit": "m2", "reason": "r",
			"inputs": pyx.L{pyx.M{"parameter": "area", "source": "node", "entityId": "", "field": "", "nodeId": "M05.area", "conversion": "none"}}},
	}}
	got, renames := three.CanonicalNodeIDs(chain)
	if renames["M05.area"] != "recovered_n1" {
		t.Fatalf("renames=%v", renames)
	}
	gm := got.(pyx.M)
	if pyx.GetS(gm, "outputNodeId") != "recovered_n1" {
		t.Fatalf("outputNodeId=%v", pyx.GetS(gm, "outputNodeId"))
	}
	nodes := pyx.GetL(gm, "nodes")
	if pyx.GetS(nodes[0].(pyx.M), "id") != "recovered_n1" {
		t.Fatalf("node id=%v", pyx.GetS(nodes[0].(pyx.M), "id"))
	}
	if pyx.GetS(pyx.GetL(nodes[1].(pyx.M), "inputs")[0].(pyx.M), "nodeId") != "recovered_n1" {
		t.Fatal("edge not renamed")
	}
	if pyx.GetS(nodes[1].(pyx.M), "id") != "ok_node" {
		t.Fatal("valid id must be kept")
	}
	// Исходная цепочка не изменена.
	if pyx.GetS(pyx.GetL(chain, "nodes")[0].(pyx.M), "id") != "M05.area" {
		t.Fatal("original chain mutated")
	}
}
