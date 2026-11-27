// Порт three-agent пути reference_resolution: pipeline с достаточными
// источниками (без поиска) и с missing-нормой (один поисковый вызов).
package three_test

import (
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

// referenceTransport — транспорт с обработкой поискового вызова (tools).
func referenceTransport(t *testing.T, requests *[]pyx.M, searchCalls *[]pyx.M, normSource string) three.Transport {
	return func(body pyx.M) (pyx.M, error) {
		if pyx.Get(body, "tools") != nil {
			// Поисковый вызов reference research.
			*searchCalls = append(*searchCalls, pyx.DeepCopyM(body))
			small := pyx.GetS(pyx.GetL(pyx.GetL(body, "input")[1].(pyx.M), "content")[0].(pyx.M), "text")
			findings := pyx.L{}
			decision := "no_evidence"
			reason := "Подтверждение не найдено."
			if strings.Contains(small, "G2") {
				decision = "searched"
				reason = "Найден общий технический источник."
				findings = pyx.L{pyx.M{"id": "F1", "requestId": "G2", "kind": "technical_parameter",
					"parameter": "Норма расхода", "value": "0.25", "unit": "kg/m2",
					"sourceUrl": "https://manufacturer.example/technical-sheet", "sourceTitle": "Технический лист",
					"sourceDate": nil, "documentPoint": "Расход", "edition": nil,
					"applicability": "Справочно; требует проверки инженера.", "rowIds": pyx.L{},
					"sourceType": "manufacturer"}}
			}
			wire := pyx.M{"internetSearch": pyx.M{"decision": decision, "reason": reason,
				"missingParameters": pyx.L{}, "findings": findings}, "formulaResearch": pyx.L{}}
			return pyx.M{"id": "search", "model": pyx.Get(body, "model"), "status": "completed",
				"incomplete_details": nil, "usage": pyx.M{"input_tokens": int64(1), "output_tokens": int64(1)},
				"output": pyx.L{
					pyx.M{"type": "web_search_call", "id": "ws-1", "status": "completed",
						"action": pyx.M{"type": "search", "query": "норма расхода краски",
							"sources": pyx.L{pyx.M{"type": "url", "url": "https://manufacturer.example/technical-sheet"}}}},
					pyx.M{"type": "message", "content": pyx.L{pyx.M{"type": "output_text", "text": canonjson.MustCanonical(wire)}}},
				}}, nil
		}
		return syntheticTransport(t, requests, func(packet, wire pyx.M) {
			if pyx.GetS(packet, "role") != "composer" {
				return
			}
			plan := pyx.L{pyx.M{"rowId": "r0", "topic": "method", "key": "Метод расчёта", "source": "registry",
				"recordIds": pyx.L{"RECT-AREA"}, "sourceRefs": pyx.L{}, "reason": "Типовая формула из реестра.", "query": nil}}
			if normSource == "missing" {
				plan = append(plan, pyx.M{"rowId": "r0", "topic": "norm", "key": "Норма расхода", "source": "missing",
					"recordIds": pyx.L{}, "sourceRefs": pyx.L{}, "reason": "Норма не найдена в закреплённых источниках.",
					"query": "норма расхода краски фасада"})
			} else {
				plan = append(plan, pyx.M{"rowId": "r0", "topic": "norm", "key": "Норма расхода", "source": "not_applicable",
					"recordIds": pyx.L{}, "sourceRefs": pyx.L{}, "reason": "Работа не требует расходных норм.", "query": nil})
			}
			pyx.GetM(wire, "outputs")["referencePlan"] = plan
		})(body)
	}
}

func referenceManifest(t *testing.T, prepared pyx.M, size int) pyx.M {
	m := threeManifest(t, prepared, size)
	m["referenceResolutionPolicy"] = pyx.DeepCopy(three.ReferenceResolutionPolicy)
	m["internetSearch"] = pyx.DeepCopy(three.InternetSearchPolicy)
	m["referenceResolutionAt"] = "2026-11-01T00:00:00Z"
	return m
}

func TestReferenceSufficientSourcesNoSearch(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := referenceManifest(t, prepared, size)
	q := newMemoryQueue(prepared, blobs)
	var requests, searchCalls []pyx.M
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{
		Transport: referenceTransport(t, &requests, &searchCalls, "not_applicable")})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v diagnostic=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"))
	}
	if len(searchCalls) != 0 {
		t.Fatalf("searchCalls=%d want 0", len(searchCalls))
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d want 3", len(requests))
	}
	result := pyx.GetM(outcome, "result")
	resolution := pyx.GetM(result, "referenceResolution")
	if resolution == nil || len(pyx.GetL(resolution, "requested")) != 0 {
		t.Fatalf("referenceResolution=%v", resolution)
	}
	report := pyx.GetM(result, "internetSearch")
	if pyx.GetS(report, "decision") != "not_needed" || pyx.Num(pyx.Get(report, "toolCallCount")) != 0 {
		t.Fatalf("internetSearch=%v", report)
	}
	if pyx.Str(pyx.Get(pyx.GetL(result, "rows")[0].(pyx.M), "quantity")) != "10" {
		t.Fatalf("quantity=%v", pyx.Get(pyx.GetL(result, "rows")[0].(pyx.M), "quantity"))
	}
}

func TestReferenceMissingNormTriggersOneSearch(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := referenceManifest(t, prepared, size)
	q := newMemoryQueue(prepared, blobs)
	var requests, searchCalls []pyx.M
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{
		Transport: referenceTransport(t, &requests, &searchCalls, "missing")})
	if len(searchCalls) != 1 {
		t.Fatalf("searchCalls=%d want 1", len(searchCalls))
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d want 3 (reader/composer/reviewer)", len(requests))
	}
	result := pyx.GetM(outcome, "result")
	resolution := pyx.GetM(result, "referenceResolution")
	if resolution == nil {
		t.Fatal("referenceResolution missing")
	}
	if len(pyx.GetL(resolution, "requested")) != 1 || len(pyx.GetL(resolution, "searches")) != 1 {
		t.Fatalf("resolution=%v", resolution)
	}
	report := pyx.GetM(result, "internetSearch")
	if pyx.GetS(report, "decision") != "searched" || pyx.Num(pyx.Get(report, "toolCallCount")) != 1 {
		t.Fatalf("internetSearch=%v", report)
	}
	findings := pyx.GetL(result, "findings")
	if len(findings) != 1 {
		t.Fatalf("findings=%v", findings)
	}
	finding := findings[0].(pyx.M)
	if pyx.GetS(finding, "id") != "s1:F1" || pyx.GetS(finding, "status") != "needs_review" {
		t.Fatalf("finding=%v", finding)
	}
	row := pyx.GetL(result, "rows")[0].(pyx.M)
	// internetFindingIds остаётся composer'ским (первый проход — без находок);
	// связь находки со строкой — через findings[].rowIds.
	if got := pyx.ToStrList(pyx.Get(row, "internetFindingIds")); len(got) != 0 {
		t.Fatalf("internetFindingIds=%v", got)
	}
	if pyx.Str(pyx.Get(row, "quantity")) != "10" {
		t.Fatalf("quantity=%v", pyx.Get(row, "quantity"))
	}
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"))
	}
	// Тело поискового запроса не содержит частных данных проекта.
	searchBody := canonjson.MustCanonical(searchCalls[0])
	if strings.Contains(searchBody, "sheet.pdf") || strings.Contains(searchBody, "Synthetic OKN") {
		t.Fatal("private project data in search request")
	}
}
