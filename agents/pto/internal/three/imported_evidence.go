// Порт paid_migration.imported_reader_state: привязка проверенного legacy
// чтения к неизменному входу, никогда не новое чтение. Старые вопросы и строки
// остаются отдельными от типизированных решений трёх ролей.
package three

import (
	"github.com/madnikulin50/lowcode/agents/pto/assets"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// ImportBundleVersion — порт paid_migration.VERSION.
const ImportBundleVersion = "INZH-PAID-MIGRATION-2026.10-29.1"

func importRequire(condition bool, code string) {
	if !condition {
		panic(rb(code))
	}
}

// EngineeringInputsSha256 — порт engineering_inputs_sha256().
func EngineeringInputsSha256(manifest pyx.M) string {
	rest := pyx.M{}
	for k, v := range manifest {
		if k != "jobId" && k != "resume" && k != "threeAgentPolicy" && k != "cabinetProtocol" {
			rest[k] = v
		}
	}
	return Digest(rest)
}

// ruleRebuildAudit — порт _rule_rebuild_audit().
func ruleRebuildAudit() pyx.M {
	raw, err := assets.FS.ReadFile("methodology/rule-rebuild-audit.json")
	if err != nil {
		panic(rb("import_rule_audit_changed"))
	}
	value, err := canonjson.ParseCanonical(raw)
	if err != nil {
		panic(rb("import_rule_audit_changed"))
	}
	audit, ok := value.(pyx.M)
	if !ok {
		panic(rb("import_rule_audit_changed"))
	}
	rest := pyx.M{}
	for k, v := range audit {
		if k != "sha256" {
			rest[k] = v
		}
	}
	importRequire(pyx.GetS(audit, "sha256") == Digest(rest), "import_rule_audit_changed")
	return audit
}

// methodologyTransfer — порт _methodology_transfer().
func methodologyTransfer(source, target pyx.M) pyx.M {
	if canonjson.MustCanonical(source) == canonjson.MustCanonical(target) {
		return nil
	}
	audit := ruleRebuildAudit()
	old := pyx.GetM(source, "ruleSet")
	pin := ThreeRolePin()
	importRequire(pyx.GetS(old, "version") == pyx.GetS(audit, "sourceRegistryVersion") &&
		pyx.GetS(old, "bundleSha256") == pyx.GetS(audit, "sourceRegistrySha256") &&
		canonjson.MustCanonical(pyx.Get(target, "ruleSet")) == canonjson.MustCanonical(pin), "import_methodology_changed")
	sourceRest := pyx.M{}
	for k, v := range source {
		if k != "ruleSet" {
			sourceRest[k] = v
		}
	}
	targetRest := pyx.M{}
	for k, v := range target {
		if k != "ruleSet" {
			targetRest[k] = v
		}
	}
	importRequire(canonjson.MustCanonical(sourceRest) == canonjson.MustCanonical(targetRest), "import_methodology_changed")
	return pyx.M{"auditSha256": pyx.Get(audit, "sha256"), "sourceVersion": pyx.Get(old, "version"),
		"targetVersion": pyx.Get(pin, "version"), "newEngineeringReviewGranted": false}
}

// ImportedReaderState — порт imported_reader_state().
func ImportedReaderState(bundle pyx.M, manifest pyx.M, prepared pyx.M) (pyx.M, pyx.M) {
	contract := LoadContract()
	rest := pyx.M{}
	for k, v := range bundle {
		if k != "bundleSha256" {
			rest[k] = v
		}
	}
	importRequire(pyx.GetS(bundle, "bundleSha256") == Digest(rest), "import_bundle_hash_mismatch")
	importRequire(pyx.GetS(bundle, "version") == ImportBundleVersion &&
		pyx.GetS(bundle, "status") == "imported_preliminary", "import_bundle_version_unsupported")
	importRequire(pyx.GetS(bundle, "targetContractVersion") == pyx.GetS(contract, "version") &&
		pyx.GetS(bundle, "targetContractSha256") == Digest(contract), "import_target_contract_changed")
	transfer := methodologyTransfer(pyx.GetM(bundle, "sourceMethodology"), pyx.GetM(manifest, "methodology"))
	unchanged := pyx.DeepCopyM(manifest)
	unchanged["methodology"] = pyx.Get(bundle, "sourceMethodology")
	importRequire(pyx.GetS(bundle, "sourceEngineeringInputsSha256") == EngineeringInputsSha256(unchanged),
		"import_engineering_inputs_changed")
	preparedRest := pyx.M{}
	for k, v := range prepared {
		if k != "inputSha256" {
			preparedRest[k] = v
		}
	}
	// Python sha(prepared) — prepared без служебного inputSha256 не исключается;
	// хеш считается по всему prepared.
	importRequire(pyx.GetS(bundle, "preparationSha256") == Digest(prepared) &&
		pyx.GetS(bundle, "preparationInputSha256") == pyx.GetS(prepared, "inputSha256"), "import_preparation_changed")
	pageIndex := pyx.L{}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm := p.(pyx.M)
		pageIndex = append(pageIndex, pyx.M{"id": pyx.Get(pm, "id"), "fileId": pyx.Get(pm, "fileId"),
			"documentId": pyx.Get(pm, "documentId"), "page": pyx.Get(pm, "page"),
			"pagePdfSha256": pyx.Get(pm, "pagePdfSha256")})
	}
	importRequire(canonjson.MustCanonical(pyx.Get(bundle, "sourcePageIndex")) == canonjson.MustCanonical(pageIndex) &&
		canonjson.MustCanonical(pyx.Get(bundle, "files")) == canonjson.MustCanonical(pyx.Get(prepared, "coverage")),
		"import_original_pages_changed")
	source := pyx.GetM(bundle, "readerContext")
	state := pyx.M{}
	for _, key := range []string{"documents", "assignmentFacts", "entities", "constraints", "pdComments"} {
		state[key] = pyx.DeepCopy(pyx.Get(source, key))
	}
	state["unknowns"] = pyx.L{}
	state["legacyUnknowns"] = pyx.DeepCopy(pyx.Get(source, "legacyUnknowns"))
	state["projectBrief"] = pyx.DeepCopy(pyx.Get(source, "projectBrief"))
	state["inputDocuments"] = pyx.DeepCopy(pyx.Get(source, "legacyInputDocuments"))
	coverage := pyx.L{}
	for _, p := range pageIndex {
		pm := p.(pyx.M)
		coverage = append(coverage, pyx.M{"fileId": pyx.Get(pm, "fileId"), "page": pyx.Get(pm, "page"),
			"status": "imported",
			"reason": "Сохранённое чтение; новая итоговая инженерная проверка не выполнена."})
	}
	state["coverage"] = coverage
	receipt := pyx.M{"bundleSha256": pyx.Get(bundle, "bundleSha256"), "sourceJobId": pyx.Get(bundle, "sourceJobId"),
		"sourceManifestSha256":  pyx.Get(bundle, "sourceManifestSha256"),
		"sourceStageHashes":     pyx.DeepCopy(pyx.Get(bundle, "sourceStageHashes")),
		"sourceCalls":           pyx.DeepCopy(pyx.Get(bundle, "sourceCalls")),
		"newReaderCallRecorded": false, "engineeringReviewGranted": false, "modelCalls": int64(0)}
	if transfer != nil {
		receipt["methodologyMigration"] = transfer
	}
	return state, receipt
}
