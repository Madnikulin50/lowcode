// Порт execution_case из test_page_reading.py: pipeline с pageReadingPolicy —
// привязка значений к токенам pageEvidence, source checks, readerValidation.
package three_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

func TestReadingPipelineBindsTokens(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	m["pageReadingPolicy"] = pyx.DeepCopy(prep.PageReadingPolicy)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, func(packet, wire pyx.M) {
		if pyx.GetS(packet, "role") != "reader" {
			return
		}
		evidence := pyx.GetL(packet, "pageEvidence")
		if len(evidence) == 0 {
			t.Error("pageEvidence missing in reader packet")
			return
		}
		ev := evidence[0].(pyx.M)
		for _, e := range pyx.GetL(pyx.GetM(wire, "outputs"), "entities") {
			em := e.(pyx.M)
			for _, v := range pyx.GetL(em, "values") {
				vm := v.(pyx.M)
				var token pyx.M
				for _, l := range pyx.GetL(ev, "nativeLines") {
					for _, tok := range pyx.GetL(l.(pyx.M), "tokens") {
						if pyx.GetS(tok.(pyx.M), "literal") == pyx.GetS(vm, "value") {
							token = tok.(pyx.M)
						}
					}
				}
				if token == nil {
					t.Errorf("no token for value %v", pyx.Get(vm, "value"))
					continue
				}
				vm["sourceTokens"] = pyx.L{pyx.M{"fileId": pyx.Get(ev, "fileId"),
					"page": pyx.Get(ev, "page"), "tokenId": pyx.Get(token, "id")}}
			}
		}
	})
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v diagnostic=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"))
	}
	result := pyx.GetM(outcome, "result")
	if pyx.Str(pyx.Get(pyx.GetL(result, "rows")[0].(pyx.M), "quantity")) != "10" {
		t.Fatalf("quantity=%v", pyx.Get(pyx.GetL(result, "rows")[0].(pyx.M), "quantity"))
	}
	// numericSourceReview: значения связаны с native-токенами.
	review := pyx.GetM(result, "numericSourceReview")
	if review == nil {
		t.Fatal("numericSourceReview missing")
	}
	matched := 0
	for _, c := range pyx.GetL(review, "checks") {
		if pyx.GetS(c.(pyx.M), "status") == "matched_native" {
			matched++
		}
	}
	if matched != 2 {
		t.Fatalf("matched_native=%d checks=%v", matched, pyx.GetL(review, "checks"))
	}
	// readerValidation в checkpoint-кэше исхода.
	cache := pyx.GetM(outcome, "readerValidationCache")
	if cache == nil || pyx.GetS(cache, "version") != three.ReaderValidationVersion {
		t.Fatalf("readerValidationCache=%v", cache)
	}
	// sourceFacts неизменны.
	if canonjson.MustCanonical(pyx.Get(result, "sourceFacts")) != canonjson.MustCanonical(pyx.Get(result, "effectiveFacts")) {
		t.Fatal("sourceFacts changed")
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d", len(requests))
	}
}

func TestReaderPageEvidenceFitsPromptBudget(t *testing.T) {
	const budget = 80 * 1024
	old := three.PromptBytesBudget
	three.PromptBytesBudget = budget
	defer func() { three.PromptBytesBudget = old }()

	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	m["pageReadingPolicy"] = pyx.DeepCopy(prep.PageReadingPolicy)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, nil)
	outcome := three.Execute(q, pyx.M{"id": "job-budget"}, m, prepared, three.ExecuteOptions{Transport: transport})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v diagnostic=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"))
	}
	checked := 0
	for _, packet := range requests {
		if pyx.GetS(packet, "role") != "reader" {
			continue
		}
		checked++
		total := len(canonjson.MustCanonical(packet)) + len(three.Instructions("reader")) + 4096
		if total > budget {
			t.Fatalf("reader request %s exceeds budget: %d > %d", pyx.GetS(packet, "partId"), total, budget)
		}
	}
	if checked == 0 {
		t.Fatal("no reader requests captured")
	}
}
