package inventory

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

var ref = pyx.M{"fileId": "f", "page": int64(1), "region": nil}

func hasStr(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// sheet — порт tests/test_source_inventory.sheet.
func sheet(page int64, updates ...pyx.M) pyx.M {
	s := pyx.M{"fileId": "f", "page": page, "title": "Synthetic sheet", "section": "AR",
		"documentCode": "SYN-AR", "sheetNumber": pyx.Str(page), "stage": "P", "date": "2026-10-01",
		"revision": "1", "edition": "current", "roles": pyx.L{"scope", "geometry", "technology", "restrictions"},
		"sheetTypes": pyx.L{"measurement", "cartogram"}, "suitability": "full",
		"reason":     "Synthetic readable dimensions and legend",
		"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": page, "region": nil}}}
	for _, u := range updates {
		for k, v := range u {
			s[k] = v
		}
	}
	return s
}

// sample — порт tests/test_source_inventory.sample.
func sample() (pyx.L, pyx.L, pyx.L, pyx.L, pyx.L) {
	seed := pyx.L{}
	for _, p := range []int64{1, 2} {
		seed = append(seed, pyx.M{"fileId": "f", "page": p, "pagePdfSha256": repeat64(pyx.Str(p)), "documentId": "doc",
			"documentPage": p, "memberPath": "", "fileName": "synthetic.pdf", "textLayer": true,
			"ocrAvailable": false, "scaleCalibration": "not_established"})
	}
	coverage := pyx.L{}
	for _, p := range []int64{1, 2} {
		coverage = append(coverage, pyx.M{"fileId": "f", "page": p, "status": "read"})
	}
	return seed, pyx.L{sheet(1), sheet(2)}, pyx.L{}, pyx.L{}, coverage
}

func repeat64(s string) string {
	out := ""
	for len(out) < 64 {
		out += s
	}
	return out[:64]
}

func TestEditionConflictOnlyDependentRows(t *testing.T) {
	seed, sheets, reg, needs, cov := sample()
	sheets[1].(pyx.M)["sheetNumber"] = "1"
	sheets[1].(pyx.M)["revision"] = "2"
	report := Build(seed, sheets, reg, needs, cov)
	if len(pyx.GetL(report, "revisionConflicts")) != 1 {
		t.Fatalf("conflicts=%v", pyx.Get(report, "revisionConflicts"))
	}
	e := pyx.M{"id": "wall", "sourceRefs": pyx.L{ref}}
	r := pyx.M{"inputs": pyx.L{pyx.M{"valueSource": "entity", "entityId": "wall", "field": "length"}},
		"entityIds": pyx.L{"wall"}, "sourceRefs": pyx.L{ref}}
	got := RowIssues(r, []pyx.M{e}, report)
	if len(got) != 1 || got[0] != "source_inventory_revision_conflict" {
		t.Fatalf("rowIssues=%v", got)
	}
	got = RowIssues(pyx.M{"inputs": pyx.L{}, "sourceRefs": pyx.L{pyx.M{"fileId": "other", "page": int64(1)}}}, nil, report)
	if len(got) != 0 {
		t.Fatalf("unrelated row issues=%v", got)
	}
}

func TestSelectEditionWithoutMixing(t *testing.T) {
	seed, sheets, reg, needs, cov := sample()
	sheets[1].(pyx.M)["sheetNumber"] = "1"
	sheets[1].(pyx.M)["revision"] = "2"
	sheets[0].(pyx.M)["edition"] = "superseded"
	report := Build(seed, sheets, reg, needs, cov)
	if len(pyx.GetL(report, "revisionConflicts")) != 0 {
		t.Fatal("conflict expected none")
	}
	statuses := []string{}
	for _, p := range pyx.GetL(report, "pages") {
		statuses = append(statuses, pyx.GetS(p.(pyx.M), "versionStatus"))
	}
	if canonjson.MustCanonical(statuses) != canonjson.MustCanonical(pyx.L{"superseded", "working"}) {
		t.Fatalf("statuses=%v", statuses)
	}
}

func TestTextLayerDoesNotEstablishReadability(t *testing.T) {
	seed, sheets, reg, needs, cov := sample()
	sheets[0].(pyx.M)["suitability"] = "unreadable"
	report := Build(seed, sheets, reg, needs, cov)
	page := pyx.GetL(report, "pages")[0].(pyx.M)
	if !pyx.GetB(page, "textLayer") {
		t.Error("textLayer must stay true")
	}
	if pyx.GetS(page, "suitability") != "unreadable" {
		t.Errorf("suitability=%v", pyx.Get(page, "suitability"))
	}
	if pyx.GetB(report, "scaleMeasurementApproved") {
		t.Error("scaleMeasurementApproved must be false")
	}
}

func TestOnlyExplicitSectionRequirements(t *testing.T) {
	seed, sheets, reg, needs, cov := sample()
	if len(pyx.GetL(Build(seed, sheets, reg, needs, cov), "sectionRequirements")) != 0 {
		t.Fatal("requirements expected empty")
	}
	needs = pyx.L{pyx.M{"section": "KR", "reason": "Explicit structural intervention in assignment", "sourceRefs": pyx.L{ref}}}
	report := Build(seed, sheets, reg, needs, cov)
	reqs := pyx.GetL(report, "sectionRequirements")
	if len(reqs) != 1 || pyx.GetS(reqs[0].(pyx.M), "status") != "not_found" {
		t.Fatalf("requirements=%v", reqs)
	}
	if pyx.GetB(reqs[0].(pyx.M), "blocksWholeProject") {
		t.Error("blocksWholeProject must be false")
	}
}

func TestRegisterAndPartialCoverage(t *testing.T) {
	seed, sheets, reg, needs, cov := sample()
	reg = pyx.L{pyx.M{"section": "AR", "documentCode": "SYN-AR", "sheetNumber": "3", "title": "Missing sheet", "sourceRefs": pyx.L{ref}}}
	report := Build(seed, sheets, reg, needs, cov)
	listed := pyx.GetL(report, "listedSheets")
	if len(listed) != 1 || pyx.GetS(listed[0].(pyx.M), "status") != "not_found" {
		t.Fatalf("listed=%v", listed)
	}
	for _, s := range pyx.GetL(report, "arComposition") {
		if pyx.Get(s.(pyx.M), "mandatory") != false {
			t.Error("mandatory must be false")
		}
	}
	_, _, _, _, cov2 := sample()
	cov2 = cov2[:1]
	report2 := Build(seed, sheets, pyx.L{}, pyx.L{}, cov2)
	if pyx.GetB(report2, "readingComplete") {
		t.Error("partial reading must be incomplete")
	}
}

func TestControlOnlyAnnotation(t *testing.T) {
	seed, sheets, reg, needs, cov := sample()
	sheets[0].(pyx.M)["section"] = "quantities"
	sheets[0].(pyx.M)["roles"] = pyx.L{"comparison"}
	report := Build(seed, sheets, reg, needs, cov)
	pages := pyx.GetL(report, "pages")
	if pyx.GetS(pages[0].(pyx.M), "versionStatus") != "working" {
		t.Errorf("page0=%v", pyx.Get(pages[0].(pyx.M), "versionStatus"))
	}
	// Контрольные ведомости не измерения: строка с геометрией на такой странице блокируется.
	e := pyx.M{"id": "wall", "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": nil}}}
	r := pyx.M{"inputs": pyx.L{pyx.M{"valueSource": "entity", "entityId": "wall", "field": "length"}},
		"entityIds": pyx.L{"wall"}, "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": nil}}}
	got := RowIssues(r, []pyx.M{e}, report)
	if !hasStr(got, "source_inventory_control_as_measurement") {
		t.Fatalf("issues=%v", got)
	}
}

func TestValidateScopeAndDuplicates(t *testing.T) {
	reply := pyx.M{"outputs": pyx.M{"sheetInventory": pyx.L{sheet(1)},
		"sheetRegister": pyx.L{}, "sectionNeeds": pyx.L{}}}
	context := pyx.M{"scopePages": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": nil}}}
	Validate(reply, context) // не паникует
	// Страница вне scope → паника.
	bad := pyx.M{"outputs": pyx.M{"sheetInventory": pyx.L{sheet(3)},
		"sheetRegister": pyx.L{}, "sectionNeeds": pyx.L{}}}
	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Error("expected panic for coverage")
			}
		}()
		Validate(bad, context)
	}()
}

func TestEnforceBlocksRow(t *testing.T) {
	seed, sheets, reg, needs, cov := sample()
	sheets[1].(pyx.M)["sheetNumber"] = "1"
	sheets[1].(pyx.M)["revision"] = "2"
	report := Build(seed, sheets, reg, needs, cov)
	view := pyx.M{"rows": pyx.L{pyx.M{"id": "r1", "quantity": "10", "programCalculatedQuantity": "10",
		"status": "confirmed", "checks": pyx.L{}}}, "issues": pyx.L{}, "status": "calculated_draft"}
	original := pyx.M{"id": "r1", "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(2), "region": nil}}}
	Enforce(view, []pyx.M{original}, nil, report)
	row := pyx.GetL(view, "rows")[0].(pyx.M)
	if pyx.Get(row, "quantity") != nil {
		t.Error("quantity must be cleared")
	}
	if pyx.GetS(view, "status") != "blocked_draft" {
		t.Errorf("status=%v", pyx.Get(view, "status"))
	}
	found := false
	for _, c := range pyx.ToStrList(pyx.Get(row, "checks")) {
		if c == "source_inventory_revision_conflict" {
			found = true
		}
	}
	if !found {
		t.Errorf("checks=%v", pyx.Get(row, "checks"))
	}
}


