package three

import (
	"strings"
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

func TestRecoverComposerTruncatedUnknowns(t *testing.T) {
	raw := `{"role":"composer","partId":"global","contractVersion":"INZH-THREE-AGENT-2026.10-30.7","inputSnapshotSha256":"` + strings.Repeat("a", 64) + `","outputs":{"rows":[],"materials":[],"formulaResearch":[],"referencePlan":[],"findings":[],"workSuggestions":[],"ruleChecks":[],"unknowns":[{"id":"u1","kind":"technical","objectId":null,"rowIds":[],"parameterBindings":[],"missingItem":"Марка сваи","reason":"Нет в тексте","affectedRowsOrOperations":[],"checkedSourceRefs":[],"requestedDocumentOrParameter":"ВОР","effect":"quantity","cause":"missing_source","decisionKey":"dk1"},{"affectedRowsOrOperations":["work_scope"],"cause":"extraction_error","checkedSourceRefs":[{"fileId":"f1","page":26,"region":null`
	salv, ok := SalvageTruncatedJSON(raw)
	if !ok {
		t.Fatal("salvage failed")
	}
	v, err := parseJSONPreservingNumbers(salv)
	if err != nil {
		t.Fatal(err)
	}
	wire := v.(pyx.M)
	if err := validateAgainstSchema(ResponseSchema("composer"), wire); err == nil {
		t.Fatal("expected schema error before recovery")
	}
	longID := "unknown_scan_continuation_clarification_opt_option_var_alt_varying"
	for i := 0; i < 25; i++ {
		longID += "_opt_option_var_alt_varying"
	}
	outs := pyx.GetM(wire, "outputs")
	outs["unknowns"] = append(pyx.GetL(outs, "unknowns"), pyx.M{
		"id": longID, "kind": "bogus", "effect": "wrong", "cause": "unknown",
		"missingItem": "Диаметр", "reason": "Шум OCR", "decisionKey": longID,
	})
	wire, rec := RecoverDegenerateUnknowns(wire)
	if rec != nil {
		t.Fatalf("single family member must be kept, rec=%v", rec)
	}
	wire, _ = RecoverQuestionRequiredStrings(wire)
	wire, rec = RecoverUnknownRequiredFields("composer", wire)
	if rec == nil {
		t.Fatal("composer recovery did not run")
	}
	if err := validateAgainstSchema(ResponseSchema("composer"), wire); err != nil {
		t.Fatalf("schema invalid after composer recovery: %v", err)
	}
	unks := pyx.GetL(pyx.GetM(wire, "outputs"), "unknowns")
	if got := pyx.GetS(unks[1].(pyx.M), "kind"); got != "engineering" {
		t.Fatalf("kind = %q", got)
	}
	if got := pyx.GetS(unks[2].(pyx.M), "cause"); got != "missing_parameter" {
		t.Fatalf("cause = %q", got)
	}
	if got := len([]rune(pyx.GetS(unks[2].(pyx.M), "decisionKey"))); got > 200 {
		t.Fatalf("decisionKey len = %d > 200", got)
	}
}

func TestRecoverDegenerateUnknowns(t *testing.T) {
	mk := func(id, missing string) pyx.M {
		return pyx.M{"id": id, "objectId": "", "cause": "extraction_error",
			"missingItem": missing, "requestedDocumentOrParameter": "Конкретизация диаметра бетона в опоре"}
	}
	wire := pyx.M{"outputs": pyx.M{"unknowns": pyx.L{
		mk("unknown_scan_continuation_clarification", "Пояснение к параметру d=0.4 м"),
		mk("unknown_scan_continuation_clarification_alt", "Пояснение к параметру d=0.5 м"),
		mk("unknown_scan_continuation_clarification_opt_option_var_alt", "Пояснение к параметру d=0.8 м"),
		mk("unknown_scan_continuation_clarification_opt_option_var_alt_varying_opt", "Пояснение к параметру d=1.0 м"),
		mk("unknown_scan_continuation_clarification_opt_option_var_alt_varying_opt_opt", "Пояснение к параметру d=1.2 м"),
		mk("u_other", "Точная марка бетона ростверка"),
	}}}
	legit := mk("u_legit", "Пояснение к параметру d=0.4 м")
	legit["objectId"] = "opora18p"
	dup := mk("u_dup", "Пояснение к параметру d=0.4 м")
	dup["objectId"] = "opora18p"
	wire["outputs"].(pyx.M)["unknowns"] = append(wire["outputs"].(pyx.M)["unknowns"].(pyx.L), legit, dup)
	out, rec := RecoverDegenerateUnknowns(wire)
	if rec == nil || pyx.Num(rec["droppedDegenerateUnknowns"]) != 3 {
		t.Fatalf("rec = %v", rec)
	}
	kept := pyx.GetL(pyx.GetM(out, "outputs"), "unknowns")
	var ids []string
	for _, k := range kept {
		ids = append(ids, pyx.GetS(k.(pyx.M), "id"))
	}
	want := []string{
		"unknown_scan_continuation_clarification",
		"unknown_scan_continuation_clarification_alt",
		"unknown_scan_continuation_clarification_opt_option_var_alt",
		"u_other", "u_legit",
	}
	if len(ids) != len(want) {
		t.Fatalf("kept ids = %v, want %v", ids, want)
	}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("kept ids = %v, want %v", ids, want)
		}
	}
}

func TestRecoverEntityCheckRequiredFields(t *testing.T) {
	raw := `{"role":"reviewer","partId":"p0001","contractVersion":"INZH-THREE-AGENT-2026.10-30.7","inputSnapshotSha256":"` + strings.Repeat("b", 64) + `","outputs":{"rowChecks":[],"entityChecks":[{"entityId":"Опора№17п","field":"SWAY_VERTICAL_I_GROUP_OP17P","verdict":"pass","reason":"50 шт подтверждено","checkedSourceRefs":[{"fileId":"f1","page":9}],"checkedAnswers":[]},{"entityId":"Опора№18п","field":"SWAY_VERTICAL_I_GROUP_OP17P","verdict":"pass","reason":"","checkedSourceRefs":[],"checkedAnswers":[]},{}],"findingChecks":[{"findingId":"f1","status":"suitable","reason":"ok"},{}],"coverage":[],"unknowns":[],"ruleChecks":[],"summary":"Проверено"}}`
	v, err := parseJSONPreservingNumbers(raw)
	if err != nil {
		t.Fatal(err)
	}
	wire := v.(pyx.M)
	out, rec := RecoverEntityCheckRequiredFields(wire)
	if rec == nil || pyx.Num(rec["droppedEmptyChecks"]) != 2 || pyx.Num(rec["filledChecks"]) != 1 {
		t.Fatalf("rec = %v", rec)
	}
	ecs := pyx.GetL(pyx.GetM(out, "outputs"), "entityChecks")
	if len(ecs) != 2 {
		t.Fatalf("entityChecks len = %d, want 2", len(ecs))
	}
	if got := pyx.GetS(ecs[1].(pyx.M), "verdict"); got != "needs_review" {
		t.Fatalf("unverified pass must be downgraded, got %q", got)
	}
	if err := validateAgainstSchema(ResponseSchema("reviewer"), out); err != nil {
		t.Fatalf("reviewer wire invalid after recovery: %v", err)
	}
}
