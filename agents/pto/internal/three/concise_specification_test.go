// Порты tests/test_concise_specification.py: schema/policy guards, publishing
// guard, pipeline с непригодным повествованием.
package three_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

var specRef = pyx.M{"fileId": "pdf", "page": int64(1), "region": nil}

func specParagraph(text string, ids []string) pyx.M {
	rowIDs := pyx.L{}
	if ids == nil {
		rowIDs = pyx.L{"w"}
	} else {
		for _, id := range ids {
			rowIDs = append(rowIDs, id)
		}
	}
	return pyx.M{"text": text, "rowIds": rowIDs, "sourceRefs": pyx.L{pyx.DeepCopy(specRef)}}
}

func specContent(ids []string) pyx.M {
	p := specParagraph("Сохранить профиль деталей.", ids)
	group := pyx.DeepCopyM(p)
	group["title"] = "Ремонт отделки"
	return pyx.M{"subject": specParagraph("Локальный ремонт наружных элементов.", []string{}),
		"workGroups": pyx.L{group}, "requirements": pyx.L{pyx.DeepCopy(p)},
		"acceptance":     pyx.L{specParagraph("Осмотр поверхности и передача результата.", []string{})},
		"clarifications": pyx.L{}}
}

func TestSpecHistoricalSchemaAndPolicyUnchanged(t *testing.T) {
	for _, role := range []string{"reader", "composer", "reviewer"} {
		if canonjson.MustCanonical(three.ProviderSchema(role, pyx.M{})) != canonjson.MustCanonical(three.ProviderSchema(role, pyx.M{})) {
			t.Fatal("provider schema unstable")
		}
	}
	readerSchema := three.ResponseSchema("reader")
	if canonjson.MustCanonical(three.ConciseSpecificationSchema(readerSchema, "reader")) != canonjson.MustCanonical(readerSchema) {
		t.Fatal("reader schema must be unchanged")
	}
	if three.ConciseSpecificationEnabled(pyx.M{}) {
		t.Fatal("policy off by default")
	}
	func() {
		defer func() {
			r := recover()
			if rb, ok := r.(*contracts.RuleBlock); !ok || rb.Code != "concise_specification_policy_invalid" {
				t.Fatalf("panic=%v", r)
			}
		}()
		three.ConciseSpecificationEnabled(pyx.M{"conciseSpecificationPolicy": pyx.M{"version": "wrong"}})
	}()
	out := pyx.GetM(pyx.GetM(pyx.GetM(three.ConciseSpecificationSchema(three.ResponseSchema("composer"), "composer"), "$defs"), "composerResponse"), "properties")
	outputs := pyx.GetM(out, "outputs")
	if !containsStrT(pyx.ToStrList(pyx.Get(outputs, "required")), "technicalSpecification") {
		t.Fatal("technicalSpecification must be required")
	}
	baseOut := pyx.GetM(pyx.GetM(pyx.GetM(three.ResponseSchema("composer"), "$defs"), "composerResponse"), "properties")
	if pyx.GetM(pyx.GetM(baseOut, "outputs"), "properties")["technicalSpecification"] != nil {
		t.Fatal("base schema must not contain technicalSpecification")
	}
}

func TestSpecLocalGuardDoesNotApproveOrChangeQuantities(t *testing.T) {
	rows := []pyx.M{{"id": "w", "kind": "work", "quantity": nil}}
	output := pyx.M{"rows": pyx.L{rows[0]}, "materials": pyx.L{}, "technicalSpecification": specContent(nil)}
	result := pyx.M{"rows": pyx.DeepCopyL(pyx.L{rows[0]}), "cabinetProof": pyx.M{"pages": pyx.L{pyx.DeepCopy(specRef)}}}
	before := canonjson.MustCanonical(output)
	manifest := pyx.M{"conciseSpecificationPolicy": pyx.DeepCopy(three.ConciseSpecificationPolicy)}
	three.SpecAttach(result, manifest, output)
	if pyx.GetS(pyx.GetM(result, "technicalSpecification"), "status") != "ready" {
		t.Fatalf("report=%v", pyx.GetM(result, "technicalSpecification"))
	}
	if canonjson.MustCanonical(output) != before {
		t.Fatal("output mutated")
	}
	pyx.GetL(pyx.GetM(output, "technicalSpecification"), "requirements")[0].(pyx.M)["sourceRefs"] = pyx.L{pyx.M{"fileId": "other-project", "page": int64(1), "region": nil}}
	three.SpecAttach(result, manifest, output)
	report := pyx.GetM(result, "technicalSpecification")
	if pyx.GetS(report, "reason") != "foreign_source" || pyx.Get(report, "content") != nil {
		t.Fatalf("report=%v", report)
	}
}

func TestSpecMissingForeignAndServiceText(t *testing.T) {
	if got := pyx.GetS(three.SpecReport(nil, nil, nil), "reason"); got != "not_prepared" {
		t.Fatalf("reason=%s", got)
	}
	c := specContent(nil)
	pyx.GetL(c, "requirements")[0].(pyx.M)["rowIds"] = pyx.L{"other"}
	if got := pyx.GetS(three.SpecReport(c, []pyx.M{{"id": "w"}}, pyx.L{specRef}), "reason"); got != "foreign_row" {
		t.Fatalf("reason=%s", got)
	}
	if got := pyx.GetS(three.SpecReport(specContent(nil), []pyx.M{{"id": "w"}, {"id": "missing"}}, pyx.L{specRef}), "reason"); got != "work_coverage_gap" {
		t.Fatalf("reason=%s", got)
	}
	for _, text := range []string{"https://private.invalid", "three_agent_response_invalid", "# Заголовок"} {
		c := specContent(nil)
		pyx.GetM(c, "subject")["text"] = text
		if got := pyx.GetS(three.SpecReport(c, []pyx.M{{"id": "w"}}, pyx.L{specRef}), "reason"); got != "service_text" {
			t.Fatalf("text=%q reason=%s", text, got)
		}
	}
}

func TestSpecBadNarrativeNeverBlocksVor(t *testing.T) {
	for _, malformed := range []string{"omitted", "overlong", "foreign_source", "wrong_type"} {
		t.Run(malformed, func(t *testing.T) {
			prepared, blobs, size := prepareFixtureData(t)
			prepared["inputSha256"] = digestOf2(prepared)
			m := threeManifest(t, prepared, size)
			m["conciseSpecificationPolicy"] = pyx.DeepCopy(three.ConciseSpecificationPolicy)
			q := newMemoryQueue(prepared, blobs)
			var requests []pyx.M
			transport := syntheticTransport(t, &requests, func(packet, wire pyx.M) {
				if pyx.GetS(packet, "role") != "composer" || malformed == "omitted" {
					return
				}
				ids := []string{}
				for _, r := range pyx.GetL(pyx.GetM(wire, "outputs"), "rows") {
					ids = append(ids, pyx.GetS(r.(pyx.M), "id"))
				}
				narrative := specContent(ids)
				ref := pyx.GetL(pyx.GetL(pyx.GetM(wire, "outputs"), "rows")[0].(pyx.M), "sourceRefs")[0]
				for _, p := range append(append(append(pyx.L{pyx.GetM(narrative, "subject")}, pyx.GetL(narrative, "workGroups")...), pyx.GetL(narrative, "requirements")...), pyx.GetL(narrative, "acceptance")...) {
					p.(pyx.M)["sourceRefs"] = pyx.L{pyx.DeepCopy(ref)}
				}
				if malformed == "overlong" {
					text := ""
					for i := 0; i < 1201; i++ {
						text += "x"
					}
					pyx.GetM(narrative, "subject")["text"] = text
				}
				if malformed == "foreign_source" {
					pyx.GetL(pyx.GetM(narrative, "subject"), "sourceRefs")[0].(pyx.M)["fileId"] = "foreign-project"
				}
				if malformed == "wrong_type" {
					pyx.GetM(wire, "outputs")["technicalSpecification"] = int64(123)
				} else {
					pyx.GetM(wire, "outputs")["technicalSpecification"] = narrative
				}
			})
			job := pyx.M{"id": "job"}
			outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
			if pyx.GetS(outcome, "status") != "calculated_draft" {
				t.Fatalf("status=%v issue=%v diagnostic=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"))
			}
			result := pyx.GetM(outcome, "result")
			row := pyx.GetL(result, "rows")[0].(pyx.M)
			if pyx.Str(pyx.Get(row, "quantity")) != "10" || pyx.GetS(row, "status") != "confirmed" {
				t.Fatalf("row=%v", row)
			}
			if pyx.GetS(pyx.GetM(result, "technicalSpecification"), "status") != "unavailable" {
				t.Fatalf("technicalSpecification=%v", pyx.GetM(result, "technicalSpecification"))
			}
			if len(requests) != 3 {
				t.Fatalf("requests=%d", len(requests))
			}
		})
	}
}
