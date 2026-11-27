package assumptions_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/assumptions"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/inventory"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

var ref = pyx.M{"fileId": "pdf", "page": int64(1), "region": nil}

// manifestFixture — порт tests/test_draft_assumptions.sample (selected() аналог).
func manifestFixture(t *testing.T) pyx.M {
	t.Helper()
	m := pyx.M{"kit": pyx.M{"id": "kit", "discipline": "ОКН"},
		"methodology": pyx.M{"status": "Для согласования", "ruleSet": pyx.M{}},
		"draftAssumptionsPolicy": pyx.DeepCopy(assumptions.Policy),
		"calculationChainsPolicy": pyx.M{"version": "INZH-CALCULATION-CHAINS-2026.10-28.1", "enabled": true,
			"rounding": "exact_finite_decimal", "maxNodes": int64(32)},
		"formulaInputsPolicy": pyx.M{"version": "INZH-VERIFIED-FORMULA-INPUTS-2026.10-27.1", "enabled": true},
	}
	m["calculationTemplates"] = selectionPin(t)
	return m
}

func selectionPin(t *testing.T) pyx.M {
	t.Helper()
	// Выбираем тот же selection-bundle, что и операция FACADE-CLEAN.
	for _, b := range registries() {
		if b["selectionContract"] != nil {
			return pyx.M{"id": b["id"], "version": b["version"], "bundleSha256": b["bundleSha256"], "mode": b["mode"]}
		}
	}
	t.Fatal("no selection bundle")
	return nil
}

func registries() map[string]pyx.M { return formula.Registries() }

// sample — порт tests/test_draft_assumptions.sample.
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
		"entityIds": pyx.L{"wall"}, "sourceRefs": pyx.L{canonjsonCopy(ref)},
		"constraintRefs": pyx.L{}, "forbiddenForHeritage": false, "coveredByNorm": false,
		"requiresDesignerApproval": false, "designerApprovalRef": nil}
	e := pyx.M{"id": "wall", "name": "Synthetic wall", "kind": "surface", "unit": "m",
		"values": pyx.M{"length": "2"}, "sourceRefs": pyx.L{canonjsonCopy(ref)}, "note": ""}
	a := pyx.M{"id": "height-assumed", "parameter": "Высота участка", "value": "5", "unit": "m",
		"rationale": "Для чернового расчёта принята типовая высота участка; требуется уточнить по обмеру.",
		"sourceRefs": pyx.L{canonjsonCopy(ref)},
		"targets":     pyx.L{pyx.M{"rowId": "clean-wall", "variable": "height", "nodeId": nil}}}
	return m, []pyx.M{r}, []pyx.M{e}, pyx.L{canonjsonCopy(ref)}, pyx.L{a}
}

func quantityOf(t *testing.T, report pyx.M, idx int) (any, string) {
	t.Helper()
	rows := pyx.GetL(report, "rows")
	if idx >= len(rows) {
		t.Fatalf("rows=%d", len(rows))
	}
	row := rows[idx].(pyx.M)
	return pyx.Get(row, "quantity"), pyx.GetS(row, "reason")
}

func TestAcceptedAndImmutable(t *testing.T) {
	m, rows, entities, pages, a := sample(t)
	toList := func(ms []pyx.M) pyx.L {
		out := make(pyx.L, len(ms))
		for i, m := range ms {
			out[i] = m
		}
		return out
	}
	before := canonjson.MustCanonical(pyx.M{"rows": toList(rows), "a": a})
	report := assumptions.Build(m, rows, entities, pages, a, nil, nil)
	q, reason := quantityOf(t, report, 0)
	if pyx.Str(q) != "10" || reason != "" {
		t.Fatalf("quantity=%v reason=%q", q, reason)
	}
	after := canonjson.MustCanonical(pyx.M{"rows": toList(rows), "a": a})
	if before != after {
		t.Error("build must not mutate inputs")
	}
}

func TestRejectsBadProposals(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(a pyx.L, rows []pyx.M)
		reason string
	}{
		{"wrong-unit", func(a pyx.L, rows []pyx.M) { a[0].(pyx.M)["unit"] = "mm" }, "assumption_unit_mismatch"},
		{"missing-rationale", func(a pyx.L, rows []pyx.M) { a[0].(pyx.M)["rationale"] = " " }, "assumption_invalid"},
		{"unknown-target", func(a pyx.L, rows []pyx.M) {
			a[0].(pyx.M)["targets"].(pyx.L)[0].(pyx.M)["rowId"] = "absent"
		}, "assumption_target_missing"},
		{"duplicate-target", func(a pyx.L, rows []pyx.M) {
			targets := a[0].(pyx.M)["targets"].(pyx.L)
			a[0].(pyx.M)["targets"] = append(targets, canonjsonCopy(targets[0]))
		}, "assumption_target_duplicate"},
		{"unknown-page", func(a pyx.L, rows []pyx.M) {
			a[0].(pyx.M)["sourceRefs"].(pyx.L)[0].(pyx.M)["page"] = int64(9)
		}, "assumption_invalid"},
		{"zero-range", func(a pyx.L, rows []pyx.M) { a[0].(pyx.M)["value"] = "0" }, "assumption_range"},
		{"known-source", func(a pyx.L, rows []pyx.M) {
			rows[0]["inputs"].(pyx.L)[1].(pyx.M)["valueSource"] = "entity"
			rows[0]["inputs"].(pyx.L)[1].(pyx.M)["entityId"] = "wall"
			rows[0]["inputs"].(pyx.L)[1].(pyx.M)["field"] = "length"
		}, "assumption_cannot_replace_source"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, rows, entities, pages, a := sample(t)
			tc.mutate(a, rows)
			report := assumptions.Build(m, rows, entities, pages, a, nil, nil)
			rejected := pyx.GetL(report, "rejected")
			if len(rejected) != 1 || pyx.GetS(rejected[0].(pyx.M), "reason") != tc.reason {
				t.Fatalf("rejected=%v want %s", rejected, tc.reason)
			}
			if len(pyx.GetL(report, "accepted")) != 0 {
				t.Fatal("accepted must be empty")
			}
		})
	}
}

func canonjsonCopy(v any) any {
	out, err := canonjson.ParseCanonical([]byte(canonjson.MustCanonical(v)))
	if err != nil {
		panic(err)
	}
	return out
}

func TestCoveredNormBlocksRow(t *testing.T) {
	m, rows, entities, pages, a := sample(t)
	rows[0]["coveredByNorm"] = true
	report := assumptions.Build(m, rows, entities, pages, a, nil, nil)
	if len(pyx.GetL(report, "accepted")) != 1 {
		t.Fatal("proposal accepted; restriction blocks the row")
	}
	q, reason := quantityOf(t, report, 0)
	if q != nil || reason != "assumption_operation_restricted" {
		t.Fatalf("quantity=%v reason=%q", q, reason)
	}
}

func TestNoGuessWhenStillMissing(t *testing.T) {
	m, rows, entities, pages, a := sample(t)
	rows[0]["inputs"].(pyx.L)[0].(pyx.M)["valueSource"] = "unknown"
	rows[0]["inputs"].(pyx.L)[0].(pyx.M)["entityId"] = ""
	rows[0]["inputs"].(pyx.L)[0].(pyx.M)["field"] = ""
	report := assumptions.Build(m, rows, entities, pages, a, nil, nil)
	q, reason := quantityOf(t, report, 0)
	if q != nil || reason != "assumption_parameter_missing" {
		t.Fatalf("quantity=%v reason=%q", q, reason)
	}
}

func TestPropagatesMaterialAndUpdates(t *testing.T) {
	m, rows, entities, pages, a := sample(t)
	mat := canonjsonCopy(rows[0]).(pyx.M)
	mat["id"] = "mortar"
	mat["kind"] = "material"
	mat["unit"] = "m3"
	mat["operationChoice"].(pyx.M)["id"] = "OTHER-MATERIAL"
	mat["operationChoice"].(pyx.M)["method"] = "LAYER-VOLUME"
	mat["inputs"] = pyx.L{}
	mat["calculationChain"] = pyx.M{"outputNodeId": "layer", "nodes": pyx.L{
		pyx.M{"id": "area", "templateId": "RECT-AREA", "unit": "m2", "reason": "Прямоугольник",
			"inputs": pyx.L{
				pyx.M{"parameter": "length", "source": "entity", "entityId": "wall", "field": "length", "nodeId": "", "conversion": "none"},
				pyx.M{"parameter": "height", "source": "unknown", "entityId": "", "field": "", "nodeId": "", "conversion": "none"},
			}},
		pyx.M{"id": "layer", "templateId": "LAYER-VOLUME", "unit": "m3", "reason": "Объём слоя",
			"inputs": pyx.L{
				pyx.M{"parameter": "area", "source": "node", "entityId": "", "field": "", "nodeId": "area", "conversion": "none"},
				pyx.M{"parameter": "thickness", "source": "entity", "entityId": "layer", "field": "thickness", "nodeId": "", "conversion": "none"},
			}},
	}}
	e2 := pyx.M{"id": "layer", "name": "Layer", "kind": "geometry", "unit": "m",
		"values": pyx.M{"thickness": "0.02"}, "sourceRefs": pyx.L{ref}, "note": ""}
	mat["entityIds"] = append(pyx.GetL(mat, "entityIds"), "layer")
	shared := canonjsonCopy(a).(pyx.L)
	shared[0].(pyx.M)["targets"] = append(pyx.GetL(shared[0].(pyx.M), "targets"),
		pyx.M{"rowId": "mortar", "nodeId": "area", "variable": "height"})

	allRows := append(append([]pyx.M{}, rows...), mat)
	allEntities := append(append([]pyx.M{}, entities...), e2)
	report := assumptions.Build(m, allRows, allEntities, pages, shared, nil, nil)
	rowsOut := pyx.GetL(report, "rows")
	if len(rowsOut) != 2 {
		t.Fatalf("rows=%d", len(rowsOut))
	}
	if pyx.Str(pyx.Get(rowsOut[0].(pyx.M), "quantity")) != "10" ||
		pyx.Str(pyx.Get(rowsOut[1].(pyx.M), "quantity")) != "0.2" {
		t.Fatalf("quantities=%v %v", pyx.Get(rowsOut[0].(pyx.M), "quantity"), pyx.Get(rowsOut[1].(pyx.M), "quantity"))
	}
	// Обновление значения пересчитывает обе строки.
	shared[0].(pyx.M)["value"] = "6"
	report = assumptions.Build(m, allRows, allEntities, pages, shared, nil, nil)
	rowsOut = pyx.GetL(report, "rows")
	if pyx.Str(pyx.Get(rowsOut[0].(pyx.M), "quantity")) != "12" ||
		pyx.Str(pyx.Get(rowsOut[1].(pyx.M), "quantity")) != "0.24" {
		t.Fatalf("updated quantities=%v %v", pyx.Get(rowsOut[0].(pyx.M), "quantity"), pyx.Get(rowsOut[1].(pyx.M), "quantity"))
	}
}

func TestAssumptionCannotBypassSourceConflict(t *testing.T) {
	// Инвентаризация с конфликтом редакций блокирует допущение.
	seed := pyx.L{}
	sheets := pyx.L{}
	cov := pyx.L{}
	for _, p := range []int64{1, 2} {
		seed = append(seed, pyx.M{"fileId": "pdf", "page": p, "pagePdfSha256": repeat(pyx.Str(p)), "documentId": "doc",
			"documentPage": p, "memberPath": "", "fileName": "synthetic.pdf", "textLayer": true,
			"ocrAvailable": false, "scaleCalibration": "not_established"})
		sheets = append(sheets, pyx.M{"fileId": "pdf", "page": p, "title": "Synthetic sheet", "section": "AR",
			"documentCode": "SYN-AR", "sheetNumber": pyx.Str(p), "stage": "P", "date": "2026-10-01",
			"revision": "1", "edition": "current", "roles": pyx.L{"geometry"},
			"sheetTypes": pyx.L{"measurement"}, "suitability": "full", "reason": "r",
			"sourceRefs": pyx.L{pyx.M{"fileId": "pdf", "page": p, "region": nil}}})
		cov = append(cov, pyx.M{"fileId": "pdf", "page": p, "status": "read"})
	}
	sheets[1].(pyx.M)["sheetNumber"] = "1"
	sheets[1].(pyx.M)["revision"] = "2"
	invReport := inventory.Build(seed, sheets, pyx.L{}, pyx.L{}, cov)
	m, rows, entities, pages, a := sample(t)
	rows[0]["sourceRefs"] = pyx.L{pyx.M{"fileId": "pdf", "page": int64(2), "region": nil}}
	report := assumptions.Build(m, rows, entities, pages, a, nil, invReport)
	q, reason := quantityOf(t, report, 0)
	if q != nil || reason != "source_inventory_revision_conflict" {
		t.Fatalf("quantity=%v reason=%q", q, reason)
	}
}

func repeat(s string) string {
	out := ""
	for len(out) < 64 {
		out += s
	}
	return out[:64]
}

var _ = vor.POLICY
