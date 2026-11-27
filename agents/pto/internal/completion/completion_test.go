// Порты tests/test_calculation_completion.py: dispositions, pin guards,
// геометрия из допущений (не константы проекта).
package completion_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/assumptions"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/completion"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

var ref = pyx.M{"fileId": "pdf", "page": int64(1), "region": nil}

func manifestFixture(t *testing.T) pyx.M {
	t.Helper()
	m := pyx.M{"kit": pyx.M{"id": "kit", "discipline": "ОКН"},
		"methodology":            pyx.M{"status": "Для согласования", "ruleSet": pyx.M{}},
		"draftAssumptionsPolicy": pyx.DeepCopy(assumptions.Policy),
		"calculationChainsPolicy": pyx.M{"version": "INZH-CALCULATION-CHAINS-2026.10-28.1", "enabled": true,
			"rounding": "exact_finite_decimal", "maxNodes": int64(32)},
		"formulaInputsPolicy": pyx.M{"version": "INZH-VERIFIED-FORMULA-INPUTS-2026.10-27.1", "enabled": true},
	}
	for _, b := range formula.Registries() {
		if b["selectionContract"] != nil {
			m["calculationTemplates"] = pyx.M{"id": b["id"], "version": b["version"],
				"bundleSha256": b["bundleSha256"], "mode": b["mode"]}
			return m
		}
	}
	t.Fatal("no selection bundle")
	return nil
}

func sample(t *testing.T) (pyx.M, []pyx.M, []pyx.M, pyx.L, pyx.L) {
	m := manifestFixture(t)
	r := pyx.M{"id": "clean-wall", "name": "Очистка поверхности", "objectId": "wall",
		"operationKey": "clean-wall-surface", "section": "Фасады", "unit": "m2", "kind": "work",
		"operationChoice": pyx.M{"id": "FACADE-CLEAN", "method": "RECT-AREA",
			"reason": "Прямоугольный участок по размерам", "quantityParameterId": nil},
		"customFormula": nil,
		"inputs": pyx.L{
			pyx.M{"variable": "length", "valueSource": "entity", "entityId": "wall", "field": "length"},
			pyx.M{"variable": "height", "valueSource": "unknown", "entityId": nil, "field": nil},
		},
		"entityIds": pyx.L{"wall"}, "sourceRefs": pyx.L{pyx.DeepCopy(ref)},
		"constraintRefs": pyx.L{}, "forbiddenForHeritage": false, "coveredByNorm": false,
		"requiresDesignerApproval": false, "designerApprovalRef": nil}
	e := pyx.M{"id": "wall", "name": "Synthetic wall", "kind": "surface", "unit": "m",
		"values": pyx.M{"length": "2"}, "sourceRefs": pyx.L{pyx.DeepCopy(ref)}, "note": ""}
	a := pyx.M{"id": "height-assumed", "parameter": "Высота участка", "value": "5", "unit": "m",
		"rationale":  "Для чернового расчёта принята типовая высота участка; требуется уточнить по обмеру.",
		"sourceRefs": pyx.L{pyx.DeepCopy(ref)},
		"targets":    pyx.L{pyx.M{"rowId": "clean-wall", "variable": "height", "nodeId": nil}}}
	return m, []pyx.M{r}, []pyx.M{e}, pyx.L{pyx.DeepCopy(ref)}, pyx.L{a}
}

func questionFixture() pyx.M {
	return pyx.M{"id": "wall-height", "kind": "engineering", "effect": "quantity",
		"cause": "missing_parameter", "decisionKey": nil, "objectId": "wall", "rowIds": pyx.L{"clean-wall"},
		"parameterBindings": pyx.L{pyx.M{"entityId": "wall", "field": "height"}},
		"missingItem":       "Высота участка", "reason": "Размер не читается",
		"affectedRowsOrOperations": pyx.L{"Очистка поверхности"}, "checkedSourceRefs": pyx.L{pyx.DeepCopy(ref)},
		"requestedDocumentOrParameter": "Уточните высоту участка фасада"}
}

func dispositionFixture(t *testing.T) pyx.M {
	m, rows, entities, pages, proposals := sample(t)
	m["calculationCompletionPolicy"] = pyx.DeepCopy(completion.Policy)
	rows[0]["inputs"].(pyx.L)[1].(pyx.M)["entityId"] = "wall"
	rows[0]["inputs"].(pyx.L)[1].(pyx.M)["field"] = "height"
	pyx.GetM(entities[0], "values")["height"] = nil
	report := assumptions.Build(m, rows, entities, pages, proposals, nil, nil)
	return pyx.M{"calculationCompletionPolicy": pyx.DeepCopy(completion.Policy),
		"cabinetProof": pyx.M{"composerRows": mList(rows)}, "effectiveFacts": mList(entities),
		"rows": pyx.L{pyx.M{"id": pyx.Get(rows[0], "id"), "kind": "work", "quantity": nil,
			"draftCalculation": pyx.GetL(report, "rows")[0]}},
		"unknowns": pyx.L{questionFixture()}}
}

func TestPinIsOptionalAndVersioned(t *testing.T) {
	if completion.Enabled(pyx.M{}) {
		t.Fatal("policy off by default")
	}
	if !completion.Enabled(pyx.M{"calculationCompletionPolicy": pyx.DeepCopy(completion.Policy),
		"draftAssumptionsPolicy": pyx.DeepCopy(assumptions.Policy)}) {
		t.Fatal("policy must be on")
	}
	defer func() {
		r := recover()
		if rb, ok := r.(*contracts.RuleBlock); !ok || rb.Code != "calculation_completion_policy_invalid" {
			t.Fatalf("panic=%v", r)
		}
	}()
	completion.Enabled(pyx.M{"calculationCompletionPolicy": pyx.M{"version": pyx.Get(completion.Policy, "version"), "bundleSha256": "bad"},
		"draftAssumptionsPolicy": pyx.DeepCopy(assumptions.Policy)})
}

func TestConditionalQuestionOnly(t *testing.T) {
	base := dispositionFixture(t)
	mutations := map[string]func(pyx.M){
		"covered":         func(v pyx.M) {},
		"release":         func(v pyx.M) { pyx.GetL(v, "unknowns")[0].(pyx.M)["effect"] = "release" },
		"source-conflict": func(v pyx.M) { pyx.GetL(v, "unknowns")[0].(pyx.M)["cause"] = "source_conflict" },
		"scope-choice":    func(v pyx.M) { pyx.GetL(v, "unknowns")[0].(pyx.M)["cause"] = "scope_choice" },
		"other-object":    func(v pyx.M) { pyx.GetL(v, "unknowns")[0].(pyx.M)["objectId"] = "other-wall" },
		"other-field": func(v pyx.M) {
			pyx.GetL(pyx.GetL(v, "unknowns")[0].(pyx.M), "parameterBindings")[0].(pyx.M)["field"] = "thickness"
		},
		"unscoped": func(v pyx.M) { pyx.GetL(v, "unknowns")[0].(pyx.M)["parameterBindings"] = pyx.L{} },
		"incomplete": func(v pyx.M) {
			d := pyx.GetM(pyx.GetL(v, "rows")[0].(pyx.M), "draftCalculation")
			d["status"] = "insufficient_data"
			d["quantity"] = nil
		},
		"uncovered-row": func(v pyx.M) {
			q := pyx.GetL(v, "unknowns")[0].(pyx.M)
			q["rowIds"] = append(pyx.GetL(q, "rowIds"), "other-row")
		},
		"consumption-on-work": func(v pyx.M) { pyx.GetL(v, "unknowns")[0].(pyx.M)["effect"] = "consumption" },
		"historical":          func(v pyx.M) { delete(v, "calculationCompletionPolicy") },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			value := pyx.DeepCopyM(base)
			mutate(value)
			got := completion.QuestionDispositions(value)
			if (len(got) > 0) != (name == "covered") {
				t.Fatalf("dispositions=%v", got)
			}
			if name == "covered" {
				d := got[0].(pyx.M)
				if pyx.GetS(d, "status") != "internal_check" || pyx.GetS(d, "questionId") != "wall-height" {
					t.Fatalf("decision=%v", d)
				}
				if len(pyx.GetL(d, "recordIds")) != 1 || len(pyx.GetL(d, "sourceRefs")) != 1 {
					t.Fatalf("decision=%v", d)
				}
			}
		})
	}
}

func TestVariableGeometryNotProjectConstants(t *testing.T) {
	for _, tc := range [][3]string{{"6", "2.7", "16.2"}, {"7.5", "4", "30"}, {"1.25", "2.4", "3"}} {
		m, rows, entities, pages, proposals := sample(t)
		m["calculationCompletionPolicy"] = pyx.DeepCopy(completion.Policy)
		pyx.GetM(entities[0], "values")["length"] = tc[0]
		proposals[0].(pyx.M)["value"] = tc[1]
		before := canonjson.MustCanonical(pyx.L{m, pyx.L{rows[0]}, pyx.L{entities[0]}, pages, proposals})
		report := assumptions.Build(m, rows, entities, pages, proposals, nil, nil)
		got := pyx.GetL(report, "rows")[0].(pyx.M)
		if pyx.Str(pyx.Get(got, "quantity")) != tc[2] {
			t.Fatalf("quantity=%v want %s", pyx.Get(got, "quantity"), tc[2])
		}
		if canonjson.MustCanonical(pyx.L{m, pyx.L{rows[0]}, pyx.L{entities[0]}, pages, proposals}) != before {
			t.Fatal("inputs mutated")
		}
	}
}

func TestExistingSourceWinsOverUnboundAssumption(t *testing.T) {
	m, rows, entities, pages, proposals := sample(t)
	m["calculationCompletionPolicy"] = pyx.DeepCopy(completion.Policy)
	pyx.GetM(entities[0], "values")["height"] = "4"
	report := assumptions.Build(m, rows, entities, pages, proposals, nil, nil)
	if len(pyx.GetL(report, "rows")) != 0 {
		t.Fatalf("rows=%v", pyx.GetL(report, "rows"))
	}
	rejected := pyx.GetL(report, "rejected")
	if len(rejected) != 1 || pyx.GetS(rejected[0].(pyx.M), "reason") != "assumption_cannot_replace_source" {
		t.Fatalf("rejected=%v", rejected)
	}
}

func mList(in []pyx.M) pyx.L {
	out := pyx.L{}
	for _, m := range in {
		out = append(out, m)
	}
	return out
}
