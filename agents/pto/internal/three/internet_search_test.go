// Порты tests/test_internet_search.py и test_reference_resolution.py
// (unit-уровень): URL guards, validate_report, verification_valid, safe_query,
// validate_plan guards.
package three_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

const testWebURL = "https://manufacturer.example/technical-sheet"

func webFinding() pyx.M {
	return pyx.M{"id": "WEB-1", "kind": "material_data", "parameter": "Технология очистки",
		"value": "Пробный участок перед применением", "unit": nil, "sourceUrl": testWebURL,
		"sourceTitle": "Технический лист изготовителя", "sourceDate": nil, "documentPoint": "Подготовка",
		"edition": nil, "applicability": "Справочно; соответствие материалу ОКН требует проверки инженера.",
		"rowIds": pyx.L{"w"}, "sourceType": "manufacturer"}
}

func webWire(searched bool) pyx.M {
	decision, reason := "not_needed", "Геометрия и технология заданы исходными документами."
	missing := pyx.L{}
	findings := pyx.L{}
	if searched {
		decision, reason = "searched", "Проверен общий источник технологии."
		missing = pyx.L{"Общая технология"}
		findings = pyx.L{webFinding()}
	}
	return pyx.M{"decision": decision, "reason": reason, "missingParameters": missing, "findings": findings}
}

func webTool() pyx.M {
	return pyx.M{"type": "web_search_call", "id": "ws-test", "status": "completed",
		"action": pyx.M{"type": "search", "queries": pyx.L{"подготовка поверхности технический лист очистка"},
			"sources": pyx.L{pyx.M{"type": "url", "url": testWebURL}}}}
}

func mustBlockI(t *testing.T, code string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		rb, ok := r.(*contracts.RuleBlock)
		if !ok || rb.Code != code {
			t.Fatalf("panic=%v, want %s", r, code)
		}
	}()
	fn()
}

func TestInternetFabricatedLinkAndFakeSearchRejected(t *testing.T) {
	saved := three.InternetReceipt(pyx.M{"output": pyx.L{webTool()}})
	data := webWire(true)
	pyx.GetL(data, "findings")[0].(pyx.M)["sourceUrl"] = "https://invented.example/norm"
	mustBlockI(t, "internet_search_source_not_retrieved", func() {
		three.ValidateInternetReport(data, saved, map[string]bool{"w": true})
	})
	mustBlockI(t, "internet_search_evidence_missing", func() {
		three.ValidateInternetReport(webWire(true), three.InternetReceipt(pyx.M{"output": pyx.L{}}), map[string]bool{"w": true})
	})
}

func TestInternetNoEvidenceWithoutFindings(t *testing.T) {
	data := webWire(true)
	data["decision"] = "no_evidence"
	data["findings"] = pyx.L{}
	out := three.ValidateInternetReport(data, three.InternetReceipt(pyx.M{"output": pyx.L{webTool()}}), map[string]bool{"w": true})
	if len(pyx.GetL(out, "findings")) != 0 {
		t.Fatalf("findings=%v", pyx.GetL(out, "findings"))
	}
}

func TestInternetCitationAndOpenPageReceiptsAccepted(t *testing.T) {
	openPage := pyx.M{"type": "web_search_call", "id": "ws-1", "status": "completed",
		"action": pyx.M{"type": "open_page", "url": testWebURL}}
	citation := pyx.L{webTool(), pyx.M{"type": "message", "content": pyx.L{
		pyx.M{"type": "output_text", "annotations": pyx.L{pyx.M{"type": "url_citation", "url": testWebURL, "title": "Техлист"}}}}}}
	for _, output := range []pyx.L{{openPage}, citation} {
		out := three.ValidateInternetReport(webWire(true), three.InternetReceipt(pyx.M{"output": output}), map[string]bool{"w": true})
		if pyx.GetS(pyx.GetL(out, "findings")[0].(pyx.M), "sourceUrl") != testWebURL {
			t.Fatalf("findings=%v", pyx.GetL(out, "findings"))
		}
	}
}

func TestInternetPrivateURLsRejected(t *testing.T) {
	for _, u := range []string{"file:///etc/passwd", "http://localhost/a", "http://127.0.0.1/a",
		"http://10.0.0.1/a", "https://x.internal/a", "https://user:secret@manufacturer.example/a", "javascript:alert(1)"} {
		if got := three.PublicURL(u); got != "" {
			t.Fatalf("url %q must be rejected, got %q", u, got)
		}
	}
	if got := three.PublicURL(testWebURL); got != testWebURL {
		t.Fatalf("public url=%q", got)
	}
}

func TestInternetToolErrorAndLimitExplicit(t *testing.T) {
	failed := pyx.DeepCopyM(webTool())
	failed["status"] = "failed"
	mustBlockI(t, "internet_search_tool_incomplete", func() {
		three.ValidateInternetReport(webWire(true), three.InternetReceipt(pyx.M{"output": pyx.L{failed}}), map[string]bool{"w": true})
	})
	many := pyx.L{}
	for i := 0; i < 13; i++ {
		many = append(many, webTool())
	}
	mustBlockI(t, "internet_search_tool_incomplete", func() {
		three.ValidateInternetReport(webWire(true), three.InternetReceipt(pyx.M{"output": many}), map[string]bool{"w": true})
	})
}

func TestInternetChiefMustReviewEveryFinding(t *testing.T) {
	report := three.ValidateInternetReport(webWire(true), three.InternetReceipt(pyx.M{"output": pyx.L{webTool()}}), map[string]bool{"w": true})
	mustBlockI(t, "chief_internet_coverage_gap", func() {
		three.ReviewInternetReport(report, pyx.L{})
	})
	three.ReviewInternetReport(report, pyx.L{pyx.M{"findingId": "WEB-1", "status": "needs_review",
		"reason": "Технологию следует согласовать с проектом ОКН."}})
	if len(pyx.GetL(report, "review")) != 1 {
		t.Fatalf("review=%v", pyx.GetL(report, "review"))
	}
}

func TestVerificationValidCases(t *testing.T) {
	at := "2026-06-01T00:00:00Z"
	for _, tc := range [][3]any{
		{"engineer_approved", "2027-01-01T00:00:00Z", false},
		{"published", "2026-01-01T00:00:00Z", false},
		{"published", "2027-01-01T00:00:00Z", true},
	} {
		state, expiry, conflict := tc[0].(string), tc[1].(string), tc[2].(bool)
		status := "needs_review"
		if conflict {
			status = "conflict"
		}
		s := pyx.M{"status": status, "humanVerification": pyx.M{"state": state, "general": true,
			"reviewer": "engineer", "reviewedAt": at, "publisher": "owner", "publishedAt": at,
			"comment": "Source checked", "conditions": "Only masonry", "validUntil": expiry}}
		if three.VerificationValid(s, at) {
			t.Fatalf("must be invalid: %v", tc)
		}
	}
	// Валидная published-запись.
	s := pyx.M{"status": "needs_review", "kind": "material_data", "humanVerification": pyx.M{"state": "published",
		"general": true, "reviewer": "engineer", "reviewedAt": "2026-01-01T00:00:00Z", "publisher": "owner",
		"publishedAt": "2026-02-01T00:00:00Z", "comment": "ok", "conditions": "masonry",
		"validUntil": "2027-01-01T00:00:00Z"}}
	if !three.VerificationValid(s, at) {
		t.Fatal("published record must be valid")
	}
	// Норма без редакции/пункта не переиспользуется.
	s["kind"] = "norm"
	if three.VerificationValid(s, at) {
		t.Fatal("norm without edition/point must be invalid")
	}
}

func TestSafeQueryPrivate(t *testing.T) {
	m := pyx.M{"kit": pyx.M{"id": "kit", "title": "Секретный объект", "projectId": "p1"},
		"files": pyx.L{pyx.M{"path": "secret/plan.pdf"}}}
	if three.SafeQuery("Секретный объект расход", m) {
		t.Fatal("private title must be rejected")
	}
	if three.SafeQuery("secret/plan.pdf расход", m) {
		t.Fatal("file path must be rejected")
	}
	if three.SafeQuery("ул. Ленина 5 расход", m) {
		t.Fatal("address must be rejected")
	}
	if !three.SafeQuery("расход краски на м2 фасада", m) {
		t.Fatal("general query must be accepted")
	}
}

// referencePlanFixture — минимальный план для validate_plan guards.
func referencePlanFixture() (pyx.M, pyx.M, pyx.M, pyx.M) {
	manifest := pyx.M{"kit": pyx.M{"id": "kit", "discipline": "ОКН"},
		"referenceResolutionAt": "2026-06-01T00:00:00Z",
		"clarifications":        pyx.L{}}
	row := pyx.M{"id": "w", "kind": "work", "unit": "m2",
		"operationChoice": pyx.M{"id": "FACADE-PAINT", "method": "RECT-AREA"},
		"sourceRefs":      pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": nil}},
		"entityIds":       pyx.L{"surface"}, "catalogueParameterIds": pyx.L{}}
	out := pyx.M{"rows": pyx.L{row}, "materials": pyx.L{},
		"referencePlan": pyx.L{
			pyx.M{"rowId": "w", "topic": "method", "key": "метод", "source": "registry",
				"recordIds": pyx.L{"RECT-AREA"}, "sourceRefs": pyx.L{}, "reason": "Типовая формула.", "query": nil},
			pyx.M{"rowId": "w", "topic": "norm", "key": "норма", "source": "missing",
				"recordIds": pyx.L{}, "sourceRefs": pyx.L{}, "reason": "Норма не найдена.", "query": "норма расхода краски"},
		}}
	prepared := pyx.M{"pages": pyx.L{pyx.M{"fileId": "f", "page": int64(1)}}}
	return manifest, out, row, prepared
}

func TestValidatePlanGuards(t *testing.T) {
	// Покрытие method+norm обязательно (quantity_only выключен — нужен и price).
	m, out, _, prepared := referencePlanFixture()
	mustBlockI(t, "reference_plan_coverage_gap", func() {
		three.ValidateReferencePlan(m, out, pyx.M{}, prepared)
	})
	// Типовая арифметика не уходит в поиск.
	m, out, _, prepared = referencePlanFixture()
	m["quantityOnlyPolicy"] = pyx.DeepCopy(vorQuantityOnlyPolicy())
	plan := pyx.GetL(out, "referencePlan")
	plan[0].(pyx.M)["source"] = "missing"
	plan[0].(pyx.M)["recordIds"] = pyx.L{}
	plan[0].(pyx.M)["query"] = "Формула прямоугольника"
	mustBlockI(t, "reference_typical_formula_research_forbidden", func() {
		three.ValidateReferencePlan(m, out, pyx.M{}, prepared)
	})
	// Выдуманный recordId у registry.
	m, out, _, prepared = referencePlanFixture()
	m["quantityOnlyPolicy"] = pyx.DeepCopy(vorQuantityOnlyPolicy())
	pyx.GetL(out, "referencePlan")[0].(pyx.M)["recordIds"] = pyx.L{"invented"}
	mustBlockI(t, "reference_registry_invalid", func() {
		three.ValidateReferencePlan(m, out, pyx.M{}, prepared)
	})
	// Частный запрос не уходит в поиск.
	m, out, _, prepared = referencePlanFixture()
	m["quantityOnlyPolicy"] = pyx.DeepCopy(vorQuantityOnlyPolicy())
	pyx.GetM(m, "kit")["title"] = "Секретный объект"
	pyx.GetL(out, "referencePlan")[1].(pyx.M)["query"] = "Секретный объект расход"
	mustBlockI(t, "reference_query_invalid", func() {
		three.ValidateReferencePlan(m, out, pyx.M{}, prepared)
	})
	// Валидный план: registry + missing → один request.
	m, out, _, prepared = referencePlanFixture()
	m["quantityOnlyPolicy"] = pyx.DeepCopy(vorQuantityOnlyPolicy())
	requests := three.ValidateReferencePlan(m, out, pyx.M{}, prepared)
	if len(requests) != 1 || pyx.GetS(requests[0].(pyx.M), "topic") != "norm" {
		t.Fatalf("requests=%v", requests)
	}
}

func vorQuantityOnlyPolicy() pyx.M {
	return pyx.M{"version": "INZH-QUANTITY-ONLY-2026.10-28.1", "enabled": true, "mode": "quantities_only",
		"prices": false, "laborHours": false, "technicalNorms": true, "consumptionNorms": true}
}

var _ = canonjson.MustCanonical
