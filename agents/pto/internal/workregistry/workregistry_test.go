// Порты tests/test_work_registry.py: extract/audit/seed/prepared_registry.
package workregistry

import (
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func sourceFixture() pyx.M {
	page := pyx.M{"id": "p", "fileId": "f", "page": int64(1), "documentPage": int64(1),
		"originalSha256": strings.Repeat("a", 64), "pagePdfSha256": strings.Repeat("b", 64),
		"nativeTables": pyx.L{pyx.M{"cells": pyx.L{
			pyx.L{"№", "Наименование работ", "Ед.", "Количество"},
			pyx.L{"1", "Очистка поверхности", "м²", "917.25"},
			pyx.L{"2", "Укрепление поверхности", "м²", "917.25"}}}}}
	return pyx.M{"pages": pyx.L{page}}
}

func mustBlockW(t *testing.T, code string, fn func()) {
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

func TestSourceListExcludesQuantitiesAndIsStable(t *testing.T) {
	p := sourceFixture()
	r := Extract(p)
	if len(pyx.GetL(r, "entries")) != 2 {
		t.Fatalf("entries=%v", pyx.GetL(r, "entries"))
	}
	if strings.Contains(canonjson.MustCanonical(r), "917.25") {
		t.Fatal("quantities must not be imported")
	}
	if canonjson.MustCanonical(r) != canonjson.MustCanonical(Extract(pyx.DeepCopyM(p))) {
		t.Fatal("extract not deterministic")
	}
	state := pyx.M{"entities": pyx.L{}}
	Seed(state, r)
	Seed(state, r)
	if len(pyx.GetL(state, "entities")) != 2 {
		t.Fatalf("entities=%v", pyx.GetL(state, "entities"))
	}
	for _, e := range pyx.GetL(state, "entities") {
		if len(pyx.GetM(e.(pyx.M), "values")) != 0 {
			t.Fatal("seed entities must have empty values")
		}
	}
}

func TestNamesMaterialsAndEqualNumbersDoNotCloseWork(t *testing.T) {
	r := Extract(sourceFixture())
	rows := pyx.L{pyx.M{"id": "similar", "name": pyx.Get(pyx.GetL(r, "entries")[0].(pyx.M), "name"),
		"entityIds": pyx.L{}, "quantity": "917.25"}}
	report := Audit(r, pyx.M{}, pyx.M{"rows": rows,
		"materials": pyx.L{pyx.M{"id": "mat", "entityIds": pyx.L{
			pyx.Get(pyx.GetL(r, "entries")[0].(pyx.M), "id"), pyx.Get(pyx.GetL(r, "entries")[1].(pyx.M), "id")}}}}, true)
	if pyx.Num(pyx.Get(report, "missingOperations")) != 2 {
		t.Fatalf("missing=%v", pyx.Get(report, "missingOperations"))
	}
	for _, p := range pyx.GetL(report, "recoveredRows") {
		pm := p.(pyx.M)
		if pyx.Get(pm, "quantity") != nil || len(pyx.GetL(pm, "pendingQuestionIds")) != 0 {
			t.Fatalf("recovered=%v", pm)
		}
	}
	if pyx.GetB(report, "blocksContinuation") {
		t.Fatal("must not block continuation")
	}
}

func TestExplicitSplitAndDuplicatePreserveAllSources(t *testing.T) {
	r := Extract(sourceFixture())
	pyx.GetL(pyx.GetL(r, "entries")[1].(pyx.M), "sourceRefs")[0].(pyx.M)["page"] = int64(2)
	ids := []string{pyx.GetS(pyx.GetL(r, "entries")[0].(pyx.M), "id"), pyx.GetS(pyx.GetL(r, "entries")[1].(pyx.M), "id")}
	rows := pyx.L{pyx.M{"id": "zone-a", "entityIds": pyx.L{ids[0], ids[1]}}, pyx.M{"id": "zone-b", "entityIds": pyx.L{ids[0]}}}
	a := Audit(r, pyx.M{}, pyx.M{"rows": rows}, true)
	if !pyx.GetB(a, "complete") {
		t.Fatalf("report=%v", a)
	}
	check0 := pyx.GetL(a, "checks")[0].(pyx.M)
	if got := pyx.ToStrList(pyx.Get(check0, "rowIds")); len(got) != 2 || got[0] != "zone-a" || got[1] != "zone-b" {
		t.Fatalf("rowIds=%v", got)
	}
	if pyx.Num(pyx.Get(pyx.GetL(pyx.GetL(a, "checks")[1].(pyx.M), "sourceRefs")[0].(pyx.M), "page")) != 2 {
		t.Fatal("sourceRefs page changed")
	}
}

func TestSecondOperationCannotDisappear(t *testing.T) {
	r := Extract(pyx.M{"pages": pyx.L{}})
	e := pyx.M{"id": "surface", "kind": "technology", "name": "Обработка поверхности", "unit": "м²",
		"values": pyx.M{}, "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": nil}},
		"note": "objectId=wall; operationKeys=surface.clean,surface.consolidate."}
	rows := pyx.L{pyx.M{"id": "clean", "operationKey": "surface.clean", "objectId": "wall", "entityIds": pyx.L{"surface"}}}
	a := Audit(r, pyx.M{"entities": pyx.L{e}}, pyx.M{"rows": rows}, true)
	if pyx.Num(pyx.Get(a, "coveredOperations")) != 1 || pyx.Num(pyx.Get(a, "missingOperations")) != 1 {
		t.Fatalf("covered=%v missing=%v", pyx.Get(a, "coveredOperations"), pyx.Get(a, "missingOperations"))
	}
	if pyx.GetS(pyx.GetL(a, "recoveredRows")[0].(pyx.M), "operationKey") != "surface.consolidate" {
		t.Fatalf("recovered=%v", pyx.GetL(a, "recoveredRows"))
	}
}

func TestExclusionNeedsReasonSourceAndExclusiveDisposition(t *testing.T) {
	r := Extract(sourceFixture())
	e := pyx.GetL(r, "entries")[0].(pyx.M)
	q := pyx.M{"objectId": pyx.Get(e, "id"), "decisionKey": "registry.exclude:" + pyx.GetS(e, "id"),
		"kind": "technical", "effect": "information", "cause": "source_excluded",
		"reason": "Другой этап проекта согласно исходному перечню", "checkedSourceRefs": pyx.Get(e, "sourceRefs"),
		"rowIds": pyx.L{}}
	if got := pyx.GetS(pyx.GetL(Audit(r, pyx.M{}, pyx.M{"unknowns": pyx.L{q}}, true), "checks")[0].(pyx.M), "status"); got != "excluded" {
		t.Fatalf("status=%s", got)
	}
	bad := pyx.DeepCopyM(q)
	bad["reason"] = ""
	if got := pyx.GetS(pyx.GetL(Audit(r, pyx.M{}, pyx.M{"unknowns": pyx.L{bad}}, true), "checks")[0].(pyx.M), "status"); got != "missing" {
		t.Fatalf("status=%s", got)
	}
	if got := pyx.GetS(pyx.GetL(Audit(r, pyx.M{}, pyx.M{"unknowns": pyx.L{q},
		"rows": pyx.L{pyx.M{"id": "r", "entityIds": pyx.L{pyx.Get(e, "id")}}}}, true), "checks")[0].(pyx.M), "status"); got != "conflict" {
		t.Fatalf("status=%s", got)
	}
}

func TestPartialCompositionPreservesPosition(t *testing.T) {
	a := Audit(Extract(sourceFixture()), pyx.M{}, pyx.M{}, false)
	if pyx.Num(pyx.Get(a, "missingOperations")) != 0 || len(pyx.GetL(a, "recoveredRows")) != 2 {
		t.Fatalf("report=%v", a)
	}
	for _, c := range pyx.GetL(a, "checks") {
		if pyx.GetS(c.(pyx.M), "status") != "awaiting_composition" {
			t.Fatalf("checks=%v", pyx.GetL(a, "checks"))
		}
	}
}

func TestPreparationCannotReuseMissingOrCorruptRegistry(t *testing.T) {
	p := sourceFixture()
	if PreparedRegistry(pyx.M{}, p) != nil {
		t.Fatal("must be nil without policy")
	}
	mustBlockW(t, "work_registry_preparation_mismatch", func() {
		PreparedRegistry(pyx.M{"workRegistryPolicy": pyx.DeepCopy(Policy)}, p)
	})
	p["workRegistry"] = Extract(p)
	if canonjson.MustCanonical(PreparedRegistry(pyx.M{"workRegistryPolicy": pyx.DeepCopy(Policy)}, p)) != canonjson.MustCanonical(pyx.Get(p, "workRegistry")) {
		t.Fatal("registry mismatch")
	}
	cells := pyx.GetL(pyx.GetL(pyx.GetL(p, "pages")[0].(pyx.M), "nativeTables")[0].(pyx.M), "cells")
	cells[2].(pyx.L)[1] = "Другая работа"
	mustBlockW(t, "work_registry_preparation_mismatch", func() {
		PreparedRegistry(pyx.M{"workRegistryPolicy": pyx.DeepCopy(Policy)}, p)
	})
}

func TestUnparsedWorkTableCannotClaimCompleteness(t *testing.T) {
	p := sourceFixture()
	page := pyx.GetL(p, "pages")[0].(pyx.M)
	page["nativeTables"] = pyx.L{}
	page["nativeText"] = "Ведомость ремонтных работ"
	a := Audit(Extract(p), pyx.M{}, pyx.M{}, true)
	if pyx.GetB(a, "complete") {
		t.Fatal("must not be complete")
	}
	cov := pyx.GetL(Extract(p), "coverage")
	if pyx.GetS(cov[0].(pyx.M), "tableStatus") != "needs_reader_mapping" {
		t.Fatalf("coverage=%v", cov)
	}
}
