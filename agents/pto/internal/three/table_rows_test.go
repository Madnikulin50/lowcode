package three

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func TestEnsureQuantityFactRowsRestoresMissingAndRebinds(t *testing.T) {
	state := pyx.M{
		"entities": pyx.L{
			pyx.M{"id": "p0002:entity_20", "name": "Подготовка исполнительной документации",
				"kind": "work_scope", "values": pyx.M{"quantity": "1"}},
		},
		"assignmentFacts": pyx.L{
			pyx.M{"work": "Устройство строительной площадки", "object": "1",
				"statement": "ПОДГОТОВИТЕЛЬНЫЕ РАБОТЫ: Устройство строительной площадки — 1,00 компл.", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 1}}},
			pyx.M{"work": "Устройство и перенос тур по периметру здания", "object": "2",
				"statement": "Устройство и перенос тур по периметру здания — 10,00 смена", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 1}}},
			pyx.M{"work": "Расшивка и заделка трещин штукатурного слоя", "object": "11",
				"statement": "Расшивка и заделка трещин штукатурного слоя — 30,54 м.п.", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": 1}}},
		},
	}
	output := pyx.M{
		"rows": pyx.L{
			// Модель ошибочно привязала строку 1 к entity_20 (другая работа).
			pyx.M{"id": "row_001", "name": "Устройство строительной площадки", "unit": "компл", "objectId": "10",
				"entityIds":       pyx.L{"p0002:entity_20"},
				"inputs":          pyx.L{pyx.M{"variable": "q", "valueSource": "entity", "entityId": "p0002:entity_20", "field": "quantity"}},
				"operationChoice": pyx.M{"id": "OTHER-WORK", "method": "Прямое значение из КП", "reason": "КП", "quantityParameterId": "q"},
				"catalogueMatch":  pyx.M{"status": "not_found", "entryId": nil, "reason": ""}},
			// Строка 2 пропущена моделью, строка 3 имеет неверную единицу.
			pyx.M{"id": "row_003", "name": "Расшивка и заделка трещин штукатурного слоя", "unit": "м²", "objectId": "11"},
		},
	}
	added, repaired := ensureQuantityFactRows(state, output)
	if added != 1 || repaired != 2 {
		t.Fatalf("added=%d repaired=%d, want 1 and 2", added, repaired)
	}
	hydrateEntityQuantities(state, output)
	finalizeParameterAnswers(pyx.M{}, state)
	rows := pyx.GetL(output, "rows")
	if len(rows) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(rows))
	}
	for _, rAny := range rows {
		rm := rAny.(pyx.M)
		if len(pyx.GetL(rm, "entityIds")) == 0 {
			t.Fatalf("row %s has no entity", pyx.GetS(rm, "id"))
		}
		if pyx.GetS(rm, "id") == "row_003" && pyx.GetS(rm, "unit") != "м.п." {
			t.Fatalf("row_003 unit = %s, want м.п.", pyx.GetS(rm, "unit"))
		}
	}
}

func TestEnsureQuantityFactRowsSeparatesFacades(t *testing.T) {
	prepared := pyx.M{"pages": pyx.L{
		pyx.M{"fileId": "f1", "page": int64(105), "nativeText": "Фасад в Осях А-Б\nучастки намокания стен 85,89м²"},
		pyx.M{"fileId": "f1", "page": int64(106), "nativeText": "Фасад в Осях 1-2\nучастки намокания стен 153,78м²"},
		pyx.M{"fileId": "f1", "page": int64(107), "nativeText": "Фасад в Осях Б-А\nучастки намокания стен 20,27м²"},
	}}
	state := pyx.M{
		"entities": pyx.L{},
		"assignmentFacts": pyx.L{
			pyx.M{"work": "Намокание стен", "object": "Фасад в Осях А-Б. Намокание стен.",
				"statement": "участки намокания стен: 85,89 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(105)}}},
			pyx.M{"work": "обработка участков намокания стен", "object": "Картограмма дефектов: Фасады в Осях 1-2",
				"statement": "участки намокания стен 153,78м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(106)}}},
			// Как в p0033: модель записала в object название дефекта вместо фасада.
			pyx.M{"work": "Ремонт участков намокания стен", "object": "участки намокания стен",
				"statement": "участки намокания стен: 20,27 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(107)}}},
		},
	}
	output := pyx.M{"rows": pyx.L{}}
	added, _ := ensureQuantityFactRows(state, output, prepared)
	if added != 3 {
		t.Fatalf("added = %d, want 3 separate facade rows; facts=%+v rows=%v", added, parseQuantityFacts(state, prepared), output["rows"])
	}
	hydrateEntityQuantities(state, output, prepared)
	want := []struct {
		obj  string
		qty  string
		page int64
	}{
		{"Фасад в Осях А-Б", "85.89", 105},
		{"Фасад в Осях 1-2", "153.78", 106},
		{"Фасад в Осях Б-А", "20.27", 107},
	}
	rows := pyx.GetL(output, "rows")
	for i, w := range want {
		rm := rows[i].(pyx.M)
		if pyx.GetS(rm, "objectId") != w.obj {
			t.Fatalf("row %d objectId = %q, want %q", i, rm["objectId"], w.obj)
		}
		em := byIDEntity(toMList(pyx.GetL(state, "entities")), pyx.Str(pyx.GetL(rm, "entityIds")[0]))
		if em == nil || pyx.Get(pyx.GetM(em, "values"), "quantity") != w.qty {
			t.Fatalf("row %d (%s) quantity = %v, want %s", i, w.obj, em, w.qty)
		}
		if pyx.Num(pyx.Get(pyx.GetL(em, "sourceRefs")[0].(pyx.M), "page")) != w.page {
			t.Fatalf("row %d sourceRefs = %v, want page %d", i, em["sourceRefs"], w.page)
		}
	}
}

func TestEnsureQuantityFactRowsQuarantinesHallucinatedQuantity(t *testing.T) {
	prepared := pyx.M{"pages": pyx.L{
		pyx.M{"fileId": "f1", "page": int64(108), "nativeText": "Картограмма дефектов Периметр здания 27950 11080 9000"},
		pyx.M{"fileId": "f1", "page": int64(131), "nativeText": "Ведомость работ Фасады Устройство отмостки 83,18м²"},
	}}
	state := pyx.M{
		"entities": pyx.L{},
		"assignmentFacts": pyx.L{
			pyx.M{"work": "Измерение периметра участка дефекта", "object": "perimeter",
				"statement": "Измерение периметра участка дефекта — 29,45 м", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(108)}}},
			pyx.M{"work": "Устройство отмостки", "object": "",
				"statement": "Устройство отмостки: 83,18 м²", "sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(131)}}},
		},
	}
	output := pyx.M{"rows": pyx.L{
		pyx.M{"id": "composer_row_1", "name": "Измерение периметра участка дефекта", "unit": "м",
			"entityIds": pyx.L{"hydrated:fact:f001"}},
	}}
	added, _ := ensureQuantityFactRows(state, output, prepared)
	if added != 1 {
		t.Fatalf("added = %d, want 1 (hallucinated fact quarantined)", added)
	}
	rows := pyx.GetL(output, "rows")
	if len(rows) != 1 || pyx.GetS(rows[0].(pyx.M), "name") != "Устройство отмостки" {
		t.Fatalf("rows = %v, want only Устройство отмостки", rows)
	}
	if pyx.GetS(rows[0].(pyx.M), "objectId") == "" {
		t.Fatal("objectId must not be empty")
	}
	unknowns := pyx.GetL(output, "unknowns")
	if len(unknowns) != 1 || pyx.GetS(unknowns[0].(pyx.M), "id") != "unverified:fact:f001" {
		t.Fatalf("unknowns = %v, want quarantine question for fact:f001", unknowns)
	}
}

func TestClearBogusNormCoverage(t *testing.T) {
	row := pyx.M{
		"operationChoice":   pyx.M{"id": "OTHER-WORK", "method": "MEASURED-QUANTITY"},
		"coveredByNorm":     true,
		"consumptionNormId": "/norm",
		"catalogueMatch":    pyx.M{"status": "not_found", "entryId": "p034:fake", "reason": "Причина не указана"},
	}
	if !clearBogusNormCoverage(row) {
		t.Fatal("expected bogus norm coverage to be cleared")
	}
	if pyx.GetB(row, "coveredByNorm") || pyx.Get(row, "consumptionNormId") != nil ||
		pyx.GetS(pyx.GetM(row, "catalogueMatch"), "status") != "not_applicable" {
		t.Fatalf("row not cleared: %v", row)
	}
}
