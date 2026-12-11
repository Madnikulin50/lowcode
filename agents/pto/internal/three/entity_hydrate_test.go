package three

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

func testClarification(id, answer string, bindings pyx.L) pyx.M {
	return pyx.M{
		"id": id, "answer": answer, "author": "engineer", "answeredAt": "2026-12-10T10:00:00Z", "revision": int64(1),
		"impact": pyx.M{"kind": "engineering", "entityIds": pyx.L{}, "rowIds": pyx.L{}, "parameterBindings": bindings},
	}
}

func TestHydrateThousandsAndStatementPrefix(t *testing.T) {
	state := pyx.M{
		"entities": pyx.L{},
		"assignmentFacts": pyx.L{
			pyx.M{"work": "Промывка фасадных поверхностей",
				"statement":  "Промывка фасадных поверхностей (вручную) — 1 067,77 м² (500 ₽)",
				"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 1}},
				"object":     "8"},
			pyx.M{"work": ",", "object": "Замена заполнения окрытий приямков",
				"statement":  "Замена заполнения окрытий приямков из поликарбоната: 20,00 м²",
				"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 2}}},
			pyx.M{"work": "РАСЧИСЛЕНИЕ ТРАНСПОРТНЫХ РАСХОДОВ",
				"statement":  "Транспортные расходы (3% от материалов): 57 264,00 ₽",
				"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 2}}},
		},
	}
	output := pyx.M{
		"rows": pyx.L{
			pyx.M{"id": "r1", "name": "Промывка фасадных поверхностей", "unit": "м²"},
			pyx.M{"id": "r2", "name": "Замена заполнения окрытий приямков", "unit": "м²"},
		},
	}
	if n := hydrateEntityQuantities(state, output); n != 2 {
		t.Fatalf("expected 2 hydrated rows, got %d", n)
	}
	for _, rid := range []string{"hydrated:r1", "hydrated:r2"} {
		em := byIDEntity(toMList(pyx.GetL(state, "entities")), rid)
		if em == nil {
			t.Fatalf("missing %s", rid)
		}
		if pyx.GetS(em, "kind") != "work_scope" {
			t.Fatalf("%s kind = %s, want work_scope", rid, pyx.GetS(em, "kind"))
		}
	}
	if got := pyx.Get(pyx.GetM(byIDEntity(toMList(pyx.GetL(state, "entities")), "hydrated:r1"), "values"), "quantity"); got != "1067.77" {
		t.Fatalf("r1 quantity = %v, want \"1067.77\"", got)
	}
}

func TestApplyAnswersExistingAndHydratedEntities(t *testing.T) {
	manifest := pyx.M{
		"clarificationPolicy": pyx.M{"enabled": true},
		"clarifications": pyx.L{
			testClarification("eng-1", "1", pyx.L{pyx.M{"entityId": "p0002:entity_20", "field": "quantity"}}),
			testClarification("eng-2", "1 067,77", pyx.L{pyx.M{"entityId": "hydrated:r2", "field": "quantity"}}),
		},
	}
	state := pyx.M{
		"entities": pyx.L{
			pyx.M{"id": "p0002:entity_20", "kind": "work_scope", "unit": "компл",
				"values": pyx.M{"quantity": "1"}, "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 2}}},
		},
		"assignmentFacts": pyx.L{
			pyx.M{"work": "Промывка фасадных поверхностей", "statement": "Промывка фасадных поверхностей — 1 067,77 м²",
				"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 1}}},
		},
	}
	output := pyx.M{
		"rows": pyx.L{
			pyx.M{"id": "r1", "name": "Подготовка исполнительной документации", "unit": "компл",
				"entityIds": pyx.L{"p0002:entity_20"},
				"inputs":    pyx.L{pyx.M{"variable": "q", "valueSource": "entity", "entityId": "p0002:entity_20", "field": "quantity"}}},
			pyx.M{"id": "r2", "name": "Промывка фасадных поверхностей", "unit": "м²"},
		},
	}
	ApplyAnswers(manifest, state)
	if len(pyx.GetL(state, "parameterAnswers")) != 1 {
		t.Fatalf("expected 1 immediate parameterAnswer, got %v", state["parameterAnswers"])
	}
	if len(pyx.GetL(state, "unappliedAnswers")) != 1 {
		t.Fatalf("expected 1 unapplied before hydration, got %v", state["unappliedAnswers"])
	}
	hydrateEntityQuantities(state, output)
	finalizeParameterAnswers(manifest, state)
	if len(pyx.GetL(state, "parameterAnswers")) != 2 {
		t.Fatalf("expected 2 parameterAnswers after hydration, got %v", state["parameterAnswers"])
	}
	if len(pyx.GetL(state, "unappliedAnswers")) != 0 {
		t.Fatalf("expected 0 unapplied after hydration, got %v", state["unappliedAnswers"])
	}
	report := vor.NumericReviewResult(pyx.GetL(state, "entities"), pyx.L{}, pyx.GetL(state, "parameterAnswers"))
	if len(pyx.GetL(report, "checks")) != 2 {
		t.Fatalf("expected 2 numeric checks, got %v", report["checks"])
	}
	for _, cAny := range pyx.GetL(report, "checks") {
		cm := cAny.(pyx.M)
		if pyx.GetS(cm, "status") != "matched_answer" || !pyx.GetB(cm, "quantityInputAllowed") {
			t.Fatalf("check not allowed: %v", cm)
		}
	}
}

func TestComposerGroupsFilterEntitiesAndMerge(t *testing.T) {
	facts := pyx.L{}
	for i := 0; i < 10; i++ {
		if i < 6 {
			facts = append(facts, pyx.M{"work": "Работа", "object": "obj",
				"statement": "Работа — 1,00 м²"})
		} else {
			facts = append(facts, pyx.M{"work": "Подготовка исполнительной документации", "object": "e1",
				"statement": "Подготовка исполнительной документации — 1,00 компл"})
		}
	}
	data := pyx.M{
		"assignmentFacts": facts,
		"entities": pyx.L{
			pyx.M{"id": "e1", "name": "Подготовка исполнительной документации"},
			pyx.M{"id": "e2", "name": "Другая работа"},
		},
	}
	groups := composerGroups(data)
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(groups))
	}
	for _, eAny := range pyx.GetL(pyx.GetM(groups[0], "data"), "entities") {
		if pyx.GetS(eAny.(pyx.M), "id") == "e1" {
			t.Fatalf("chunk-2 entity leaked into chunk 1")
		}
	}
	if got := pyx.GetL(pyx.GetM(groups[1], "data"), "entities"); len(got) != 1 || pyx.GetS(got[0].(pyx.M), "id") != "e1" {
		t.Fatalf("chunk 2 entities = %v, want [e1]", got)
	}
	merged, journal := mergeComposerOutputs([]pyx.M{
		{"rows": pyx.L{
			pyx.M{"id": "r1", "name": "Работа А", "unit": "м²", "objectId": "o1", "operationKey": "op1",
				"compositionScope": pyx.M{"objectIds": pyx.L{"wrong"}, "operationKeys": pyx.L{"wrong"}}},
			pyx.M{"id": "r2", "name": "Расчёт расходов", "unit": "руб", "objectId": "o2", "operationKey": "op2"},
		}},
		{"rows": pyx.L{
			pyx.M{"id": "r1", "name": "работа  а", "unit": "м2", "objectId": "o1", "operationKey": "op1"},
		}},
	})
	rows := pyx.GetL(merged, "rows")
	if len(rows) != 1 {
		t.Fatalf("expected 1 merged row, got %v", rows)
	}
	if journal == nil || len(journal["deduplicatedRows"].([]string)) != 2 {
		t.Fatalf("expected 2 journal entries, got %v", journal)
	}
	scope := pyx.GetM(rows[0].(pyx.M), "compositionScope")
	if got := pyx.Str(scope["objectIds"].([]any)[0]); got != "o1" {
		t.Fatalf("objectIds = %v", scope["objectIds"])
	}
}

func TestParseFactQuantityLastMatch(t *testing.T) {
	for _, tc := range []struct {
		stmt string
		val  float64
		unit string
	}{
		{"Промывка фасадных поверхностей с применением ПАВ в 2 этапа, установками высокого давления 1–2 атм (мелкие лепные детали — вручную) — 1 067,77 м² (500 ₽)", 1067.77, "м²"},
		{"Биоцидная обработка участков, поражённых микроорганизмами (состав СВАО-3М или аналог) — 6,91 м² (500 ₽)", 6.91, "м²"},
		{"трещины штукатурного слоя с раскрытием до 5 мм 110,86 п.м (столбец «Кол-во»)", 110.86, "п.м"},
		{"участки намокания стен: 85,89 м²", 85.89, "м²"},
		{"Транспортные расходы (3% от материалов): 57 264,00 ₽", 0, ""},
	} {
		v, u, _, ok := parseFactQuantity(tc.stmt)
		if tc.unit == "" {
			if ok {
				t.Fatalf("expected no quantity for %q, got %v %s", tc.stmt, v, u)
			}
			continue
		}
		if !ok || v != tc.val || u != tc.unit {
			t.Fatalf("parseFactQuantity(%q) = %v, %q, %v; want %v, %q", tc.stmt, v, u, ok, tc.val, tc.unit)
		}
	}
}

func TestHydrateCreatesMissingHydratedTarget(t *testing.T) {
	state := pyx.M{
		"entities": pyx.L{},
		"assignmentFacts": pyx.L{
			pyx.M{"work": "Послестроительная уборка", "statement": "Послестроительная уборка — 2,00 смена",
				"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 1}}},
		},
	}
	output := pyx.M{
		"rows": pyx.L{
			pyx.M{"id": "g002:row_001", "name": "Послестроительная уборка", "unit": "смена",
				"entityIds": pyx.L{"hydrated:g002:row_001"},
				"inputs":    pyx.L{pyx.M{"variable": "q", "valueSource": "entity", "entityId": "hydrated:g002:row_001", "field": "quantity"}}},
		},
	}
	if n := hydrateEntityQuantities(state, output); n != 1 {
		t.Fatalf("hydrated = %d, want 1", n)
	}
	em := byIDEntity(toMList(pyx.GetL(state, "entities")), "hydrated:g002:row_001")
	if em == nil || pyx.Get(pyx.GetM(em, "values"), "quantity") != "2" {
		t.Fatalf("synthetic entity not created: %v", em)
	}
}
