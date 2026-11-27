// Порты tests/test_okn_autonomy.py: resolution_review semantic cases,
// schema/policy guards, pipeline с независимой проверкой смысла.
package three_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

var autonomyRefs = pyx.L{pyx.M{"fileId": "synthetic-document", "page": int64(3), "region": nil}}

func autonomyQuestion() pyx.M {
	return pyx.M{"id": "wall-height", "kind": "engineering", "effect": "quantity",
		"cause": "missing_parameter", "decisionKey": nil, "objectId": "wall", "rowIds": pyx.L{"clean-wall"},
		"parameterBindings": pyx.L{pyx.M{"entityId": "wall", "field": "height"}},
		"missingItem":       "Высота участка", "reason": "Размер не читается",
		"affectedRowsOrOperations": pyx.L{"Очистка поверхности"}, "checkedSourceRefs": pyx.L{pyx.DeepCopy(autonomyRefs)},
		"requestedDocumentOrParameter": "Уточните высоту участка фасада"}
}

func autonomyBase() (pyx.L, []pyx.M, []pyx.M, pyx.L) {
	e := pyx.M{"id": "coating", "kind": "material", "name": "Synthetic coating", "unit": "kg/m2",
		"values": pyx.M{"rate": "0.25"}, "sourceRefs": autonomyRefs}
	q := autonomyQuestion()
	q["id"] = "basis"
	q["objectId"] = "coating"
	q["issueClass"] = "parameter"
	q["effect"] = "consumption"
	q["cause"] = "missing_parameter"
	q["parameterBindings"] = pyx.L{pyx.M{"entityId": "coating", "field": "rate"}}
	q["checkedSourceRefs"] = autonomyRefs
	check := pyx.M{"questionId": "basis", "verdict": "resolved", "objectId": "coating",
		"applicationBasis": "full_cycle",
		"parameters":       pyx.L{pyx.M{"entityId": "coating", "field": "rate", "value": "0.25", "unit": "kg/m2"}},
		"sourceRefs":       autonomyRefs, "findingIds": pyx.L{}, "technologyEntityId": nil,
		"reason": "Synthetic whole-cycle statement checked."}
	questions := pyx.L{q}
	entities := []pyx.M{e}
	reviews := []pyx.M{{"questionChecks": pyx.L{check}, "findingChecks": pyx.L{}}}
	coverage := pyx.L{pyx.M{"fileId": "synthetic-document", "page": int64(3), "status": "read"}}
	return questions, entities, reviews, coverage
}

func TestAutonomySemanticCases(t *testing.T) {
	type fixture struct {
		questions pyx.L
		entities  []pyx.M
		reviews   []pyx.M
		coverage  pyx.L
	}
	technology := func(v *fixture) {
		q := v.questions[0].(pyx.M)
		q["issueClass"] = "technology"
		q["effect"] = "release"
		q["cause"] = "scope_choice"
		q["parameterBindings"] = pyx.L{}
		v.entities = append(v.entities, pyx.M{"id": "chosen-technology", "kind": "technology",
			"name": "Project specified treatment", "note": "objectId=coating", "values": pyx.M{},
			"sourceRefs": pyx.DeepCopyL(autonomyRefs)})
		check := v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M)
		check["technologyEntityId"] = "chosen-technology"
		check["parameters"] = pyx.L{}
		check["applicationBasis"] = "other_documented"
	}
	cases := []struct {
		name   string
		mutate func(v *fixture)
	}{
		{"whole-cycle", func(v *fixture) {}},
		{"per-application", func(v *fixture) {
			v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M)["applicationBasis"] = "per_application"
		}},
		{"known-number-only", func(v *fixture) { v.reviews = nil }},
		{"unknown-meaning", func(v *fixture) {
			v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M)["applicationBasis"] = "unknown"
		}},
		{"work-area-is-not-material-basis", func(v *fixture) {
			v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M)["applicationBasis"] = "geometry"
		}},
		{"wrong-unit", func(v *fixture) {
			pyx.GetL(v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M), "parameters")[0].(pyx.M)["unit"] = "litre"
		}},
		{"wrong-value", func(v *fixture) {
			pyx.GetL(v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M), "parameters")[0].(pyx.M)["value"] = "0.5"
		}},
		{"limit-is-not-chosen-value", func(v *fixture) {
			v.entities[0]["valueRoles"] = pyx.M{"rate": "technical_limit"}
		}},
		{"wrong-object", func(v *fixture) {
			v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M)["objectId"] = "other"
		}},
		{"unread-source", func(v *fixture) { v.coverage[0].(pyx.M)["status"] = "unreadable" }},
		{"unchecked-web-finding", func(v *fixture) {
			v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M)["findingIds"] = pyx.L{"external"}
		}},
		{"control-number", func(v *fixture) { v.entities[0]["kind"] = "project_quantity" }},
		{"unbound-question", func(v *fixture) { v.questions[0].(pyx.M)["parameterBindings"] = pyx.L{} }},
		{"review-conflict", func(v *fixture) {
			other := pyx.DeepCopyM(v.reviews[0]["questionChecks"].(pyx.L)[0].(pyx.M))
			other["verdict"] = "needs_review"
			v.reviews = append(v.reviews, pyx.M{"questionChecks": pyx.L{other}, "findingChecks": pyx.L{}})
		}},
		{"legal", func(v *fixture) {
			q := v.questions[0].(pyx.M)
			q["issueClass"] = "legal_status"
			q["effect"] = "information"
			q["parameterBindings"] = pyx.L{}
		}},
		{"project-selected-technology", technology},
		{"web-compatibility-only", func(v *fixture) {
			technology(v)
			v.entities = v.entities[:len(v.entities)-1]
		}},
		{"wrong-technology-object", func(v *fixture) {
			technology(v)
			v.entities[len(v.entities)-1]["note"] = "objectId=other"
		}},
		{"unread-technology-source", func(v *fixture) {
			technology(v)
			v.entities[len(v.entities)-1]["sourceRefs"] = pyx.L{pyx.M{"fileId": "absent", "page": int64(1), "region": nil}}
		}},
	}
	positive := map[string]bool{"whole-cycle": true, "per-application": true, "project-selected-technology": true}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, e, r, c := autonomyBase()
			f := &fixture{q, e, r, c}
			tc.mutate(f)
			expected := three.ResolutionReview(toMListT(f.questions), f.entities, f.reviews, f.coverage, nil)
			if (len(pyx.GetL(expected, "resolutions")) > 0) != positive[tc.name] {
				t.Fatalf("resolutions=%v", pyx.GetL(expected, "resolutions"))
			}
		})
	}
	// known_parameter: issueClass отключает эвристику; исторический вопрос — нет.
	q, e, r, c := autonomyBase()
	_ = r
	_ = c
	if three.KnownParameter(q[0].(pyx.M), e) {
		t.Fatal("issueClass question must not be a known parameter")
	}
	historical := pyx.DeepCopyM(q[0].(pyx.M))
	delete(historical, "issueClass")
	if !three.KnownParameter(historical, e) {
		t.Fatal("historical question must be a known parameter")
	}
	// reconcile с autonomy-разрешением.
	f := &fixture{q, e, r, c}
	expected := three.ResolutionReview(toMListT(f.questions), f.entities, f.reviews, f.coverage, nil)
	report := three.ReconcileQuestions(toMListT(f.questions), f.entities, nil, nil, true, f.coverage, nil, expected)
	decisions := pyx.GetL(report, "decisions")
	if len(decisions) != 1 || pyx.GetS(decisions[0].(pyx.M), "status") != "found_in_project" {
		t.Fatalf("decisions=%v", decisions)
	}
}

func toMListT(l pyx.L) []pyx.M {
	out := []pyx.M{}
	for _, v := range l {
		if m, ok := v.(pyx.M); ok {
			out = append(out, m)
		}
	}
	return out
}

func TestAutonomyVersionedSchemaAndTamper(t *testing.T) {
	if three.AutonomyEnabled(pyx.M{}) {
		t.Fatal("off by default")
	}
	if !three.AutonomyEnabled(pyx.M{"oknAutonomyPolicy": pyx.DeepCopy(three.AutonomyPolicy)}) {
		t.Fatal("must be on")
	}
	func() {
		defer func() {
			r := recover()
			if rb, ok := r.(*contracts.RuleBlock); !ok || rb.Code != "okn_autonomy_policy_invalid" {
				t.Fatalf("panic=%v", r)
			}
		}()
		bad := pyx.DeepCopyM(three.AutonomyPolicy)
		bad["bundleSha256"] = "bad"
		three.AutonomyEnabled(pyx.M{"oknAutonomyPolicy": bad})
	}()
	manifest := pyx.M{"oknAutonomyPolicy": pyx.DeepCopy(three.AutonomyPolicy)}
	for _, role := range []string{"reader", "composer", "reviewer"} {
		original := three.ProviderSchema(role, pyx.M{})
		extended := three.ProviderSchema(role, manifest)
		if canonjson.MustCanonical(original) == canonjson.MustCanonical(extended) {
			t.Fatalf("%s schema must differ with autonomy", role)
		}
		if canonjson.MustCanonical(three.ProviderSchema(role, pyx.M{})) != canonjson.MustCanonical(original) {
			t.Fatal("provider schema unstable")
		}
	}
	topics := pyx.GetM(pyx.GetM(pyx.GetM(pyx.GetM(three.ProviderSchema("composer", manifest), "$defs"), "referencePlan"), "properties"), "topic")
	if !containsStrT(pyx.ToStrList(pyx.Get(topics, "enum")), "technical_parameter") ||
		!containsStrT(pyx.ToStrList(pyx.Get(topics, "enum")), "requirement") {
		t.Fatalf("topics=%v", pyx.Get(topics, "enum"))
	}
}

func TestAutonomyExecutionRetainsQuestion(t *testing.T) {
	for _, verified := range []bool{false, true} {
		t.Run(map[bool]string{false: "unverified", true: "verified"}[verified], func(t *testing.T) {
			prepared, blobs, size := prepareFixtureData(t)
			prepared["inputSha256"] = digestOf2(prepared)
			m := threeManifest(t, prepared, size)
			m["oknAutonomyPolicy"] = pyx.DeepCopy(three.AutonomyPolicy)
			q := newMemoryQueue(prepared, blobs)
			var requests []pyx.M
			transport := syntheticTransport(t, &requests, func(packet, wire pyx.M) {
				out := pyx.GetM(wire, "outputs")
				switch pyx.GetS(packet, "role") {
				case "reader":
					out["measurementPlans"] = pyx.L{}
					q := autonomyQuestion()
					q["id"] = "height-meaning"
					q["objectId"] = "surface"
					q["rowIds"] = pyx.L{}
					q["issueClass"] = "parameter"
					q["parameterBindings"] = pyx.L{pyx.M{"entityId": "surface", "field": "height"}}
					q["checkedSourceRefs"] = pyx.L{pyx.GetL(packet, "scopePages")[0]}
					out["unknowns"] = pyx.L{q}
				case "reviewer":
					out["measurementChecks"] = pyx.L{}
					out["questionChecks"] = pyx.L{}
					if verified {
						for _, qAny := range pyx.GetL(pyx.GetM(packet, "data"), "questionsForResolution") {
							qm := qAny.(pyx.M)
							var e pyx.M
							for _, eAny := range pyx.GetL(pyx.GetM(packet, "data"), "entities") {
								if pyx.GetS(eAny.(pyx.M), "id") == pyx.GetS(qm, "objectId") {
									e = eAny.(pyx.M)
								}
							}
							if e == nil {
								continue
							}
							out["questionChecks"] = append(pyx.GetL(out, "questionChecks"), pyx.M{
								"questionId": pyx.Get(qm, "id"), "verdict": "resolved", "objectId": pyx.Get(qm, "objectId"),
								"applicationBasis": "geometry",
								"parameters": pyx.L{pyx.M{"entityId": pyx.Get(e, "id"), "field": "height",
									"value": pyx.Get(pyx.GetM(e, "values"), "height"), "unit": pyx.Get(e, "unit")}},
								"sourceRefs": pyx.Get(e, "sourceRefs"), "findingIds": pyx.L{},
								"technologyEntityId": nil, "reason": "Checked actual geometric height, not a limit."})
						}
					}
				}
			})
			job := pyx.M{"id": "job"}
			outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
			result := pyx.GetM(outcome, "result")
			if len(requests) != 3 {
				t.Fatalf("requests=%d", len(requests))
			}
			wantIssue := "three_agent_partial_result"
			if verified {
				wantIssue = ""
			}
			if pyx.GetS(outcome, "issue") != wantIssue {
				t.Fatalf("issue=%v want %v diagnostic=%v", pyx.GetS(outcome, "issue"), wantIssue, pyx.Get(outcome, "diagnostic"))
			}
			row := pyx.GetL(result, "rows")[0].(pyx.M)
			if (pyx.Get(row, "quantity") != nil) != verified {
				t.Fatalf("quantity=%v verified=%v", pyx.Get(row, "quantity"), verified)
			}
			resolutions := pyx.GetL(pyx.GetM(result, "autonomyReview"), "resolutions")
			if (len(resolutions) > 0) != verified {
				t.Fatalf("resolutions=%v", resolutions)
			}
			if canonjson.MustCanonical(pyx.Get(result, "sourceFacts")) != canonjson.MustCanonical(pyx.Get(result, "effectiveFacts")) {
				t.Fatal("sourceFacts changed")
			}
		})
	}
}
