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
