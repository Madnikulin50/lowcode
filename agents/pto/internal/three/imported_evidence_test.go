// Порты test_three_agent_recovery import-тестов: импорт сохранённого чтения
// без нового reader-вызова и без фабрикации платных записей.
package three_test

import (
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
)

// importedFixture — порт imported_fixture(): synthetic evidence из прогона,
// роли сброшены.
func importedFixture(t *testing.T) (pyx.M, pyx.M, *memoryQueue, pyx.M, three.Transport, *[]pyx.M, pyx.M) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, nil)
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("parent status=%v", pyx.GetS(outcome, "status"))
	}
	result := pyx.GetM(outcome, "result")
	contract := three.LoadContract()
	bundle := pyx.M{"version": three.ImportBundleVersion, "status": "imported_preliminary",
		"sourceJobId": "saved-legacy", "sourceManifestSha256": canonjson.MustSha256("source-manifest"),
		"sourceEngineeringInputsSha256": three.EngineeringInputsSha256(m),
		"sourceMethodology":             pyx.DeepCopy(pyx.Get(m, "methodology")),
		"targetContractVersion":         pyx.Get(contract, "version"),
		"targetContractSha256":          canonjson.MustSha256(contract),
		"preparationSha256":             canonjson.MustSha256(prepared),
		"preparationInputSha256":        pyx.Get(prepared, "inputSha256"),
		"files":                         pyx.DeepCopy(pyx.Get(prepared, "coverage")),
		"readerContext": pyx.M{"documents": pyx.Get(pyx.GetM(result, "projectBrief"), "documents"),
			"assignmentFacts": pyx.Get(pyx.GetM(result, "projectBrief"), "assignmentFacts"),
			"entities":        pyx.Get(result, "sourceFacts"),
			"constraints":     pyx.Get(result, "constraints"), "pdComments": pyx.Get(result, "pdComments"),
			"legacyUnknowns": pyx.L{},
			"projectBrief":   pyx.M{"facts": pyx.L{pyx.M{"statement": "Saved shared requirement"}}},
			"legacyInputDocuments": pyx.L{pyx.M{"id": "legacy-requirement",
				"fileId": pyx.Get(pyx.GetL(m, "files")[0].(pyx.M), "id")}}},
		"sourceStageHashes": pyx.M{"extractor-a": canonjson.MustSha256(pyx.Get(result, "sourceFacts"))},
		"sourceCalls":       pyx.L{},
		"priorResult": pyx.M{"originalStatus": "blocked_draft",
			"rows": pyx.L{pyx.M{"id": "old", "quantity": nil}}, "newReviewGranted": false}}
	pageIndex := pyx.L{}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm := p.(pyx.M)
		pageIndex = append(pageIndex, pyx.M{"id": pyx.Get(pm, "id"), "fileId": pyx.Get(pm, "fileId"),
			"documentId": pyx.Get(pm, "documentId"), "page": pyx.Get(pm, "page"),
			"pagePdfSha256": pyx.Get(pm, "pagePdfSha256")})
	}
	bundle["sourcePageIndex"] = pageIndex
	bundle["bundleSha256"] = canonjson.MustSha256(bundle)
	q.records = map[string]pyx.M{}
	q.artifacts = map[string]pyx.M{}
	q.outcome = nil
	requests = requests[:0]
	return m, prepared, q, job, transport, &requests, bundle
}

func TestImportSkipsReadingAndStopsAtMissingComposer(t *testing.T) {
	m, prepared, q, job, _, requests, bundle := importedFixture(t)
	before := canonjson.MustCanonical(bundle)
	_ = requests
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{ReplayOnly: true, ImportedEvidence: bundle})
	if pyx.GetS(outcome, "issue") != "three_agent_saved_work_missing" {
		t.Fatalf("issue=%v diagnostic=%v", pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"))
	}
	if pyx.GetS(pyx.GetM(outcome, "diagnostic"), "role") != "composer" {
		t.Fatalf("diagnostic=%v", pyx.Get(outcome, "diagnostic"))
	}
	result := pyx.GetM(outcome, "result")
	if canonjson.MustCanonical(pyx.Get(result, "sourceFacts")) != canonjson.MustCanonical(pyx.Get(pyx.GetM(bundle, "readerContext"), "entities")) {
		t.Fatal("sourceFacts mismatch")
	}
	if canonjson.MustCanonical(pyx.Get(result, "importedPriorResult")) != canonjson.MustCanonical(pyx.Get(bundle, "priorResult")) {
		t.Fatal("importedPriorResult mismatch")
	}
	if canonjson.MustCanonical(pyx.Get(result, "importedProjectBrief")) != canonjson.MustCanonical(pyx.Get(pyx.GetM(bundle, "readerContext"), "projectBrief")) {
		t.Fatal("importedProjectBrief mismatch")
	}
	if canonjson.MustCanonical(pyx.Get(result, "importedInputDocuments")) != canonjson.MustCanonical(pyx.Get(pyx.GetM(bundle, "readerContext"), "legacyInputDocuments")) {
		t.Fatal("importedInputDocuments mismatch")
	}
	if pyx.GetB(pyx.GetM(result, "importedEvidence"), "newReaderCallRecorded") {
		t.Fatal("newReaderCallRecorded must be false")
	}
	if len(q.records) != 0 || len(*requests) != 0 {
		t.Fatalf("records=%v requests=%v", q.records, *requests)
	}
	if canonjson.MustCanonical(bundle) != before {
		t.Fatal("bundle mutated")
	}
}

func TestImportPreservesLegacyQuestions(t *testing.T) {
	m, prepared, q, job, _, requests, bundle := importedFixture(t)
	question := pyx.M{"missingItem": "Высота", "reason": "Не указана", "checkedSourceRefs": pyx.L{}}
	pyx.GetM(bundle, "readerContext")["legacyUnknowns"] = pyx.L{question}
	bundle["sourceEngineeringInputsSha256"] = three.EngineeringInputsSha256(m)
	delete(bundle, "bundleSha256")
	bundle["bundleSha256"] = canonjson.MustSha256(bundle)
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{ReplayOnly: true, ImportedEvidence: bundle})
	if pyx.GetS(outcome, "issue") != "three_agent_saved_work_missing" {
		t.Fatalf("issue=%v", pyx.GetS(outcome, "issue"))
	}
	result := pyx.GetM(outcome, "result")
	legacy := pyx.GetL(result, "legacyUnknowns")
	if len(legacy) != 1 || pyx.GetS(legacy[0].(pyx.M), "missingItem") != "Высота" {
		t.Fatalf("legacyUnknowns=%v", legacy)
	}
	if canonjson.MustCanonical(pyx.Get(result, "sourceFacts")) != canonjson.MustCanonical(pyx.Get(pyx.GetM(bundle, "readerContext"), "entities")) {
		t.Fatal("sourceFacts mismatch")
	}
	if len(*requests) != 0 || len(q.records) != 0 {
		t.Fatalf("records=%v requests=%v", q.records, *requests)
	}
}

func TestImportFeedsComposerWithoutFabricatedReader(t *testing.T) {
	m, prepared, q, job, transport, requests, bundle := importedFixture(t)
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport, ImportedEvidence: bundle})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v diagnostic=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"))
	}
	// Только composer + reviewer — reader не вызывался.
	roles := map[string]int{}
	for _, r := range *requests {
		roles[pyx.GetS(r, "role")]++
	}
	if roles["reader"] != 0 || roles["composer"] != 1 || roles["reviewer"] != 1 {
		t.Fatalf("roles=%v", roles)
	}
	result := pyx.GetM(outcome, "result")
	if canonjson.MustCanonical(pyx.Get(result, "sourceFacts")) != canonjson.MustCanonical(pyx.Get(pyx.GetM(bundle, "readerContext"), "entities")) {
		t.Fatal("sourceFacts mismatch")
	}
	if pyx.GetB(pyx.GetM(result, "importedEvidence"), "newReaderCallRecorded") {
		t.Fatal("newReaderCallRecorded must be false")
	}
}
