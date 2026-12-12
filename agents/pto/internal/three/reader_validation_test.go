package three

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

func TestBindNativeSourceTokens(t *testing.T) {
	page105 := pyx.M{
		"fileId": "f1", "page": int64(105),
		"nativeLines": pyx.L{
			pyx.M{"id": "n41", "text": "участки намокания стен 85,89м²", "tokens": pyx.L{
				pyx.M{"id": "n41:0", "literal": "85,89", "unit": "м²"},
			}},
			pyx.M{"id": "n57", "text": "трещины до 5 мм 78,74п.м", "tokens": pyx.L{
				pyx.M{"id": "n57:0", "literal": "5", "unit": "мм"},
				pyx.M{"id": "n57:1", "literal": "78,74", "unit": "п.м"},
			}},
			pyx.M{"id": "n60", "text": "выветривание 156,6м.п", "tokens": pyx.L{
				pyx.M{"id": "n60:0", "literal": "156,6", "unit": "м.п"},
			}},
			pyx.M{"id": "n70", "text": "Кол-во 20", "tokens": pyx.L{
				pyx.M{"id": "n70:0", "literal": "20", "unit": nil},
			}},
		},
	}
	entity := pyx.M{
		"id": "hydrated:fact:f001", "kind": "work_scope", "unit": "м²",
		"values":     pyx.M{"quantity": "85.89"},
		"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(105)}},
	}
	if !bindNativeSourceTokens(entity, pyx.L{page105}) {
		t.Fatal("expected native token binding")
	}
	report := vor.NumericReviewResult(pyx.L{entity}, pyx.L{page105}, pyx.L{})
	check := pyx.GetL(report, "checks")[0].(pyx.M)
	if pyx.GetS(check, "status") != "matched_native" || !pyx.GetB(check, "quantityInputAllowed") {
		t.Fatalf("check = %v, want matched_native allowed", check)
	}
	// Повторный вызов не меняет сущность и не дублирует якоря.
	if bindNativeSourceTokens(entity, pyx.L{page105}) {
		t.Fatal("second bind must be a no-op")
	}
	if len(pyx.GetL(pyx.GetM(entity, "sourceTokens"), "quantity")) != 1 {
		t.Fatalf("anchors duplicated: %v", entity["sourceTokens"])
	}

	// п.м в факте и м.п в PDF — одна нормализованная единица.
	lmEntity := pyx.M{
		"id": "e-lm", "kind": "work_scope", "unit": "п.м",
		"values":     pyx.M{"quantity": "78.74"},
		"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(105)}},
	}
	if !bindNativeSourceTokens(lmEntity, pyx.L{page105}) {
		t.Fatal("expected п.м ↔ м.п binding")
	}
	anchors := pyx.GetL(pyx.GetM(lmEntity, "sourceTokens"), "quantity")
	if len(anchors) != 1 || pyx.GetS(anchors[0].(pyx.M), "tokenId") != "n57:1" {
		t.Fatalf("lm anchors = %v", anchors)
	}

	// Чужая страница не привязывается.
	foreign := pyx.M{
		"id": "e-foreign", "kind": "work_scope", "unit": "м²",
		"values":     pyx.M{"quantity": "85.89"},
		"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(999)}},
	}
	if bindNativeSourceTokens(foreign, pyx.L{page105}) {
		t.Fatal("foreign page must not bind")
	}

	// Другое число на странице не подменяет значение.
	mismatch := pyx.M{
		"id": "e-mismatch", "kind": "work_scope", "unit": "м²",
		"values":     pyx.M{"quantity": "85.90"},
		"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(105)}},
	}
	if bindNativeSourceTokens(mismatch, pyx.L{page105}) {
		t.Fatal("mismatched value must not bind")
	}

	// Явный якорь модели сохраняется даже при другом токене на странице.
	explicit := pyx.M{
		"id": "e-explicit", "kind": "work_scope", "unit": "мм",
		"values":       pyx.M{"depth": "5"},
		"sourceRefs":   pyx.L{pyx.M{"fileId": "f1", "page": int64(105)}},
		"sourceTokens": pyx.M{"depth": pyx.L{pyx.M{"fileId": "f1", "page": int64(105), "tokenId": "n57:0"}}},
	}
	if bindNativeSourceTokens(explicit, pyx.L{page105}) {
		t.Fatal("explicit anchor must be preserved")
	}
}

func TestBindNumberedTablePieceRow(t *testing.T) {
	page131 := pyx.M{
		"fileId": "f1", "page": int64(131),
		"nativeLines": pyx.L{
			pyx.M{"id": "t11", "text": "Ремонт Дверного полотна Служебного входа — 1 шт", "bboxPt": pyx.L{0, 0, 0, 0}, "tokens": pyx.L{
				pyx.M{"id": "t11:0", "literal": "1", "unit": "шт", "bboxPt": pyx.L{0, 0, 0, 0}},
			}},
			pyx.M{"id": "n106", "text": "шт. ", "tokens": pyx.L{}},
		},
	}
	entity := pyx.M{
		"id": "hydrated:fact:f054", "kind": "work_scope", "unit": "шт",
		"values":     pyx.M{"quantity": "1"},
		"sourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(131)}},
	}
	if !bindNativeSourceTokens(entity, pyx.L{page131}) {
		t.Fatal("expected 1 шт binding from numbered table evidence")
	}
	report := vor.NumericReviewResult(pyx.L{entity}, pyx.L{page131}, pyx.L{})
	check := pyx.GetL(report, "checks")[0].(pyx.M)
	if pyx.GetS(check, "status") != "matched_native" || !pyx.GetB(check, "quantityInputAllowed") {
		t.Fatalf("check = %v, want matched_native allowed", check)
	}
}
