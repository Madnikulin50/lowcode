package three

import (
	"testing"

	"github.com/shopspring/decimal"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

func TestRecoverConstraintApprovalFlags(t *testing.T) {
	wire := pyx.M{"outputs": pyx.M{"constraints": pyx.L{
		pyx.M{"id": "c1", "description": "Отсутствуют в текущем фрагменте.", "requiresApproval": true},
		pyx.M{"id": "c2", "description": "Правообладатель объекта — ФГУП ЦАГИ.", "requiresApproval": true},
		pyx.M{"id": "c3", "description": "Запрет на изменение геометрии ОКН без согласования", "requiresApproval": true},
	}}}
	out, rec := RecoverConstraintApprovalFlags("reader", wire)
	if rec == nil || pyx.Num(rec["clearedNonApprovalFlags"]) != 2 {
		t.Fatalf("rec = %v, want 2 cleared", rec)
	}
	cs := pyx.GetL(pyx.GetM(out, "outputs"), "constraints")
	if pyx.GetB(cs[0].(pyx.M), "requiresApproval") || pyx.GetB(cs[1].(pyx.M), "requiresApproval") {
		t.Fatal("informational constraints must not require approval")
	}
	if !pyx.GetB(cs[2].(pyx.M), "requiresApproval") {
		t.Fatal("explicit prohibition must keep requiresApproval")
	}
}

func TestRecoverReviewerPageReadStatusAndCleanCoverage(t *testing.T) {
	wire := pyx.M{"outputs": pyx.M{
		"rowChecks": pyx.L{pyx.M{"rowId": "r1", "verdict": "pass"}},
		"coverage":  pyx.L{pyx.M{"fileId": "f1", "page": int64(136), "status": "unreadable", "reason": "table_position_quantity_missing_reading_error"}},
	}}
	ctx := pyx.M{"scopePages": pyx.L{pyx.M{"fileId": "f1", "page": int64(136)}, pyx.M{"fileId": "f1", "page": int64(137)}},
		"rowContextHashes": pyx.M{"r1": "abc"}}
	out, _ := RecoverReviewerPageReadStatus("reviewer", wire)
	out, _ = RecoverCoverageToScope(out, ctx)
	cov := pyx.GetL(pyx.GetM(out, "outputs"), "coverage")
	if len(cov) != 2 || pyx.GetS(cov[0].(pyx.M), "status") != "read" || pyx.GetS(cov[1].(pyx.M), "status") != "read" {
		t.Fatalf("coverage = %v, want both read", cov)
	}
}

func TestReviewCheckDisputesValue(t *testing.T) {
	ent := pyx.M{"id": "e1", "values": pyx.M{"quantity": "85.89"}}
	if reviewCheckDisputesValue("Читаемое число в источнике (факт не подтверждено на л. 107 для Б-А).", ent, "quantity") {
		t.Fatal("page number must not be treated as a value dispute")
	}
	if reviewCheckDisputesValue("Нарушений не выявлено.", ent, "quantity") {
		t.Fatal("generic reason must not dispute matched_native value")
	}
	if !reviewCheckDisputesValue("В источнике указано 85,90 м² вместо 85,89", ent, "quantity") {
		t.Fatal("different decimal must be treated as a value dispute")
	}
}

func TestMatchNamedNativeTokenAndDiscreteGroups(t *testing.T) {
	page := pyx.M{"nativeLines": pyx.L{
		pyx.M{"id": "t11", "text": "Ремонт Дверного полотна Служебного входа — 1 шт", "tokens": pyx.L{pyx.M{"id": "t11:0", "literal": "1", "unit": "шт"}}},
		pyx.M{"id": "t18", "text": "Ремонт приямка с установкой окрытия из поликарбоната — 1 шт", "tokens": pyx.L{pyx.M{"id": "t18:0", "literal": "1", "unit": "шт"}}},
	}}
	tok := matchNamedNativeToken(page, "nativeLines", decimal.RequireFromString("1"), vor.Unit("шт"), true, "Ремонт приямка с установкой окрытия из поликарбоната")
	if tok == nil || pyx.GetS(tok, "id") != "t18:0" {
		t.Fatalf("tok = %v, want t18:0", tok)
	}
	members := []pyx.M{
		{"id": "r1", "unit": "шт", "operationKey": "Ремонт двери"},
		{"id": "r2", "unit": "шт.", "operationKey": "Ремонт приямка"},
	}
	if !distinctDiscreteOperations(members) {
		t.Fatal("distinct шт operations must not be grouped as repeated surface measurement")
	}
	members[1]["operationKey"] = "Ремонт двери"
	if distinctDiscreteOperations(members) {
		t.Fatal("same operationKey must still be checked for overlap")
	}
}

func TestProgrammaticNumericEvidenceResolvedInputsMap(t *testing.T) {
	rows := []pyx.M{{
		"id": "fact:f006", "entityIds": pyx.L{"hydrated:fact:f006"},
		"inputs":          pyx.M{"quantity": "156.6"},
		"operationChoice": pyx.M{"id": "OTHER-WORK", "method": "MEASURED-QUANTITY"},
	}}
	entities := []pyx.M{{"id": "hydrated:fact:f006", "values": pyx.M{"quantity": "156.6"}}}
	report := pyx.M{"checks": pyx.L{pyx.M{"entityId": "hydrated:fact:f006", "field": "quantity",
		"status": "matched_native", "quantityInputAllowed": true}}}
	progRows, progBindings := programmaticNumericEvidence(rows, entities, report)
	if !progRows["fact:f006"] || progBindings[[2]string{"hydrated:fact:f006", "quantity"}] == nil {
		t.Fatalf("resolved inputs map must be recognized: rows=%v bindings=%v", progRows, progBindings)
	}
}

func TestRecoverReviewerQuestionEchoes(t *testing.T) {
	data := pyx.M{"unknowns": pyx.L{pyx.M{"id": "p0018:UNKNOWN-002", "reason": "Исходный вопрос"}}}
	wire := pyx.M{"outputs": pyx.M{"unknowns": pyx.L{
		pyx.M{"id": "p0018:UNKNOWN-002", "reason": "Перефразированный вопрос ревьюера"},
		pyx.M{"id": "rev:q1", "reason": "Новый вопрос ревьюера"},
	}}}
	out, rec := RecoverReviewerQuestionEchoes("reviewer", wire, data)
	if rec == nil || pyx.Num(rec["droppedQuestionEchoes"]) != 1 {
		t.Fatalf("rec = %v", rec)
	}
	kept := pyx.GetL(pyx.GetM(out, "outputs"), "unknowns")
	if len(kept) != 1 || pyx.GetS(kept[0].(pyx.M), "id") != "rev:q1" {
		t.Fatalf("kept = %v", kept)
	}
}

func TestRecoverReaderTruncatedUnknownsAndCoverage(t *testing.T) {
	wire := pyx.M{"outputs": pyx.M{
		"assignmentFacts": pyx.L{pyx.M{"work": "Сваи", "statement": "Сваи — 10 шт"}},
		"coverage":        pyx.L{pyx.M{"fileId": "f1", "page": int64(1), "status": "read", "reason": ""}},
		"unknowns": pyx.L{pyx.M{
			"id": "u40", "missingItem": "Марка сваи", "reason": "Обрыв", "cause": "missing_source",
			"checkedSourceRefs": pyx.L{pyx.M{"fileId": "f1", "page": int64(26)}},
		}},
	}}
	ctx := pyx.M{"scopePages": pyx.L{pyx.M{"fileId": "f1", "page": int64(1)}, pyx.M{"fileId": "f1", "page": int64(26)}}}
	out, _ := RecoverUnknownRequiredFields("reader", wire)
	out, _ = RecoverCoverageToScope(out, ctx)
	u := pyx.GetL(pyx.GetM(out, "outputs"), "unknowns")[0].(pyx.M)
	if pyx.GetS(u, "kind") != "engineering" || pyx.GetS(u, "effect") != "quantity" || pyx.GetS(u, "decisionKey") == "" {
		t.Fatalf("unknown not filled: %v", u)
	}
	if _, ok := pyx.GetL(u, "checkedSourceRefs")[0].(pyx.M)["region"]; !ok {
		t.Fatal("region missing in checkedSourceRefs")
	}
	cov := pyx.GetL(pyx.GetM(out, "outputs"), "coverage")
	if len(cov) != 2 || pyx.GetS(cov[0].(pyx.M), "reason") == "" || pyx.GetS(cov[1].(pyx.M), "status") != "read" {
		t.Fatalf("coverage = %v, want read with reasons", cov)
	}
}
