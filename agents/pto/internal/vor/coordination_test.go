// Порт tests/test_work_coordination.py (unit-уровень): sections/ancillary,
// merge_aux, expand_scope, group_verified, schema/validate.
package vor

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func mustBlock(t *testing.T, code string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected RuleBlock %s, no panic", code)
		}
		b, ok := r.(*contracts.RuleBlock)
		if !ok || b.Code != code {
			t.Fatalf("panic=%v, want RuleBlock %s", r, code)
		}
	}()
	fn()
}

// coordPages — рабочие листы AR (стр. 1) и KR (стр. 2).
func coordPages() (pyx.M, pyx.M) {
	p1 := pyx.M{"fileId": "f", "page": int64(1), "region": nil}
	p2 := pyx.M{"fileId": "f", "page": int64(2), "region": nil}
	return p1, p2
}

func coordInventory(p1, p2 pyx.M, section1 string) pyx.M {
	return pyx.M{"pages": pyx.L{
		pyx.M{"fileId": "f", "page": int64(1), "versionStatus": "working", "readStatus": "read",
			"suitability": "full", "annotation": pyx.M{"section": section1}, "roles": pyx.L{"scope", "geometry"}},
		pyx.M{"fileId": "f", "page": int64(2), "versionStatus": "working", "readStatus": "read",
			"suitability": "full", "annotation": pyx.M{"section": "KR"}, "roles": pyx.L{"scope", "geometry"}},
	}}
}

func coordEntities(p1, p2 pyx.M) []pyx.M {
	return []pyx.M{
		{"id": "surface", "kind": "surface", "sourceRefs": pyx.L{p1}},
		{"id": "other-view", "kind": "surface", "sourceRefs": pyx.L{p2}},
	}
}

func coordRow(id, objectID, unit string, refs ...pyx.M) pyx.M {
	return pyx.M{"id": id, "objectId": objectID, "operationKey": "paint-same-surface",
		"unit": unit, "operationChoice": pyx.M{"id": "FACADE-PAINT"},
		"sourceRefs": pyx.L(refsToAny(refs)), "technologyBasis": pyx.L(refsToAny(refs)),
		"inputs": pyx.L{pyx.M{"variable": "length", "valueSource": "entity", "entityId": objectID, "field": "length"}}}
}

func refsToAny(refs []pyx.M) []any {
	out := []any{}
	for _, r := range refs {
		out = append(out, r)
	}
	return out
}

func coordGroup(id string, counted string, references []string, p1, p2 pyx.M) pyx.M {
	return pyx.M{"id": id, "canonicalEntityId": "surface",
		"entityIds": pyx.L{"surface", "other-view"}, "surfaceKey": "front",
		"surfaceEntityIds": pyx.L{"surface", "other-view"}, "operationKey": "paint-same-surface",
		"state": "new", "duration": "permanent", "ownerSection": "AR",
		"countedRowId": counted, "referenceRowIds": stringsToAny(references),
		"sourceRefs": pyx.L{p1, p2},
		"reason":     "Synthetic same surface and operation shown in two sections; AR owns the quantity."}
}

func stringsToAny(l []string) pyx.L {
	out := pyx.L{}
	for _, s := range l {
		out = append(out, s)
	}
	return out
}

// coordOutput — r0 (AR) учитывается, r1 (KR) — ссылка.
func coordOutput() (pyx.M, []pyx.M, pyx.M) {
	p1, p2 := coordPages()
	output := pyx.M{
		"rows": pyx.L{
			coordRow("r0", "surface", "m2", p1, p2),
			coordRow("r1", "surface", "m2", p1, p2),
		},
		"materials": pyx.L{},
		"sectionLinks": pyx.L{
			coordGroup("same-physical-work", "r0", []string{"r1"}, p1, p2),
		},
	}
	return output, coordEntities(p1, p2), coordInventory(p1, p2, "AR")
}

func coordReviews(pass bool) []pyx.M {
	verdict := "pass"
	if !pass {
		verdict = "needs_review"
	}
	p1, p2 := coordPages()
	return []pyx.M{{"sectionChecks": pyx.L{pyx.M{"id": "same-physical-work", "verdict": verdict,
		"checkedSourceRefs": pyx.L{p1, p2}, "reason": "Synthetic physical identity checked."}},
		"ancillaryReviews": pyx.L{pyx.M{"id": "no-scaffolds", "verdict": verdict,
			"checkedSourceRefs": pyx.L{p1}, "reason": "Synthetic applicability checked."}}}}
}

func TestSectionsSingleCount(t *testing.T) {
	output, entities, inventory := coordOutput()
	report := Sections(output, entities, coordReviews(true), inventory)
	groups := pyx.GetL(report, "groups")
	if len(groups) != 1 || pyx.GetS(groups[0].(pyx.M), "status") != "verified" {
		t.Fatalf("groups=%v", groups)
	}
	rows := pyx.GetL(report, "rows")
	roles := map[string]string{}
	for _, r := range rows {
		rm := r.(pyx.M)
		roles[pyx.GetS(rm, "rowId")] = pyx.GetS(rm, "role")
	}
	if roles["r0"] != "counted" || roles["r1"] != "reference" {
		t.Fatalf("roles=%v", roles)
	}
	if got := pyx.ToStrList(pyx.Get(report, "referenceRowIds")); len(got) != 1 || got[0] != "r1" {
		t.Fatalf("referenceRowIds=%v", got)
	}
	if pyx.Num(pyx.Get(report, "newModelCalls")) != 0 {
		t.Fatal("newModelCalls must be 0")
	}
	// group_verified: группа engineering evidence подтверждается связью.
	group := pyx.M{"rowIds": pyx.L{"r0", "r1"}, "entityIds": pyx.L{"surface", "other-view"}}
	if !GroupVerified(group, report, entities) {
		t.Fatal("group_verified must pass for verified coordination")
	}
	if GroupVerified(group, nil, entities) {
		t.Fatal("group_verified must fail without coordination")
	}
}

func TestSectionsUnreviewed(t *testing.T) {
	output, entities, inventory := coordOutput()
	report := Sections(output, entities, nil, inventory)
	g := pyx.GetL(report, "groups")[0].(pyx.M)
	if pyx.GetS(g, "status") != "needs_matching" {
		t.Fatalf("status=%v", pyx.GetS(g, "status"))
	}
	if !containsStrLocal(pyx.ToStrList(pyx.Get(g, "issues")), "independent_matching_pending") {
		t.Fatalf("issues=%v", pyx.Get(g, "issues"))
	}
	for _, r := range pyx.GetL(report, "rows") {
		rm := r.(pyx.M)
		if pyx.GetS(rm, "role") != "pending" {
			t.Fatalf("role=%v", pyx.GetS(rm, "role"))
		}
		if !containsStrLocal(pyx.ToStrList(pyx.Get(rm, "codes")), "cross_section_matching_pending") {
			t.Fatalf("codes=%v", pyx.Get(rm, "codes"))
		}
	}
	if got := pyx.ToStrList(pyx.Get(report, "referenceRowIds")); len(got) != 0 {
		t.Fatalf("referenceRowIds=%v", got)
	}
}

func TestSectionsDifferentUnits(t *testing.T) {
	output, entities, inventory := coordOutput()
	p1, p2 := coordPages()
	output["rows"] = pyx.L{coordRow("r0", "surface", "m2", p1, p2), coordRow("r1", "surface", "pcs", p1, p2)}
	report := Sections(output, entities, coordReviews(true), inventory)
	g := pyx.GetL(report, "groups")[0].(pyx.M)
	if !containsStrLocal(pyx.ToStrList(pyx.Get(g, "issues")), "operation_scope_mismatch") {
		t.Fatalf("issues=%v", pyx.Get(g, "issues"))
	}
}

func TestSectionsConflictingCounts(t *testing.T) {
	output, entities, inventory := coordOutput()
	p1, p2 := coordPages()
	second := coordGroup("duplicate-owner", "r1", nil, p1, p2)
	first := pyx.GetL(output, "sectionLinks")[0].(pyx.M)
	first["referenceRowIds"] = pyx.L{}
	output["sectionLinks"] = pyx.L{first, second}
	reviews := coordReviews(true)
	reviews[0]["sectionChecks"] = append(pyx.GetL(reviews[0], "sectionChecks"),
		pyx.M{"id": "duplicate-owner", "verdict": "pass", "checkedSourceRefs": pyx.L{p1, p2}, "reason": "ok"})
	report := Sections(output, entities, reviews, inventory)
	for _, gAny := range pyx.GetL(report, "groups") {
		g := gAny.(pyx.M)
		if !containsStrLocal(pyx.ToStrList(pyx.Get(g, "issues")), "duplicate_physical_scope") {
			t.Fatalf("group %v issues=%v", pyx.GetS(g, "id"), pyx.Get(g, "issues"))
		}
	}
}

func TestSectionsUnknownState(t *testing.T) {
	output, entities, inventory := coordOutput()
	g := pyx.GetL(output, "sectionLinks")[0].(pyx.M)
	g["state"] = "unknown"
	g["duration"] = "unknown"
	report := Sections(output, entities, coordReviews(true), inventory)
	issues := pyx.ToStrList(pyx.Get(pyx.GetL(report, "groups")[0].(pyx.M), "issues"))
	if !containsStrLocal(issues, "work_state_unverified") || !containsStrLocal(issues, "work_duration_unverified") {
		t.Fatalf("issues=%v", issues)
	}
}

func TestSectionsControlIsNotBasis(t *testing.T) {
	output, entities, _ := coordOutput()
	p1, p2 := coordPages()
	inventory := coordInventory(p1, p2, "quantities")
	report := Sections(output, entities, coordReviews(true), inventory)
	issues := pyx.ToStrList(pyx.Get(pyx.GetL(report, "groups")[0].(pyx.M), "issues"))
	if !containsStrLocal(issues, "project_basis_unverified") {
		t.Fatalf("issues=%v", issues)
	}
}

func TestSectionsEqualNumbersDistinctObjects(t *testing.T) {
	output, entities, inventory := coordOutput()
	p1, p2 := coordPages()
	output["sectionLinks"] = pyx.L{}
	output["rows"] = pyx.L{coordRow("r0", "surface", "m2", p1, p2), coordRow("r1", "other-view", "m2", p1, p2)}
	report := Sections(output, entities, coordReviews(true), inventory)
	for _, r := range pyx.GetL(report, "rows") {
		rm := r.(pyx.M)
		if pyx.GetS(rm, "role") != "undeclared" {
			t.Fatalf("role=%v", pyx.GetS(rm, "role"))
		}
	}
}

// ---- ancillary ----

func ancillaryCheck(decision string, rowIDs []string, p1 pyx.M) pyx.M {
	return pyx.M{"id": "no-scaffolds", "category": "scaffolding", "scope": "objects",
		"objectIds": pyx.L{"surface"}, "decision": decision, "rowIds": stringsToAny(rowIDs),
		"requirementIds": pyx.L{}, "assumptionIds": pyx.L{}, "sourceRefs": pyx.L{p1},
		"reason": "Synthetic instruction explicitly places this operation at accessible ground level.", "needed": ""}
}

func ancillaryFixture(decision string, rowIDs []string) (pyx.M, []pyx.M, pyx.M, []pyx.M, pyx.M) {
	output, entities, inventory := coordOutput()
	p1, _ := coordPages()
	output["ancillaryChecks"] = pyx.L{ancillaryCheck(decision, rowIDs, p1)}
	result := pyx.M{"rows": pyx.L{
		pyx.M{"id": "r0", "draftCalculation": pyx.M{"assumptionIds": pyx.L{}}},
		pyx.M{"id": "r1"},
	}}
	return output, entities, result, coordReviews(true), inventory
}

func ancillaryReport(t *testing.T, output pyx.M, entities []pyx.M, result pyx.M, reviews []pyx.M, inventory pyx.M) pyx.M {
	t.Helper()
	coordination := Sections(output, entities, reviews, inventory)
	return Ancillary(output, entities, result, reviews, inventory, coordination)
}

func TestAncillaryNoAutoWork(t *testing.T) {
	output, entities, result, reviews, inventory := ancillaryFixture("included", nil)
	report := ancillaryReport(t, output, entities, result, reviews, inventory)
	check := pyx.GetL(report, "checks")[0].(pyx.M)
	if !containsStrLocal(pyx.ToStrList(pyx.Get(check, "issues")), "work_row_missing") {
		t.Fatalf("issues=%v", pyx.Get(check, "issues"))
	}
	if pyx.Num(pyx.Get(report, "automaticWorkRowsAdded")) != 0 {
		t.Fatal("automaticWorkRowsAdded must be 0")
	}
	if len(pyx.GetL(report, "categories")) != 11 {
		t.Fatalf("categories=%d want 11", len(pyx.GetL(report, "categories")))
	}
}

func TestAncillaryAssignedWorkRetained(t *testing.T) {
	output, entities, result, reviews, inventory := ancillaryFixture("not_required", nil)
	p1, _ := coordPages()
	pyx.GetL(output, "ancillaryChecks")[0].(pyx.M)["requirementIds"] = pyx.L{"required"}
	result["workRegistry"] = pyx.M{"checks": pyx.L{pyx.M{"id": "required", "status": "missing"}}}
	report := ancillaryReport(t, output, entities, result, reviews, inventory)
	check := pyx.GetL(report, "checks")[0].(pyx.M)
	if !containsStrLocal(pyx.ToStrList(pyx.Get(check, "issues")), "assigned_work_cannot_be_discarded") {
		t.Fatalf("issues=%v", pyx.Get(check, "issues"))
	}
	_ = p1
}

func TestAncillaryAssumptions(t *testing.T) {
	// invented assumption — не применено.
	output, entities, result, reviews, inventory := ancillaryFixture("assumed", []string{"r0"})
	pyx.GetL(output, "ancillaryChecks")[0].(pyx.M)["assumptionIds"] = pyx.L{"invented"}
	report := ancillaryReport(t, output, entities, result, reviews, inventory)
	check := pyx.GetL(report, "checks")[0].(pyx.M)
	if !containsStrLocal(pyx.ToStrList(pyx.Get(check, "issues")), "assumption_not_applied") {
		t.Fatalf("issues=%v", pyx.Get(check, "issues"))
	}
	// реально применённое допущение — чисто.
	output, entities, result, reviews, inventory = ancillaryFixture("assumed", []string{"r0"})
	pyx.GetL(output, "ancillaryChecks")[0].(pyx.M)["assumptionIds"] = pyx.L{"a"}
	result["rows"] = pyx.L{pyx.M{"id": "r0", "draftCalculation": pyx.M{"assumptionIds": pyx.L{"a"}}}, pyx.M{"id": "r1"}}
	report = ancillaryReport(t, output, entities, result, reviews, inventory)
	check = pyx.GetL(report, "checks")[0].(pyx.M)
	if len(pyx.ToStrList(pyx.Get(check, "issues"))) != 0 {
		t.Fatalf("issues=%v", pyx.Get(check, "issues"))
	}
	if pyx.GetS(check, "status") != "assumed" {
		t.Fatalf("status=%v", pyx.GetS(check, "status"))
	}
}

func TestAncillaryIncludedWithWork(t *testing.T) {
	output, entities, result, reviews, inventory := ancillaryFixture("included", []string{"r0"})
	report := ancillaryReport(t, output, entities, result, reviews, inventory)
	check := pyx.GetL(report, "checks")[0].(pyx.M)
	if len(pyx.ToStrList(pyx.Get(check, "issues"))) != 0 {
		t.Fatalf("issues=%v", pyx.Get(check, "issues"))
	}
	if pyx.GetS(check, "status") != "included" {
		t.Fatalf("status=%v", pyx.GetS(check, "status"))
	}
	// ancillary_row_codes: подтверждённая работа не даёт кодов.
	codes := AncillaryRowCodes(report, Sections(output, entities, reviews, inventory))
	if len(codes) != 0 {
		t.Fatalf("codes=%v", codes)
	}
}

func TestAncillaryConflictingApplicability(t *testing.T) {
	output, entities, result, reviews, inventory := ancillaryFixture("not_required", nil)
	p1, p2 := coordPages()
	other := pyx.M{"id": "contradiction", "category": "scaffolding", "scope": "project",
		"objectIds": pyx.L{}, "decision": "included", "rowIds": pyx.L{"r0"},
		"requirementIds": pyx.L{}, "assumptionIds": pyx.L{}, "sourceRefs": pyx.L{p1, p2},
		"reason": "Synthetic contradictory inclusion.", "needed": ""}
	output["ancillaryChecks"] = append(pyx.GetL(output, "ancillaryChecks"), other)
	reviews[0]["ancillaryReviews"] = append(pyx.GetL(reviews[0], "ancillaryReviews"),
		pyx.M{"id": "contradiction", "verdict": "pass", "checkedSourceRefs": pyx.L{p1, p2}, "reason": "ok"})
	report := ancillaryReport(t, output, entities, result, reviews, inventory)
	for _, cAny := range pyx.GetL(report, "checks") {
		c := cAny.(pyx.M)
		if !containsStrLocal(pyx.ToStrList(pyx.Get(c, "issues")), "conflicting_applicability") {
			t.Fatalf("check %v issues=%v", pyx.GetS(c, "id"), pyx.Get(c, "issues"))
		}
	}
}

func TestAncillaryRowCodesPending(t *testing.T) {
	// needs_review applicability блокирует только её учитываемую строку.
	output, entities, result, reviews, inventory := ancillaryFixture("included", []string{"r0"})
	reviews[0]["ancillaryReviews"] = pyx.L{pyx.M{"id": "no-scaffolds", "verdict": "needs_review",
		"checkedSourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": nil}}, "reason": "pending"}}
	coordination := Sections(output, entities, reviews, inventory)
	report := Ancillary(output, entities, result, reviews, inventory, coordination)
	codes := AncillaryRowCodes(report, coordination)
	if !containsStrLocal(codes["r0"], "ancillary_applicability_pending") {
		t.Fatalf("codes=%v", codes)
	}
	if len(codes["r1"]) != 0 {
		t.Fatalf("codes r1=%v", codes["r1"])
	}
}

// ---- merge_aux / expand_scope ----

func TestExpandScopeCoordination(t *testing.T) {
	output, _, _ := coordOutput()
	got := ExpandScope(output, []string{"r1"})
	if !got["r0"] || !got["r1"] || len(got) != 2 {
		t.Fatalf("expand=%v", got)
	}
}

func TestMergeAuxSharedScopeGuard(t *testing.T) {
	output, _, _ := coordOutput()
	mustBlock(t, "coordination_shared_scope_changed", func() {
		MergeAux(pyx.DeepCopyM(output), pyx.M{"sectionLinks": pyx.L{}}, map[string]bool{"r1": true}, map[string]bool{"r1": true}, false)
	})
}

func TestMergeAuxAllowExisting(t *testing.T) {
	output, _, _ := coordOutput()
	base := pyx.DeepCopyM(output)
	pyx.GetL(base, "sectionLinks")[0].(pyx.M)["referenceRowIds"] = pyx.L{}
	fresh := pyx.M{"rows": pyx.L{pyx.DeepCopy(pyx.GetL(output, "rows")[1].(pyx.M))},
		"materials": pyx.L{}, "sectionLinks": pyx.DeepCopyL(pyx.GetL(output, "sectionLinks"))}
	merged := pyx.DeepCopyM(base)
	MergeAux(merged, fresh, map[string]bool{}, map[string]bool{"r1": true}, true)
	refs := pyx.ToStrList(pyx.Get(pyx.GetL(merged, "sectionLinks")[0].(pyx.M), "referenceRowIds"))
	if len(refs) != 1 || refs[0] != "r1" {
		t.Fatalf("referenceRowIds=%v", refs)
	}
	// Исходные inputs сохранённой строки не меняются.
	if canonjsonMust(pyx.Get(pyx.GetL(output, "rows")[0].(pyx.M), "inputs")) != canonjsonMust(pyx.Get(pyx.GetL(base, "rows")[0].(pyx.M), "inputs")) {
		t.Fatal("base row inputs changed")
	}
}

func TestMergeAuxDeltaScopeInvalid(t *testing.T) {
	output, _, _ := coordOutput()
	p1, p2 := coordPages()
	fresh := pyx.M{"sectionLinks": pyx.L{coordGroup("foreign", "rX", nil, p1, p2)}}
	mustBlock(t, "coordination_delta_scope_invalid", func() {
		MergeAux(pyx.DeepCopyM(output), fresh, map[string]bool{}, map[string]bool{"r1": true}, false)
	})
}

func canonjsonMust(v any) string {
	return canonjson.MustCanonical(v)
}

// ---- schema / validate ----

func TestCoordinationSchemaComposer(t *testing.T) {
	base := pyx.M{"$defs": pyx.M{
		"composerResponse": pyx.M{"properties": pyx.M{"outputs": pyx.M{"properties": pyx.M{}, "required": pyx.L{}}}},
		"reviewerResponse": pyx.M{"properties": pyx.M{"outputs": pyx.M{"properties": pyx.M{}, "required": pyx.L{}}}},
	}}
	out := CoordinationSchema(base, "composer", true, true)
	props := pyx.GetM(pyx.GetM(pyx.GetM(pyx.GetM(out, "$defs"), "composerResponse"), "properties"), "outputs")
	outputs := pyx.GetM(props, "properties")
	if pyx.GetM(outputs, "sectionLinks") == nil || pyx.GetM(outputs, "ancillaryChecks") == nil {
		t.Fatalf("outputs=%v", outputs)
	}
	required := pyx.ToStrList(pyx.Get(props, "required"))
	if !containsStrLocal(required, "sectionLinks") || !containsStrLocal(required, "ancillaryChecks") {
		t.Fatalf("required=%v", required)
	}
	// reviewer получает свои поля; читатель — без изменений.
	rev := CoordinationSchema(base, "reviewer", true, false)
	revProps := pyx.GetM(pyx.GetM(pyx.GetM(pyx.GetM(rev, "$defs"), "reviewerResponse"), "properties"), "outputs")
	if pyx.GetM(pyx.GetM(revProps, "properties"), "sectionChecks") == nil {
		t.Fatal("sectionChecks missing")
	}
	if pyx.GetM(pyx.GetM(revProps, "properties"), "ancillaryReviews") != nil {
		t.Fatal("ancillaryReviews must be absent without ancillary policy")
	}
	reader := CoordinationSchema(base, "reader", true, true)
	if canonjsonMust(reader) != canonjsonMust(base) {
		t.Fatal("reader schema must be unchanged")
	}
}

func TestValidateCoordinationReplyScope(t *testing.T) {
	p1, _ := coordPages()
	context := pyx.M{"originalPages": pyx.L{p1},
		"coordinationAuxiliary": pyx.M{"sectionLinks": pyx.L{pyx.M{"id": "g1"}}, "ancillaryChecks": pyx.L{}}}
	reply := pyx.M{"outputs": pyx.M{"sectionChecks": pyx.L{
		pyx.M{"id": "g1", "verdict": "pass", "checkedSourceRefs": pyx.L{p1}, "reason": "ok"}}}}
	ValidateCoordinationReply("reviewer", reply, context)
	// Неизвестный id.
	bad := pyx.M{"outputs": pyx.M{"sectionChecks": pyx.L{
		pyx.M{"id": "foreign", "verdict": "pass", "checkedSourceRefs": pyx.L{p1}, "reason": "ok"}}}}
	mustBlock(t, "coordination_review_scope_invalid", func() {
		ValidateCoordinationReply("reviewer", bad, context)
	})
	// Источники вне оригиналов.
	foreign := pyx.M{"outputs": pyx.M{"sectionChecks": pyx.L{
		pyx.M{"id": "g1", "verdict": "pass", "checkedSourceRefs": pyx.L{pyx.M{"fileId": "x", "page": int64(9)}}, "reason": "ok"}}}}
	mustBlock(t, "coordination_review_scope_invalid", func() {
		ValidateCoordinationReply("reviewer", foreign, context)
	})
	// Дубликат проверки.
	dup := pyx.M{"outputs": pyx.M{"sectionChecks": pyx.L{
		pyx.M{"id": "g1", "verdict": "pass", "checkedSourceRefs": pyx.L{p1}, "reason": "ok"},
		pyx.M{"id": "g1", "verdict": "pass", "checkedSourceRefs": pyx.L{p1}, "reason": "ok"}}}}
	mustBlock(t, "coordination_review_scope_invalid", func() {
		ValidateCoordinationReply("reviewer", dup, context)
	})
	// Не-reviewer роль — без проверок.
	ValidateCoordinationReply("composer", bad, context)
}

func TestCoordinationPoliciesInvalid(t *testing.T) {
	mustBlock(t, "sectionCoordinationPolicy_invalid", func() {
		CoordinationPolicies(pyx.M{"sectionCoordinationPolicy": pyx.M{"version": "wrong"}})
	})
	section, ancillary := CoordinationPolicies(pyx.M{})
	if section || ancillary {
		t.Fatal("policies must be off by default")
	}
	section, ancillary = CoordinationPolicies(pyx.M{"sectionCoordinationPolicy": SectionPolicy, "ancillaryReviewPolicy": AncillaryPolicy})
	if !section || !ancillary {
		t.Fatal("policies must be on")
	}
}
