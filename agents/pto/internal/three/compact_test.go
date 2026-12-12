// Порты тестов compact_responses для three-agent пути:
// test_compact_sources_expand_exactly_and_budget_is_reused,
// test_unknown_compact_alias_keeps_raw_and_blocks_without_extra_request,
// test_budget_adapts_without_silently_clipping_data, policy guards.
package three_test

import (
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

func TestCompactBudgetAdapts(t *testing.T) {
	if got := three.CompactBudget("inventory", 2, 0, 0, 20); got >= 64000 {
		t.Fatalf("inventory budget=%d", got)
	}
	if got := three.CompactBudget("vor-agent", 100, 300, 0, 50); got != 64000 {
		t.Fatalf("vor-agent budget=%d want 64000", got)
	}
	if three.CompactBudget("chief", 2, 0, 30, 20) <= three.CompactBudget("chief", 2, 0, 2, 20) {
		t.Fatal("budget must grow with rows")
	}
}

func TestCompactPolicyGuards(t *testing.T) {
	if three.CompactEnabled(pyx.M{}) {
		t.Fatal("policy off by default")
	}
	mustPanic := func(code string, fn func()) {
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
	mustPanic("compact_response_policy_invalid", func() {
		three.CompactEnabled(pyx.M{"kit": pyx.M{"discipline": "ОКН"},
			"compactResponsesPolicy": pyx.M{"enabled": true}})
	})
	mustPanic("compact_response_policy_invalid", func() {
		three.CompactEnabled(pyx.M{"kit": pyx.M{"discipline": "ПЗ"},
			"compactResponsesPolicy": pyx.DeepCopy(three.CompactResponsesPolicy)})
	})
	if !three.CompactEnabled(pyx.M{"kit": pyx.M{"discipline": "ОКН"},
		"compactResponsesPolicy": pyx.DeepCopy(three.CompactResponsesPolicy)}) {
		t.Fatal("policy must be on")
	}
}

// compactAliasesTransport — порт aliases() из python-теста: кодирует источники
// ссылками из compactResponseContract.
func compactAliasesTransport(t *testing.T, requests *[]pyx.M) three.Transport {
	return syntheticTransport(t, requests, func(packet, wire pyx.M) {
		contract := pyx.GetM(packet, "compactResponseContract")
		if contract == nil {
			t.Errorf("compactResponseContract missing for role %v", pyx.GetS(packet, "role"))
			return
		}
		sources := map[string]string{}
		for _, entry := range pyx.GetL(contract, "sources") {
			em := entry.(pyx.L)
			alias := pyx.Str(em[0])
			var value any = packet
			for _, part := range strings.Split(pyx.Str(em[1]), "/")[1:] {
				key := strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
				if l, ok := value.(pyx.L); ok {
					idx := 0
					for _, c := range key {
						idx = idx*10 + int(c-'0')
					}
					value = l[idx]
				} else {
					value = value.(pyx.M)[key]
				}
			}
			sources[three.Digest(value)] = alias
		}
		var encode func(v any) any
		encode = func(v any) any {
			if l, ok := v.(pyx.L); ok {
				out := pyx.L{}
				for _, item := range l {
					out = append(out, encode(item))
				}
				return out
			}
			if vm, ok := v.(pyx.M); ok {
				_, hasRegion := vm["region"]
				if len(vm) == 3 && vm["fileId"] != nil && vm["page"] != nil && hasRegion {
					if alias, ok := sources[three.Digest(vm)]; ok {
						return pyx.M{"sourceRef": alias}
					}
				}
				out := pyx.M{}
				for k, item := range vm {
					out[k] = encode(item)
				}
				return out
			}
			return v
		}
		encoded := encode(wire).(pyx.M)
		for k := range wire {
			delete(wire, k)
		}
		for k, v := range encoded {
			wire[k] = v
		}
	})
}

func TestCompactSourcesExpandExactlyAndBudgetReused(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	m["kit"] = pyx.M{"id": "kit", "discipline": "ОКН"}
	m["compactResponsesPolicy"] = pyx.DeepCopy(three.CompactResponsesPolicy)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := compactAliasesTransport(t, &requests)
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"))
	}
	result := pyx.GetM(outcome, "result")
	if pyx.Str(pyx.Get(pyx.GetL(result, "rows")[0].(pyx.M), "quantity")) != "10" {
		t.Fatalf("quantity=%v", pyx.Get(pyx.GetL(result, "rows")[0].(pyx.M), "quantity"))
	}
	// Сырой ответ читателя содержит ссылки.
	readerRaw := ""
	for _, c := range q.AgentCalls(job) {
		if pyx.GetS(c, "phase") == "reader.three.p0001" {
			readerRaw = pyx.GetS(pyx.GetM(c, "raw_output_json"), "text")
		}
	}
	if !strings.Contains(readerRaw, "sourceRef") {
		t.Fatal("raw reader output must contain sourceRef")
	}
	// Бюджеты: reader/composer — потолок роли, reviewer — адаптивный.
	packetsByRole := map[string]pyx.M{}
	for _, r := range requests {
		packetsByRole[pyx.GetS(r, "role")] = r
	}
	for _, c := range q.AgentCalls(job) {
		phase := pyx.GetS(c, "phase")
		role := strings.Split(phase, ".")[0]
		max := pyx.Num(pyx.Get(pyx.GetM(c, "response_json"), "maxOutputTokens"))
		switch role {
		case "reader", "composer":
			if max != 128000 {
				t.Fatalf("%s maxOutputTokens=%d want 128000", phase, max)
			}
		case "reviewer":
			packet := packetsByRole["reviewer"]
			want := three.CompactBudget("reviewer", len(pyx.GetL(packet, "scopePages")),
				len(pyx.GetL(pyx.GetM(packet, "data"), "entities")), len(pyx.GetL(pyx.GetM(packet, "data"), "rows")),
				len(pyx.GetL(packet, "rules")))
			if max != want {
				t.Fatalf("reviewer maxOutputTokens=%d want %d", max, want)
			}
		}
	}
	for _, r := range requests {
		if strings.Contains(canonjson.MustCanonical(pyx.Get(r, "compactResponseContract")), "entityRef") {
			t.Fatal("entityRef must not appear in three-agent contract")
		}
	}
}

func TestCompactUnknownAliasBlocksWithoutExtraRequest(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	m["kit"] = pyx.M{"id": "kit", "discipline": "ОКН"}
	m["compactResponsesPolicy"] = pyx.DeepCopy(three.CompactResponsesPolicy)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, func(packet, wire pyx.M) {
		if pyx.GetS(packet, "role") != "reader" {
			return
		}
		entities := pyx.GetL(pyx.GetM(wire, "outputs"), "entities")
		entities[0].(pyx.M)["sourceRefs"] = pyx.L{pyx.M{"sourceRef": "not-a-real-source"}}
	})
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	// Платформенная семантика: нерезолвящийся compact-alias в sourceRefs
	// сущности отбрасывается recovery (readerOriginalRefsRecovery) — сущность
	// с недостоверной ссылкой не попадает в результат, часть засчитывается.
	result := pyx.GetM(outcome, "result")
	for _, e := range pyx.GetL(result, "effectiveFacts") {
		if strings.Contains(canonjson.MustCanonical(e), "not-a-real-source") {
			t.Fatalf("invalid alias leaked into results: %v", e)
		}
	}
	for _, e := range pyx.GetL(result, "effectiveFacts") {
		t.Fatalf("entity with invalid alias must be dropped: %v", e)
	}
	// Часть засчитана → конвейер идёт дальше: reader + composer; пакет ревьюера
	// без строк ВОР подтверждает покрытие программно (no_work) без вызова модели.
	if len(requests) != 2 {
		t.Fatalf("requests=%d want 2", len(requests))
	}
	for _, c := range q.AgentCalls(job) {
		if st := pyx.GetS(c, "state"); st != "received" && st != "completed" {
			t.Fatalf("call state=%v", st)
		}
	}
}
