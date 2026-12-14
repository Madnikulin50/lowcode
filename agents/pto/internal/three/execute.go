// Порт three_agent_pipeline.execute (базовый путь) и execution_runner.
package three

import (
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/madnikulin50/lowcode/agents/pto/internal/assumptions"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/geometry"
	"github.com/madnikulin50/lowcode/agents/pto/internal/inventory"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/rules"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

var debugPTO = os.Getenv("PTO_DEBUG") == "1"

// ExecuteOptions — параметры execute.
type ExecuteOptions struct {
	Transport  Transport
	ReplayOnly bool
	// ReaderParallel — сколько reader-частей вызывать одновременно (1 = последовательно).
	ReaderParallel int
	// Continuation/ImportedEvidence — активные пути продолжения (этап 3+).
	Continuation     any
	ImportedEvidence any
	// ComparisonFiles — эталонные ВОР/ЛСР заказчика (xlsx) для сверки.
	ComparisonFiles []ComparisonFile
}

// PartLedger — необязательный журнал состояния частей (изоляция отказов).
// Реализуется адаптером очереди (inzh.job_parts).
type PartLedger interface {
	PartState(job pyx.M, kind, partID string) (string, int, error)
	PartAttempt(job pyx.M, kind, partID, errCode string, maxAttempts int) (int, error)
	PartDone(job pyx.M, kind, partID string) error
}

// sourceContextComplete — порт _complete_source_context (базовый: только
// calculationTemplates; остальные отсутствуют в манифесте).
func savedSelectionsComplete(manifest pyx.M, saved pyx.M) bool {
	if saved == nil {
		return false
	}
	return sourceContextComplete(manifest, saved)
}

func sourceContextComplete(manifest pyx.M, context pyx.M) bool {
	if context == nil {
		return false
	}
	keys := append([]string{}, SourceRegistries...)
	if pyx.Get(manifest, "normativeSources") != nil {
		keys = append(keys, "normativeSources")
	}
	for _, key := range keys {
		pin := pyx.Get(manifest, key)
		selection := pyx.Get(context, key)
		if pin == nil {
			if selection != nil {
				return false
			}
			continue
		}
		pinM, ok1 := pin.(pyx.M)
		selectionM, ok2 := selection.(pyx.M)
		if !ok1 || !ok2 {
			return false
		}
		selected := selectionM
		if key == "objectProvisions" || key == "normativeSources" {
			selected = pyx.GetM(selectionM, "pin")
		}
		if selected == nil {
			return false
		}
		for k, v := range pinM {
			if k == "payload" {
				continue
			}
			if canonjson.MustCanonical(pyx.Get(selected, k)) != canonjson.MustCanonical(v) {
				return false
			}
		}
		if key == "objectProvisions" || key == "normativeSources" {
			if _, ok := selectionM["entries"].([]any); !ok {
				return false
			}
			docs, ok := selectionM["documents"].([]any)
			if !ok || len(docs) == 0 {
				return false
			}
		} else {
			if _, ok := selectionM["candidates"].([]any); !ok {
				return false
			}
		}
		if key == "calculationTemplates" {
			candidates, _ := selectionM["candidates"].([]any)
			if len(candidates) == 0 || pyx.GetS(selectionM, "selectionContract") != "operation_choice_v1" {
				return false
			}
			ops, _ := selectionM["operations"].([]any)
			if len(ops) == 0 {
				return false
			}
		}
	}
	return true
}

// SourceContext — порт _source_context.
func SourceContext(manifest pyx.M, entities []pyx.M, jobID string) pyx.M {
	templates := pyx.M{}
	bundle, err := formula.Registry(manifest)
	if err == nil && bundle != nil {
		templates = formulaPin(bundle)
		templates["title"] = pyx.Get(bundle, "title")
		templates["unitPolicy"] = pyx.Get(bundle, "unitPolicy")
		templates["limitations"] = pyx.Get(bundle, "limitations")
		templates["candidates"] = pyx.DeepCopy(pyx.Get(bundle, "entries"))
		if pyx.Get(bundle, "selectionContract") != nil {
			templates["selectionContract"] = pyx.Get(bundle, "selectionContract")
			templates["operations"] = pyx.DeepCopy(pyx.Get(bundle, "operations"))
		}
		if pyx.Get(bundle, "extensions") != nil {
			approved := pyx.L{}
			for _, a := range pyx.GetL(bundle, "extensions") {
				am := a.(pyx.M)
				entry := pyx.M{}
				for _, k := range []string{"id", "templateId", "operationId", "engineer", "approvedAt", "sources"} {
					entry[k] = pyx.DeepCopy(pyx.Get(am, k))
				}
				approved = append(approved, entry)
			}
			templates["approvedMethods"] = approved
		}
	}
	data := pyx.M{"calculationTemplates": templates}
	if pyx.Get(manifest, "referenceCatalogue") == nil {
		data["referenceCatalogue"] = nil
	} else {
		panic(rb("reference_catalogue_not_ported"))
	}
	if pyx.Get(manifest, "resourceNorms") == nil {
		data["resourceNorms"] = nil
	} else {
		panic(rb("resource_norms_not_ported"))
	}
	if pyx.Get(manifest, "objectProvisions") == nil {
		data["objectProvisions"] = nil
	} else {
		panic(rb("object_provisions_not_ported"))
	}
	if NormativeEnabled(manifest) {
		data["normativeSources"] = NormativeSelection(manifest, "composer", entities)
	}
	return data
}

func formulaPin(b pyx.M) pyx.M {
	return pyx.M{"id": pyx.Get(b, "id"), "version": pyx.Get(b, "version"),
		"bundleSha256": pyx.Get(b, "bundleSha256"), "mode": pyx.Get(b, "mode")}
}

// refsFor — порт _refs.
func refsFor(prepared pyx.M, pageIDs map[string]bool) pyx.L {
	out := pyx.L{}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm := p.(pyx.M)
		if pageIDs != nil && !pageIDs[pyx.GetS(pm, "id")] {
			continue
		}
		out = append(out, pyx.M{"fileId": pyx.Get(pm, "fileId"), "page": pyx.Get(pm, "page"), "region": nil})
	}
	return out
}

// Execute — порт three_agent_pipeline.execute (базовый путь).
func Execute(q Queue, job pyx.M, manifest pyx.M, prepared pyx.M, opts ExecuteOptions) pyx.M {
	Enabled(manifest)
	if opts.Continuation != nil && opts.ImportedEvidence != nil {
		panic(rb("three_agent_continuation_import_conflict"))
	}
	var importedState pyx.M
	var importReceipt pyx.M
	if opts.ImportedEvidence != nil {
		importedState, importReceipt = ImportedReaderState(opts.ImportedEvidence.(pyx.M), manifest, prepared)
	}
	if opts.Transport == nil && !opts.ReplayOnly && !prep.PageReadingEnabled(manifest) {
		panic(rb("page_reading_policy_required"))
	}
	if opts.Transport == nil && !opts.ReplayOnly {
		panic(rb("three_agent_rollout_not_ready"))
	}
	prior := executionOutcome(q, job)
	if prior != nil {
		if pyx.GetS(prior, "contract") != ExecutionContract ||
			canonjson.MustCanonical(pyx.Get(pyx.GetM(prior, "result"), "threeAgentPolicy")) != canonjson.MustCanonical(Policy()) {
			panic(rb("three_agent_saved_outcome_mismatch"))
		}
		if canonjson.MustCanonical(pyx.Get(pyx.GetM(prior, "result"), "importedEvidence")) != canonjson.MustCanonical(importReceipt) {
			panic(rb("three_agent_saved_import_mismatch"))
		}
		return prior
	}
	if prepared == nil || pyx.GetS(prepared, "status") != "prepared" {
		panic(rb("document_preparation_blocked"))
	}
	bundle, err := formula.Registry(manifest)
	if err != nil {
		panic(err)
	}
	if bundle == nil || pyx.Get(bundle, "selectionContract") == nil ||
		!formula.FormulaInputsEnabled(manifest) || !vor.QuantityOnlyEnabled(manifest) {
		panic(rb("three_agent_calculation_contract_required"))
	}
	ValidateInputs(manifest, prepared)
	fileIDs := map[string]bool{}
	for _, f := range pyx.GetL(manifest, "files") {
		fileIDs[pyx.GetS(f.(pyx.M), "id")] = true
	}
	preparedFileIDs := map[string]bool{}
	pageKeys := map[pyx.RefKey]bool{}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm := p.(pyx.M)
		preparedFileIDs[pyx.GetS(pm, "fileId")] = true
		pageKeys[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
	}
	if len(preparedFileIDs) != len(fileIDs) || len(pyx.GetL(prepared, "pages")) == 0 {
		panic(rb("prepared_file_coverage_gap"))
	}
	for id := range fileIDs {
		if !preparedFileIDs[id] {
			panic(rb("prepared_file_coverage_gap"))
		}
	}
	if len(pageKeys) != len(pyx.GetL(prepared, "pages")) {
		panic(rb("prepared_page_index_invalid"))
	}
	coverage := pyx.GetL(prepared, "coverage")
	if len(coverage) != len(fileIDs) {
		panic(rb("prepared_file_coverage_gap"))
	}
	for _, c := range coverage {
		cm := c.(pyx.M)
		if !fileIDs[pyx.GetS(cm, "fileId")] {
			panic(rb("prepared_file_coverage_gap"))
		}
		pages := []any{}
		for _, p := range pyx.GetL(prepared, "pages") {
			pm := p.(pyx.M)
			if pyx.GetS(pm, "fileId") == pyx.GetS(cm, "fileId") {
				pages = append(pages, pyx.Get(pm, "page"))
			}
		}
		total := pyx.Get(cm, "expectedPages")
		ok := pyx.GetS(cm, "status") == "complete" && total != nil
		if ok {
			tn := pyx.Num(total)
			ok = tn >= 1 && int64(len(pages)) == tn
			if ok {
				for i := int64(1); i <= tn; i++ {
					found := false
					for _, pn := range pages {
						if pyx.Num(pn) == i {
							found = true
						}
					}
					if !found {
						ok = false
					}
				}
			}
		}
		if !ok {
			panic(rb("prepared_page_coverage_gap"))
		}
	}
	if len(pyx.GetL(prepared, "pages")) > 500 {
		panic(rb("three_agent_project_page_limit"))
	}
	workRegistry := PreparedRegistry(manifest, prepared)
	runner := NewRoleExecutor(q, job, manifest, prepared, opts.Transport, opts.ReplayOnly)
	var resumed *Continuation
	if opts.Continuation != nil {
		resumed = NewContinuation(opts.Continuation.(pyx.M), manifest, prepared)
	}
	batches := processing.Parts(prepared, nil)
	stages := pyx.L{}
	readings := [][2]any{}
	reviews := []pyx.M{}
	var state pyx.M
	if importedState != nil {
		state = importedState
	} else if resumed != nil {
		state = pyx.DeepCopyM(resumed.BaseState)
	} else {
		state = MergeReadings(readings, nil)
	}
	RegistrySeed(state, workRegistry)
	var parentResultForChecks pyx.M
	if resumed != nil {
		parentResultForChecks = pyx.GetM(pyx.GetM(resumed.Source, "outcome"), "result")
	}
	if parentResultForChecks != nil {
		parentGeometry := pyx.GetM(parentResultForChecks, "geometryMeasurement")
		parentValidation := pyx.GetM(parentResultForChecks, "readerValidation")
		if parentGeometry != nil {
			rest := pyx.M{}
			for k, v := range parentGeometry {
				if k != "sha256" {
					rest[k] = v
				}
			}
			if pyx.GetS(parentGeometry, "sha256") == Digest(rest) {
				runner.RetainedGeometry = &[2]any{pyx.Get(parentValidation, "geometryInputSha256"), parentGeometry}
			}
		}
	}
	sourceChecks := NewSourceChecks(runner, prepared, parentResultForChecks)
	dimensionAuditCache := map[string]pyx.M{}
	dimensionPageCache := map[string]pyx.M{}
	if resumed != nil {
		retainedCache := pyx.GetM(resumed.Outcome, "readerValidationCache")
		if pyx.GetS(retainedCache, "version") == ReaderValidationVersion {
			for k, v := range pyx.GetM(retainedCache, "dimensionPages") {
				if vm, ok := v.(pyx.M); ok {
					dimensionPageCache[k] = pyx.DeepCopyM(vm)
				}
			}
		}
	}
	dimensionPageStats := pyx.M{"checkedPages": int64(0), "reusedPages": int64(0)}
	globalCheckRuns := 0
	globalCheckMs := int64(0)
	readerCompleted := false
	checkSourceNumbers := func() {
		if prep.PageReadingEnabled(manifest) {
			sourceChecks.Update(state)
		}
	}
	output := pyx.M{"rows": pyx.L{}, "materials": pyx.L{}, "formulaResearch": pyx.L{}, "findings": pyx.L{},
		"referencePlan": pyx.L{}, "workSuggestions": pyx.L{}, "unknowns": pyx.L{}}
	// Пустые списки фиксируют coordination-конверт в чекпоинтах чтения.
	sectionEnabled, ancillaryEnabled := vor.CoordinationPolicies(manifest)
	if sectionEnabled {
		output["sectionLinks"] = pyx.L{}
	}
	if ancillaryEnabled {
		output["ancillaryChecks"] = pyx.L{}
	}
	result := pyx.M{"contract": "INZH-VOR-CALC-2026.10-03.1", "status": "blocked_draft", "rows": pyx.L{},
		"issues": pyx.L{}, "releaseReady": false, "monetaryCalculationIncluded": false,
		"boundary": "quantities", "laborHours": nil}
	issue, phase, diagnostic := "", "reader", pyx.M{}
	sourceEntities := pyx.L(nil)
	sourceContext := pyx.M{}
	compositionCompleted := false

	numericQuestions := func() []pyx.M {
		rows := append(toMList(pyx.GetL(output, "rows")), toMList(pyx.GetL(output, "materials"))...)
		var entities []pyx.M
		for _, e := range pyx.GetL(state, "entities") {
			if em, ok := e.(pyx.M); ok {
				entities = append(entities, em)
			}
		}
		out := []pyx.M{}
		if nsr := pyx.GetM(state, "numericSourceReview"); nsr != nil {
			for _, qAny := range vor.NumericQuestions(nsr, toAnyListOfM(toMList(pyx.GetL(state, "entities"))), toAnyListOfM(rows)) {
				if qm, ok := qAny.(pyx.M); ok {
					out = append(out, qm)
				}
			}
			for _, qAny := range vor.NameQuestions(pyx.GetM(state, "sourceNameReview"), toMList(pyx.GetL(state, "entities")), rows) {
				if qm, ok := qAny.(pyx.M); ok {
					out = append(out, qm)
				}
			}
		}
		for _, qAny := range CompositionQuestionsFor(output) {
			if qm, ok := qAny.(pyx.M); ok {
				out = append(out, qm)
			}
		}
		for _, q := range toMList(pyx.GetL(result, "calculationQuestions")) {
			out = append(out, q)
		}
		return out
	}

	coordinate := func() pyx.M {
		if !pyx.Has(output, "sectionLinks") {
			return nil
		}
		return vor.Sections(output, toMList(pyx.GetL(state, "entities")), reviews, pyx.GetM(result, "sourceInventory"))
	}

	questionReview := func() pyx.M {
		allList, _ := QuestionUnion(append(append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...), append(reviewUnknowns(reviews), numericQuestions()...)...))
		all := toMList(allList)
		var entities []pyx.M
		for _, e := range pyx.GetL(state, "entities") {
			if em, ok := e.(pyx.M); ok {
				entities = append(entities, em)
			}
		}
		var documents []pyx.M
		for _, d := range pyx.GetL(state, "documents") {
			if dm, ok := d.(pyx.M); ok {
				documents = append(documents, dm)
			}
		}
		var facts []pyx.M
		for _, f := range pyx.GetL(state, "assignmentFacts") {
			if fm, ok := f.(pyx.M); ok {
				facts = append(facts, fm)
			}
		}
		evidence := EvidenceReview(output, entities, append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...), reviews, coordinate())
		var autonomyReview pyx.M
		if AutonomyEnabled(manifest) {
			autonomyReview = ResolutionReview(all, entities, reviews, pyx.GetL(state, "coverage"), nil)
		}
		return ReconcileQuestions(all, entities, documents, facts, compositionCompleted, pyx.GetL(state, "coverage"), evidence, autonomyReview)
	}

	providerState := func(role, partID string) pyx.M {
		runner.RequireSavedCall(role, partID)
		data := pyx.M{}
		for k, v := range state {
			data[k] = v
		}
		// Токен-боксы и внутреннее состояние моста ответов нужны программным
		// проверкам, а не модели: в промпте они съедают десятки КБ окна.
		for _, k := range []string{"readingEvidence", "_pendingEngineeringAnswers", "unappliedAnswers", "dimensionAudit"} {
			delete(data, k)
		}
		if role == "composer" {
			delete(data, "numericSourceReview")
			delete(data, "sourceNameReview")
		}
		return data
	}

	persist := func(role, part string, wire, receipt pyx.M) {
		key := Phases[role] + ".three." + part
		validation := pyx.M{"passed": true, "issues": pyx.L{}, "artifactSha256": Digest(wire), "receipt": receipt}
		saveStageArtifact(q, job, key, wire, validation)
		stages = append(stages, pyx.M{"phase": Phases[role], "role": role, "partId": part, "artifact": wire, "validation": validation})
		processing.Guard(job)
	}

	_ = fmt.Sprint

	checkpoint := func() {
		hookAny := job["_three_agent_checkpoint"]
		if hookAny == nil {
			return
		}
		hook := hookAny.(func(int64, pyx.M))
		view := pyx.DeepCopyM(result)
		if len(pyx.GetL(view, "rows")) > 0 {
			var entities []pyx.M
			for _, e := range pyx.GetL(state, "entities") {
				if em, ok := e.(pyx.M); ok {
					entities = append(entities, em)
				}
			}
			FinishRows(view, output, reviews, toMList(pyx.GetL(state, "unknowns")), entities, questionReview())
		}
		if sourceEntities != nil {
			view["sourceFacts"] = pyx.DeepCopy(sourceEntities)
		} else {
			view["sourceFacts"] = pyx.DeepCopy(pyx.Get(state, "entities"))
		}
		view["effectiveFacts"] = pyx.DeepCopy(pyx.Get(state, "entities"))
		view["clarifications"] = pyx.DeepCopy(pyx.Get(manifest, "clarifications"))
		view["parameterAnswers"] = pyx.DeepCopy(pyx.Get(state, "parameterAnswers"))
		view["constraints"] = pyx.DeepCopy(pyx.Get(state, "constraints"))
		view["pdComments"] = pyx.DeepCopy(pyx.Get(state, "pdComments"))
		allUnknowns, _ := QuestionUnion(append(append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...), append(reviewUnknowns(reviews), numericQuestions()...)...))
		view["unknowns"] = pyx.DeepCopy(allUnknowns)
		view["legacyUnknowns"] = pyx.DeepCopy(pyx.Get(state, "legacyUnknowns"))
		view["findings"] = pyx.DeepCopy(pyx.Get(output, "findings"))
		view["workSuggestions"] = pyx.DeepCopy(pyx.Get(output, "workSuggestions"))
		view["threeAgentReview"] = pyx.M{"parts": pyx.DeepCopy(stagesToReviews(stages)), "independentDoubleRead": false}
		view["releaseReady"] = false
		view["monetaryCalculationIncluded"] = false
		view["backendDeliveryReady"] = true
		view["cabinetProof"] = Proof(prepared, state, output, sourceContext, stages)
		if pyx.Get(manifest, "quantityAccountingPolicy") != nil {
			pyx.GetM(view, "cabinetProof")["projectQuantityDecisions"] = pyx.DeepCopy(pyx.Get(output, "projectQuantityDecisions"))
		}
		vor.AttachProjectQuantities(view, manifest)
		var auditKey string
		if prep.PageReadingEnabled(manifest) && readerCompleted {
			pageKeys := pyx.L{}
			for _, p := range pyx.GetL(prepared, "pages") {
				pm := p.(pyx.M)
				pageKeys = append(pageKeys, pyx.L{pyx.Get(pm, "fileId"), pyx.Get(pm, "page"), pyx.Get(pm, "pagePdfSha256")})
			}
			auditKey = Digest(pyx.L{DimensionInventoryVersion, pyx.Get(state, "coverage"), pyx.Get(state, "entities"),
				pyx.Get(output, "rows"), pyx.Get(output, "materials"), pyx.Get(state, "unknowns"), pyx.Get(output, "unknowns"),
				pyx.Get(state, "documents"), pyx.Get(state, "assignmentFacts"), compositionCompleted, pageKeys})
			inherited := pyx.GetM(parentResultForChecks, "readerValidation")
			parentAudit := pyx.GetM(parentResultForChecks, "dimensionAudit")
			if dimensionAuditCache[auditKey] == nil && pyx.GetS(inherited, "version") == ReaderValidationVersion &&
				pyx.GetS(inherited, "dimensionInputSha256") == auditKey && parentAudit != nil {
				rest := pyx.M{}
				for k, v := range parentAudit {
					if k != "sha256" {
						rest[k] = v
					}
				}
				if pyx.GetS(parentAudit, "sha256") == Digest(rest) {
					dimensionAuditCache[auditKey] = pyx.DeepCopyM(parentAudit)
				}
			}
			if dimensionAuditCache[auditKey] == nil {
				started := time.Now()
				globalCheckRuns++
				func() {
					defer func() {
						if r := recover(); r != nil {
							if _, ok := r.(*processing.ProcessingStopped); ok {
								panic(r)
							}
							code := "dimension_inventory_failed"
							if rbErr, ok := r.(*contracts.RuleBlock); ok {
								code = rbErr.Code
							}
							dimensionAuditCache[auditKey] = pyx.M{"status": "incomplete", "code": code,
								"newModelCalls": int64(0), "quantitiesChanged": false, "geometryMeasured": false}
						}
					}()
					pages := []pyx.M{}
					for _, r := range pyx.GetL(state, "coverage") {
						rm, _ := r.(pyx.M)
						if rm == nil {
							continue
						}
						st := pyx.GetS(rm, "status")
						if st != "read" && st != "no_work" && st != "unreadable" {
							continue
						}
						key := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
						if page := runner.Pages[key]; page != nil {
							pages = append(pages, page)
						}
					}
					audit := BuildDimensionInventory(pages, toMList(pyx.GetL(state, "entities")),
						append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...),
						append(toMList(pyx.GetL(output, "rows")), toMList(pyx.GetL(output, "materials"))...),
						pyx.GetL(state, "coverage"), toMList(pyx.GetL(state, "documents")),
						toMList(pyx.GetL(state, "assignmentFacts")), compositionCompleted, dimensionPageCache,
						func(refs pyx.L) pyx.L { return runner.LocalSourceEvidence(refs) }, dimensionPageStats)
					dimensionAuditCache = map[string]pyx.M{auditKey: audit}
				}()
				globalCheckMs += time.Since(started).Milliseconds()
			}
			view["dimensionAudit"] = pyx.DeepCopy(dimensionAuditCache[auditKey])
			audit := pyx.GetM(view, "dimensionAudit")
			if pyx.GetS(audit, "status") != "incomplete" {
				audit["questionReconciliation"] = pyx.DeepCopy(pyx.Get(view, "questionReconciliation"))
				resolved := 0
				decisions := pyx.GetL(pyx.GetM(audit, "questionReconciliation"), "decisions")
				for _, d := range decisions {
					if pyx.GetS(d.(pyx.M), "status") == "found_in_project" {
						resolved++
					}
				}
				audit["resolvedQuestionCount"] = int64(resolved)
				audit["remainingQuestionCount"] = int64(len(decisions) - resolved)
				delete(audit, "sha256")
				audit["sha256"] = Digest(audit)
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						if _, ok := r.(*processing.ProcessingStopped); ok {
							panic(r)
						}
						view["geometryMeasurement"] = pyx.M{"status": "incomplete", "code": "geometry_measurement_failed",
							"newModelCalls": int64(0), "newModelInputTokens": int64(0),
							"geometryMeasured": false, "quantitiesChanged": false}
					}
				}()
				view["geometryMeasurement"] = runner.GeometryMeasurement(pyx.GetL(state, "coverage"),
					toMList(pyx.GetL(state, "entities")),
					append(toMList(pyx.GetL(output, "rows")), toMList(pyx.GetL(output, "materials"))...))
				geometry.ApplyToDraft(pyx.GetM(view, "geometryMeasurement"), toMList(pyx.GetL(view, "rows")))
			}()
		}
		if prep.PageReadingEnabled(manifest) {
			globalChecks := "deferred"
			var dimensionInputSha, geometryInputSha any
			if readerCompleted {
				if pyx.GetS(pyx.GetM(view, "dimensionAudit"), "status") == "incomplete" {
					globalChecks = "incomplete"
				} else {
					globalChecks = "completed"
				}
				dimensionInputSha = auditKey
				geometryInputSha = runner.GeometryInputSha256
			}
			validation := sourceChecks.Report()
			validation["readerCompleted"] = readerCompleted
			validation["globalChecks"] = globalChecks
			validation["dimensionInputSha256"] = dimensionInputSha
			validation["geometryInputSha256"] = geometryInputSha
			validation["globalCheckRuns"] = int64(globalCheckRuns)
			validation["globalCheckMs"] = globalCheckMs
			view["readerValidation"] = validation
		}
		pin := pyx.GetM(pyx.GetM(manifest, "methodology"), "ruleSet")
		snapshot := pyx.M{"status": "blocked", "result": view,
			"chief":       pyx.M{"summary": "Накопленный результат. Проверка продолжается.", "questions": view["unknowns"]},
			"ruleVersion": pyx.Get(pin, "version"), "bundleSha256": pyx.Get(pin, "bundleSha256"),
			"resumePhase": phase, "issue": issue, "diagnostic": diagnostic}
		seq := pyx.Num(job["_three_agent_sequence"]) + 1
		job["_three_agent_sequence"] = seq
		hook(seq, snapshot)
	}

	repair := NewRepair(q, job, manifest, opts.Continuation)
	groupOutputs := []pyx.M{}

	func() {
		defer func() {
			if r := recover(); r != nil {
				if debugPTO {
					fmt.Println("PTO DEBUG panic:", r)
					debug.PrintStack()
				}
				switch e := r.(type) {
				case *contracts.RuleBlock:
					issue = e.Code
					if len(diagnostic) > 0 {
						// diagnostic заполнен при необходимости вызывающим кодом
					}
				case *codedBlock:
					issue = e.RuleBlock.Code
					diagnostic["code"] = e.code
					if e.msg != "" {
						diagnostic["path"] = e.msg
					}
				case *referenceDiagnosticError:
					issue = e.RuleBlock.Code
					for k, v := range e.diagnostic {
						diagnostic[k] = v
					}
				case *ContractError:
					issue = e.Code
				default:
					panic(r)
				}
				// Частичная композиция: recover на более поздней группе не
				// должен выбрасывать строки уже завершённых групп (merge
				// строился только после цикла — 15+ строк терялись при
				// пустом ответе последней группы).
				if len(groupOutputs) > 0 {
					if merged, _ := mergeComposerOutputs(groupOutputs); merged != nil {
						output = merged
					}
				}
				RetainRows(result, output, issue)
				if len(pyx.GetL(result, "rows")) > 0 {
					var entities []pyx.M
					for _, en := range pyx.GetL(state, "entities") {
						if em, ok := en.(pyx.M); ok {
							entities = append(entities, em)
						}
					}
					FinishRows(result, output, reviews, toMList(pyx.GetL(state, "unknowns")), entities, questionReview())
				}
				result["status"] = "blocked_draft"
				result["issues"] = append(pyx.GetL(result, "issues"), pyx.M{"rowId": nil, "code": issue})
			}
		}()
		readerBatches := batches
		if resumed != nil {
			readerBatches = resumed.ReadParts
		}
		// Платформенная адаптация (этап «большие документы»):
		//  - части читателя НЕЗАВИСИМЫ: накопленное состояние (entities/
		//    assignmentFacts предыдущих частей) в промпт не переносится —
		//    дайджест части стабилен, части параллелятся, дедупликацию
		//    сущностей выполняет composer (он видит объединение);
		//  - изоляция отказов: часть с исчерпанными попытками (job_parts)
		//    пропускается, её страницы фиксируются покрытием unreadable,
		//    задание завершается частичным результатом вместо blocked;
		//  - параллельное чтение: до opts.ReaderParallel вызовов одновременно,
		//    merge результатов — последовательно в порядке частей.
		type partOutcome struct {
			wire, receipt pyx.M
			gap           bool
			err           error
		}
		ledger, _ := q.(PartLedger)
		partMaxAttempts := 3
		readerData := func(part processing.Part) (pyx.L, pyx.M) {
			pageIDs := map[string]bool{}
			for _, id := range part.PageIDs {
				pageIDs[id] = true
			}
			scope := refsFor(prepared, pageIDs)
			documents := pyx.L{}
			for _, d := range pyx.GetL(prepared, "documents") {
				dm := d.(pyx.M)
				for _, p := range pyx.GetL(prepared, "pages") {
					pm := p.(pyx.M)
					if !pageIDs[pyx.GetS(pm, "id")] {
						continue
					}
					if pyx.GetS(pm, "documentId") == pyx.GetS(dm, "id") {
						entry := pyx.M{}
						for _, k := range []string{"id", "fileId", "path"} {
							if pyx.Has(dm, k) {
								entry[k] = pyx.Get(dm, k)
							}
						}
						documents = append(documents, entry)
						break
					}
				}
			}
			data := pyx.M{"project": pyx.M{"id": pyx.Get(pyx.GetM(manifest, "kit"), "id"),
				"title":      pyx.Get(pyx.GetM(manifest, "kit"), "title"),
				"projectId":  pyx.Get(pyx.GetM(manifest, "kit"), "projectId"),
				"discipline": pyx.Get(pyx.GetM(manifest, "kit"), "discipline")},
				"documents":       documents,
				"entities":        pyx.L{},
				"assignmentFacts": pyx.L{},
				"partCount":       int64(len(batches)),
				"clarifications":  pyx.Get(manifest, "clarifications")}
			if inventory.Enabled(manifest) {
				data["sourceInventorySeed"] = inventory.Preparation(manifest, prepared)
			}
			if workRegistry != nil {
				data["workRegistry"] = RegistryContext(workRegistry, state)
			}
			return scope, data
		}
		partGap := func(part processing.Part) pyx.M {
			coverage := pyx.L{}
			pageIDs := map[string]bool{}
			for _, id := range part.PageIDs {
				pageIDs[id] = true
			}
			for _, p := range pyx.GetL(prepared, "pages") {
				pm := p.(pyx.M)
				if !pageIDs[pyx.GetS(pm, "id")] {
					continue
				}
				coverage = append(coverage, pyx.M{"fileId": pyx.Get(pm, "fileId"), "page": pyx.Get(pm, "page"),
					"status": "unreadable", "reason": "part_failed"})
			}
			return pyx.M{"coverage": coverage, "documents": pyx.L{}, "entities": pyx.L{},
				"assignmentFacts": pyx.L{}, "constraints": pyx.L{}, "pdComments": pyx.L{},
				"unknowns": pyx.L{}, "ruleChecks": pyx.L{}}
		}
		outcomes := map[string]*partOutcome{}
		var outcomesMu sync.Mutex
		if importedState == nil {
			parallel := opts.ReaderParallel
			if parallel < 1 {
				parallel = 1
			}
			sem := make(chan struct{}, parallel)
			var wg sync.WaitGroup
			for _, partAny := range readerBatches {
				part := partAny
				if ledger != nil {
					if st, _, err := ledger.PartState(job, "reader", part.ID); err == nil && st == "failed" {
						outcomes[part.ID] = &partOutcome{gap: true}
						continue
					}
				}
				sem <- struct{}{}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() { <-sem }()
					defer func() {
						if r := recover(); r != nil {
							if _, ok := r.(*processing.ProcessingStopped); ok {
								outcomesMu.Lock()
								outcomes[part.ID] = &partOutcome{err: r.(error)}
								outcomesMu.Unlock()
								return
							}
							err, ok := r.(error)
							if !ok {
								err = rb("reader_part_failed")
							}
							outcomesMu.Lock()
							outcomes[part.ID] = &partOutcome{err: err}
							outcomesMu.Unlock()
						}
					}()
					scope, data := readerData(part)
					wire, receipt := runner.Call("reader", part.ID, scope, scope, data)
					// Фиксация сразу в пуле: merge-фаза ждёт ВСЕ части, и без
					// этого прогресс (done/total) замирал до конца чтения.
					if ledger != nil {
						_ = ledger.PartDone(job, "reader", part.ID)
					}
					outcomesMu.Lock()
					outcomes[part.ID] = &partOutcome{wire: wire, receipt: receipt}
					outcomesMu.Unlock()
				}()
			}
			wg.Wait()
		}
		for _, part := range readerBatches {
			if importedState != nil {
				break
			}
			phase = "reader"
			res := outcomes[part.ID]
			if res == nil {
				res = &partOutcome{err: rb("reader_part_failed")}
			}
			if res.err != nil {
				if _, stopped := res.err.(*processing.ProcessingStopped); stopped {
					panic(res.err)
				}
				code := res.err.Error()
				if rbErr, ok := res.err.(*contracts.RuleBlock); ok {
					code = rbErr.Code
				}
				// Транзиентные инфраструктурные ошибки (шлюз/модель недоступны)
				// не сжигают попытки части: ретрай всего задания с backoff.
				if strings.HasPrefix(code, "openai_response_unknown") || code == "ai_call_failed" {
					panic(res.err)
				}
				attempts := partMaxAttempts
				if ledger != nil {
					if n, err := ledger.PartAttempt(job, "reader", part.ID, code, partMaxAttempts); err == nil {
						attempts = n
					}
				}
				if attempts < partMaxAttempts {
					// Попытки не исчерпаны — обычный ретрай задания.
					panic(res.err)
				}
				res = &partOutcome{gap: true}
				outcomes[part.ID] = res
			}
			if res.gap {
				result["issues"] = append(pyx.GetL(result, "issues"), pyx.M{"rowId": nil, "code": "part_failed:" + part.ID})
				readings = append(readings, [2]any{part.ID, partGap(part)})
			} else {
				persist("reader", part.ID, res.wire, res.receipt)
				readings = append(readings, [2]any{part.ID, pyx.GetM(res.wire, "outputs")})
				if ledger != nil {
					_ = ledger.PartDone(job, "reader", part.ID)
				}
			}
			state = MergeReadings(readings, nil)
			RegistrySeed(state, workRegistry)
			checkSourceNumbers()
			checkpoint()
		}
		// Чтение завершено.
		readerCompleted = true
		if resumed == nil || resumed.NeedsComposer {
			ensureNumberedTableFacts(state, prepared, func(pageID string) ([]byte, error) {
				return q.PreparedBlob(job, pyx.GetS(prepared, "inputSha256"), pageID)
			})
			checkSourceNumbers()
		}
		state["fileHashes"] = pyx.L{}
		for _, c := range pyx.GetL(prepared, "coverage") {
			cm := c.(pyx.M)
			state["fileHashes"] = append(pyx.GetL(state, "fileHashes"), pyx.M{"fileId": pyx.Get(cm, "fileId"),
				"sha256": pyx.Get(cm, "sha256")})
		}
		RegistrySeed(state, workRegistry)
		sourceEntities = pyx.DeepCopyL(pyx.GetL(state, "entities"))
		ApplyAnswers(manifest, state)
		if importReceipt != nil {
			saveStageArtifact(q, job, "reader-import.three", state,
				pyx.M{"passed": true, "issues": pyx.L{}, "artifactSha256": Digest(state),
					"receipt": importReceipt, "engineeringReviewGranted": false})
		}
		phase = "composer"
		var freshOutput pyx.M
		if resumed == nil || resumed.NeedsComposer {
			runner.RequireSavedCall("composer", "global")
		}
		sourceContext = SourceContext(manifest, toMList(pyx.GetL(state, "entities")), pyx.GetS(job, "id"))
		if resumed != nil {
			parentResult := pyx.GetM(pyx.GetM(resumed.Source, "outcome"), "result")
			saved := pyx.GetM(parentResult, "cabinetProof")
			if savedSelectionsComplete(manifest, pyx.GetM(saved, "sourceSelections")) {
				sourceContext = pyx.DeepCopyM(pyx.GetM(saved, "sourceSelections"))
			}
		}
		if !sourceContextComplete(manifest, sourceContext) {
			panic(rb("three_agent_source_context_incomplete"))
		}
		if resumed == nil || resumed.NeedsComposer {
			data := providerState("composer", "global")
			for k, v := range sourceContext {
				data[k] = v
			}
			data["entities"] = toAnyListOfM(SourceNameContextFacts(state))
			data["projectContext"] = pyx.Get(manifest, "projectContext")
			data["clarifications"] = pyx.Get(manifest, "clarifications")
			if workRegistry != nil {
				data["workRegistry"] = RegistryContext(workRegistry, state)
			}
			if inventory.Enabled(manifest) {
				seed := inventory.Preparation(manifest, prepared)
				report := inventory.Build(seed, pyx.GetL(state, "sheetInventory"), pyx.GetL(state, "sheetRegister"),
					pyx.GetL(state, "sectionNeeds"), pyx.GetL(state, "coverage"))
				data["sourceInventory"] = inventory.Context(report)
			}
			// Иерархическая композиция: сущности, не влезающие в окно модели,
			// разбиваются на группы (composer.three.gNN, каждая фиксируется),
			// выходы сливаются программно. Одна группа = прежний "global".
			groupOutputs = []pyx.M{}
			groups := composerGroups(data)
			log.Printf("composition groups planned: %d (facts=%d)", len(groups), len(pyx.GetL(data, "assignmentFacts")))
			for _, g := range groups {
				partID := pyx.GetS(g, "partId")
				log.Printf("composition group start: %s", partID)
				runner.RequireSavedCall("composer", partID)
				wire, receipt := runner.Call("composer", partID, pyx.L{}, pyx.L{}, pyx.GetM(g, "data"))
				persist("composer", partID, wire, receipt)
				log.Printf("composition group done: %s rows=%d", partID, len(pyx.GetL(pyx.GetM(wire, "outputs"), "rows")))
				groupOutputs = append(groupOutputs, pyx.DeepCopyM(pyx.GetM(wire, "outputs")))
			}
			mergedOutput, mergeJournal := mergeComposerOutputs(groupOutputs)
			if mergeJournal != nil {
				saveStageArtifact(q, job, "composer-merge.three", mergeJournal,
					pyx.M{"passed": true, "artifactSha256": Digest(mergeJournal), "programOnly": true})
			}
			freshOutput = mergedOutput
			if resumed != nil {
				output = pyx.DeepCopyM(resumed.Merge(freshOutput))
			} else {
				output = freshOutput
			}
			compositionCompleted = true
		} else if resumed != nil {
			output = pyx.DeepCopyM(resumed.Merge(nil))
			parentResult := pyx.GetM(pyx.GetM(resumed.Source, "outcome"), "result")
			if pyx.Get(parentResult, "compositionCompleted") != nil {
				compositionCompleted = pyx.GetB(parentResult, "compositionCompleted")
			} else {
				compositionCompleted = len(resumed.OldRows) > 0
			}
		}
		if resumed != nil {
			resumed.RetireAnsweredParameters(state)
		}
		if added, repaired := ensureQuantityFactRows(state, output, prepared); added > 0 || repaired > 0 {
			log.Printf("quantity fact rows: restored=%d repaired=%d", added, repaired)
		}
		result = Calculate(manifest, output, state, prepared, sourceContext, sourceChecks)
		AnswerIssues(result, state)
		checkSourceNumbers()
		checkpoint()
		var referenceOutput pyx.M
		if freshOutput != nil {
			referenceOutput = freshOutput
		}
		resumedReference := resumed != nil && freshOutput == nil && compositionCompleted &&
			pyx.GetS(resumed.Outcome, "issue") == "three_agent_saved_work_missing" &&
			pyx.GetS(pyx.GetM(resumed.Outcome, "diagnostic"), "task") == "reference_search" &&
			pyx.Get(output, "referenceResolution") == nil
		if resumedReference {
			referenceOutput = output
		}
		if pyx.Get(manifest, "referenceResolutionPolicy") != nil && referenceOutput != nil {
			preRefValidation := pyx.M{"passed": len(pyx.GetL(result, "issues")) == 0,
				"issues": pyx.DeepCopy(pyx.Get(result, "issues")), "artifactSha256": Digest(result)}
			saveStageArtifact(q, job, "vor-calculation.three.pre-reference", result, preRefValidation)
			resolved, referenceIssues := ResolveReferences(runner, manifest, referenceOutput, state, prepared, sourceContext)
			if resumed == nil || resumedReference {
				output = resolved
			} else {
				output = resumed.Merge(resolved)
			}
			result = Calculate(manifest, output, state, prepared, sourceContext, sourceChecks)
			AnswerIssues(result, state)
			for _, issueAny := range referenceIssues {
				issue := issueAny.(pyx.M)
				for _, r := range pyx.GetL(result, "rows") {
					rm := r.(pyx.M)
					if pyx.GetS(rm, "id") == pyx.GetS(issue, "rowId") {
						rm["checks"] = append(pyx.ToStrList(pyx.Get(rm, "checks")), pyx.GetS(issue, "code"))
					}
				}
			}
			result["issues"] = append(pyx.GetL(result, "issues"), referenceIssues...)
			resolvedResolution, _ := pyx.Get(resolved, "referenceResolution").(pyx.M)
			saveStageArtifact(q, job, "reference-resolution.three", resolvedResolution,
				pyx.M{"passed": len(referenceIssues) == 0, "issues": referenceIssues,
					"artifactSha256": Digest(resolvedResolution)})
		}
		// vor-calculation артефакт.
		validation := pyx.M{"passed": len(pyx.GetL(result, "issues")) == 0,
			"issues": pyx.DeepCopy(pyx.Get(result, "issues")), "artifactSha256": Digest(result)}
		saveStageArtifact(q, job, "vor-calculation.three", result, validation)
		phase = "reviewer"
		if resumed != nil {
			var rowsForReview []pyx.M
			for _, r := range append(pyx.GetL(output, "rows"), pyx.GetL(output, "materials")...) {
				if rm, ok := r.(pyx.M); ok {
					rowsForReview = append(rowsForReview, rm)
				}
			}
			reviews = resumed.Review(result, state, sourceContext, rowsForReview, q.AgentCalls(job))
			resumedRuleDependencies := resumed.Rules
			result["ruleDependencies"] = resumedRuleDependencies
		}
		if debugPTO && resumed != nil {
			fmt.Println("PTO DEBUG reviews:", len(reviews), "outputRows:", len(pyx.GetL(output, "rows")), "oldRows:", len(resumed.OldRowsDbg()))
		}
		reviewPackets(q, job, manifest, prepared, runner, batches, &reviews, output, result, state, sourceContext, "", nil, persist, numericQuestions)
		FinishRows(result, output, reviews, toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(state, "entities")), questionReview())
		plan := repair.Plan(result, output, state, reviews, false)
		if plan != nil {
			phase = "composer"
			repair.Value["status"] = "awaiting_response"
			checkpoint()
			runner.RequireSavedCall("composer", RepairPart)
			if repair.Claim() {
				checkpoint()
				scope := pyx.DeepCopyM(plan)
				previousRows := pyx.L{}
				allOutRows := append(pyx.GetL(output, "rows"), pyx.GetL(output, "materials")...)
				planRowIDs := map[string]bool{}
				for _, id := range pyx.ToStrList(pyx.Get(plan, "rowIds")) {
					planRowIDs[id] = true
				}
				for _, rowAny := range allOutRows {
					if row, ok := rowAny.(pyx.M); ok && planRowIDs[pyx.GetS(row, "id")] {
						previousRows = append(previousRows, row)
					}
				}
				scope["previousRows"] = previousRows
				scope["withdrawnRowIds"] = pyx.L{}
				scoped := pyx.Has(plan, "questionReview")
				data := pyx.M{}
				if !scoped {
					data = providerState("composer", RepairPart)
				}
				for k, v := range sourceContext {
					data[k] = v
				}
				factsAll := SourceNameContextFacts(state)
				if scoped {
					entityIDs := map[string]bool{}
					for _, id := range pyx.ToStrList(pyx.Get(plan, "entityIds")) {
						entityIDs[id] = true
					}
					filtered := pyx.L{}
					for _, e := range factsAll {
						if entityIDs[pyx.GetS(e, "id")] {
							filtered = append(filtered, e)
						}
					}
					data["entities"] = filtered
				} else {
					data["entities"] = toAnyListOfM(factsAll)
				}
				data["projectContext"] = pyx.Get(manifest, "projectContext")
				data["clarifications"] = pyx.Get(manifest, "clarifications")
				data["continuationScope"] = scope
				data["repairPlan"] = plan
				data["rows"] = pyx.Get(scope, "previousRows")
				wire, receipt := runner.Call("composer", RepairPart, pyx.L{}, pyx.L{}, data)
				persist("composer", RepairPart, wire, receipt)
				repair.Sync()
				fresh := pyx.DeepCopyM(pyx.GetM(wire, "outputs"))
				merged := repair.Merge(output, fresh)
				if !scoped && pyx.Get(manifest, "referenceResolutionPolicy") != nil {
					runner.ReferencePartID = RepairPart
					resolved, referenceIssues := ResolveReferences(runner, manifest, fresh, state, prepared, sourceContext)
					merged = repair.Merge(output, resolved)
					resolvedResolution, _ := pyx.Get(resolved, "referenceResolution").(pyx.M)
					saveStageArtifact(q, job, "reference-resolution.three.repair1", resolvedResolution,
						pyx.M{"passed": len(referenceIssues) == 0, "issues": referenceIssues,
							"artifactSha256": Digest(resolvedResolution)})
				}
				affected := map[string]bool{}
				for _, id := range pyx.ToStrList(pyx.Get(plan, "rowIds")) {
					affected[id] = true
				}
				if scoped {
					before := map[string]any{}
					for _, rowAny := range allOutRows {
						if row, ok := rowAny.(pyx.M); ok {
							before[pyx.GetS(row, "id")] = pyx.Get(row, "inputs")
						}
					}
					affected = map[string]bool{}
					for _, rowAny := range append(pyx.GetL(merged, "rows"), pyx.GetL(merged, "materials")...) {
						row, ok := rowAny.(pyx.M)
						if !ok {
							continue
						}
						if id := pyx.GetS(row, "id"); before[id] != nil &&
							canonjson.MustCanonical(pyx.Get(row, "inputs")) != canonjson.MustCanonical(before[id]) {
							affected[id] = true
						}
					}
				}
				if len(affected) > 0 {
					var rowsForRetained []pyx.M
					for _, r := range toMList(allOutRows) {
						rowsForRetained = append(rowsForRetained, r)
					}
					reviews = repair.RetainedReviews(reviews, rowsForRetained, output, affected)
					output = merged
					result = Calculate(manifest, output, state, prepared, sourceContext, sourceChecks)
					AnswerIssues(result, state)
					repair.Value["status"] = "reviewing"
					checkpoint()
					phase = "reviewer"
					if !scoped {
						preserved := map[string]bool{}
						for _, id := range pyx.ToStrList(pyx.Get(plan, "preservedRowIds")) {
							preserved[id] = true
						}
						for _, rowAny := range append(pyx.GetL(output, "rows"), pyx.GetL(output, "materials")...) {
							if row, ok := rowAny.(pyx.M); ok && !preserved[pyx.GetS(row, "id")] {
								affected[pyx.GetS(row, "id")] = true
							}
						}
					}
					affectedList := []string{}
					for id := range affected {
						affectedList = append(affectedList, id)
					}
					reviewPackets(q, job, manifest, prepared, runner, batches, &reviews, output, result, state, sourceContext, RepairPart+".", toSet(affectedList), persist, numericQuestions)
				}
			}
		}
		FinishRows(result, output, reviews, toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(state, "entities")), questionReview())
	}()

	repair.Remaining(result, output, state, reviews, issue != "")
	for _, d := range pyx.GetL(state, "documents") {
		if len(pyx.GetL(d.(pyx.M), "conflictingReadings")) > 0 {
			result["issues"] = append(pyx.GetL(result, "issues"), pyx.M{"rowId": nil, "code": "three_agent_document_identity_conflict"})
			result["status"] = "blocked_draft"
		}
	}
	for _, p := range pyx.GetL(state, "coverage") {
		if pyx.GetS(p.(pyx.M), "status") == "unreadable" {
			result["issues"] = append(pyx.GetL(result, "issues"), pyx.M{"rowId": nil, "code": "three_agent_reader_coverage_incomplete"})
			result["status"] = "blocked_draft"
		}
	}
	questions, questionConflicts := QuestionUnion(append(append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...), append(reviewUnknowns(reviews), numericQuestions()...)...))
	if len(questionConflicts) > 0 {
		result["issues"] = append(pyx.GetL(result, "issues"), pyx.M{"rowId": nil, "code": "three_agent_question_identity_conflict"})
		result["status"] = "blocked_draft"
	}
	if len(pyx.GetL(state, "legacyUnknowns")) > 0 {
		result["issues"] = append(pyx.GetL(result, "issues"), pyx.M{"rowId": nil, "code": "three_agent_imported_questions_pending"})
		result["status"] = "blocked_draft"
	}
	result["threeAgentPolicy"] = Policy()
	if sourceEntities != nil {
		result["sourceFacts"] = sourceEntities
	} else {
		result["sourceFacts"] = pyx.Get(state, "entities")
	}
	result["effectiveFacts"] = pyx.DeepCopy(pyx.Get(state, "entities"))
	result["clarifications"] = pyx.DeepCopy(pyx.Get(manifest, "clarifications"))
	result["parameterAnswers"] = pyx.DeepCopy(pyx.Get(state, "parameterAnswers"))
	result["unappliedAnswers"] = pyx.DeepCopy(pyx.Get(state, "unappliedAnswers"))
	result["projectBrief"] = pyx.M{"assignmentFacts": pyx.Get(state, "assignmentFacts"),
		"documents": pyx.Get(state, "documents")}
	result["constraints"] = pyx.Get(state, "constraints")
	result["pdComments"] = pyx.Get(state, "pdComments")
	result["unknowns"] = questions
	result["questionIdentityConflicts"] = questionConflicts
	result["formulaResearch"] = pyx.Get(output, "formulaResearch")
	result["referencePlan"] = pyx.Get(output, "referencePlan")
	result["findings"] = pyx.Get(output, "findings")
	result["workSuggestions"] = pyx.Get(output, "workSuggestions")
	result["threeAgentReview"] = pyx.M{"parts": pyx.DeepCopy(reviewsAny(reviews)), "independentDoubleRead": false}
	result["backendDeliveryReady"] = false
	result["releaseReady"] = false
	result["monetaryCalculationIncluded"] = false
	if pyx.GetM(state, "numericSourceReview") != nil {
		numbers := pyx.DeepCopy(pyx.Get(state, "numericSourceReview"))
		result["numericSourceReview"] = numbers
		result["sourceNameReview"] = pyx.DeepCopy(pyx.Get(state, "sourceNameReview"))
	}
	if pyx.Get(output, "referenceResolution") != nil {
		result["referenceResolution"] = pyx.DeepCopy(pyx.Get(output, "referenceResolution"))
		result["internetSearch"] = pyx.DeepCopy(pyx.Get(output, "internetSearch"))
	}
	if importReceipt != nil {
		result["importedEvidence"] = pyx.DeepCopy(importReceipt)
		result["legacyUnknowns"] = pyx.DeepCopy(pyx.Get(state, "legacyUnknowns"))
		result["importedProjectBrief"] = pyx.DeepCopy(pyx.Get(state, "projectBrief"))
		result["importedInputDocuments"] = pyx.DeepCopy(pyx.Get(state, "inputDocuments"))
		result["importedPriorResult"] = pyx.DeepCopy(pyx.Get(opts.ImportedEvidence.(pyx.M), "priorResult"))
	}
	result["cabinetProof"] = Proof(prepared, state, output, sourceContext, stages)
	if pyx.Get(manifest, "quantityAccountingPolicy") != nil {
		pyx.GetM(result, "cabinetProof")["projectQuantityDecisions"] = pyx.DeepCopy(pyx.Get(output, "projectQuantityDecisions"))
	}
	if resumed != nil {
		resumed.DecorateProof(pyx.GetM(result, "cabinetProof"))
	}
	RegistryAttach(result, workRegistry, state, output, compositionCompleted)
	result["engineeringEvidence"] = EvidenceReview(output, toMList(pyx.GetL(state, "entities")),
		append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...), reviews, coordinate())
	if AutonomyEnabled(manifest) {
		result["oknAutonomyPolicy"] = pyx.DeepCopy(AutonomyPolicy)
		autonomyEntities := toMList(pyx.GetL(state, "entities"))
		result["autonomyReview"] = ResolutionReview(toMList(pyx.GetL(result, "unknowns")), autonomyEntities, reviews, pyx.GetL(state, "coverage"), nil)
		candidates := AutonomousMeasurements(runner, state, append(toMList(pyx.GetL(output, "rows")), toMList(pyx.GetL(output, "materials"))...))
		ApplyMeasurements(result, candidates, reviews)
		result["autonomyReview"] = ResolutionReview(toMList(pyx.GetL(result, "unknowns")), autonomyEntities, reviews, pyx.GetL(state, "coverage"), pyx.GetM(result, "autonomousGeometry"))
		result["questionReconciliation"] = ReconcileQuestions(toMList(pyx.GetL(result, "unknowns")), autonomyEntities,
			toMList(pyx.GetL(state, "documents")), toMList(pyx.GetL(state, "assignmentFacts")), compositionCompleted,
			pyx.GetL(state, "coverage"), pyx.GetM(result, "engineeringEvidence"), pyx.GetM(result, "autonomyReview"))
	} else {
		result["questionReconciliation"] = questionReview()
	}
	vor.AttachProjectQuantities(result, manifest)
	inventory.Attach(result, manifest, prepared, state, output)
	var invReport pyx.M
	if v := pyx.Get(result, "sourceInventory"); v != nil {
		invReport, _ = v.(pyx.M)
	}
	assumptions.Attach(result, manifest, output, state, pyx.GetL(prepared, "pages"), invReport)
	if sectionEnabled {
		coord := coordinate()
		if coord == nil {
			coord = vor.Sections(output, toMList(pyx.GetL(state, "entities")), reviews, pyx.GetM(result, "sourceInventory"))
		}
		result["sectionCoordination"] = coord
	}
	if ancillaryEnabled {
		result["ancillaryReview"] = vor.Ancillary(output, toMList(pyx.GetL(state, "entities")), result,
			reviews, pyx.GetM(result, "sourceInventory"), pyx.GetM(result, "sectionCoordination"))
	}
	vor.RowBasisAttach(result, manifest)
	SpecAttach(result, manifest, output)
	if report := repair.Report(result); report != nil {
		result["automaticRepair"] = report
	}
	if resumed != nil {
		result["continuation"] = resumed.Report(result)
	}
	// attach_continuation (чтение выключено — только базовые view-поля).
	result["readerCoverage"] = pyx.DeepCopy(pyx.Get(state, "coverage"))
	result["readerUnknowns"] = pyx.DeepCopy(pyx.Get(state, "unknowns"))
	result["composerUnknowns"] = pyx.DeepCopy(pyx.Get(output, "unknowns"))
	result["compositionCompleted"] = compositionCompleted
	result["projectBrief"] = pyx.M{"assignmentFacts": pyx.DeepCopy(pyx.Get(state, "assignmentFacts")),
		"documents": pyx.DeepCopy(pyx.Get(state, "documents"))}
	if issue == "" && pyx.GetS(result, "status") != "calculated_draft" {
		issue = "three_agent_partial_result"
	}
	AttachVorComparison(result, opts.ComparisonFiles)
	confirmed := 0
	for _, r := range pyx.GetL(result, "rows") {
		if pyx.GetS(r.(pyx.M), "status") == "confirmed" {
			confirmed++
		}
	}
	summary := "Черновая ВОР: подтверждено " + itoa2(confirmed) + ", всего строк " + itoa2(len(pyx.GetL(result, "rows"))) + ". Цены и КП не рассчитывались."
	if diagnostic != nil && len(diagnostic) > 0 || (issue != "" && issue != "three_agent_partial_result") {
		summary = "Техническая остановка: " + issue + ". Оплаченные ответы сохранены."
	}
	chief := pyx.M{"summary": summary, "questions": questions}
	registry, _ := rules.RegistryForManifest(manifest)
	outcome := pyx.M{"contract": ExecutionContract,
		"status": map[bool]string{true: "blocked", false: "calculated_draft"}[issue != ""],
		"stage":  "Составление ВОР", "issue": issue,
		"resumePhase": map[bool]string{true: phase, false: ""}[issue != ""],
		"result":      result, "stages": stages, "chief": chief,
		"ruleVersion": pyx.Get(registry, "version"), "bundleSha256": pyx.Get(registry, "bundleSha256"),
		"diagnostic": diagnostic}
	if prep.PageReadingEnabled(manifest) {
		availablePages := map[string]bool{}
		for _, p := range pyx.GetL(prepared, "pages") {
			pm := p.(pyx.M)
			availablePages[Digest(pyx.L{pyx.Get(pm, "fileId"), pyx.Get(pm, "page")})] = true
		}
		dimensionPages := pyx.M{}
		for key, value := range dimensionPageCache {
			if availablePages[key] {
				dimensionPages[key] = value
			}
		}
		outcome["readerValidationCache"] = pyx.M{"version": ReaderValidationVersion, "dimensionPages": dimensionPages}
	}
	if resumed != nil {
		result["ruleDependencies"] = pyx.DeepCopy(resumed.Rules)
	} else {
		result["ruleDependencies"] = RuleDependencies(manifest)
	}
	result["artifactSha256"] = Digest(stripSHA(result))
	if hookAny := job["_three_agent_checkpoint"]; hookAny != nil {
		hook := hookAny.(func(int64, pyx.M))
		seq := pyx.Num(job["_three_agent_sequence"]) + 1
		job["_three_agent_sequence"] = seq
		hook(seq, outcome)
	}
	processing.Guard(job)
	saveExecutionOutcome(q, job, outcome)
	return outcome
}

// reviewPackets — порт review_packets (базовый путь без packing/limits).
func reviewPackets(q Queue, job pyx.M, manifest pyx.M, prepared pyx.M, runner *RoleExecutor,
	batches []processing.Part, reviews *[]pyx.M, output pyx.M, result pyx.M, state pyx.M,
	sourceContext pyx.M, prefix string, onlyIDs map[string]bool, persist func(role, part string, wire, receipt pyx.M),
	numericQuestions func() []pyx.M) {
	rows := append(toMList(pyx.GetL(output, "rows")), toMList(pyx.GetL(output, "materials"))...)
	pageOrder := map[pyx.RefKey]int{}
	for i, r := range refsFor(prepared, nil) {
		rm := r.(pyx.M)
		pageOrder[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = i
	}
	pagePart := map[pyx.RefKey]string{}
	for _, part := range batches {
		ids := map[string]bool{}
		for _, id := range part.PageIDs {
			ids[id] = true
		}
		for _, r := range refsFor(prepared, ids) {
			rm := r.(pyx.M)
			pagePart[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = part.ID
		}
	}
	owners := map[string]string{}
	for _, r := range rows {
		best := -1
		owner := ""
		for _, s := range pyx.GetL(r, "sourceRefs") {
			sm := s.(pyx.M)
			k := pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}
			if order, ok := pageOrder[k]; ok && (best == -1 || order < best) {
				best = order
				owner = pagePart[k]
			}
		}
		owners[pyx.GetS(r, "id")] = owner
	}
	calculated := map[string]pyx.M{}
	for _, r := range pyx.GetL(result, "rows") {
		if rm, ok := r.(pyx.M); ok {
			calculated[pyx.GetS(rm, "id")] = rm
		}
	}
	savedRows := map[string]bool{}
	savedPages := map[pyx.RefKey]bool{}
	for _, review := range *reviews {
		for _, c := range pyx.GetL(review, "rowChecks") {
			savedRows[pyx.GetS(c.(pyx.M), "rowId")] = true
		}
		for _, p := range pyx.GetL(review, "coverage") {
			pm := p.(pyx.M)
			savedPages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
		}
	}
	var pendingLimits pyx.L
	for _, part := range batches {
		var assigned []pyx.M
		for _, r := range rows {
			if owners[pyx.GetS(r, "id")] == part.ID && !savedRows[pyx.GetS(r, "id")] &&
				(onlyIDs == nil || onlyIDs[pyx.GetS(r, "id")]) {
				assigned = append(assigned, r)
			}
		}
		var scope pyx.L
		if prefix == "" {
			ids := map[string]bool{}
			for _, id := range part.PageIDs {
				ids[id] = true
			}
			for _, r := range refsFor(prepared, ids) {
				rm := r.(pyx.M)
				k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
				if !savedPages[k] {
					scope = append(scope, rm)
				}
			}
		}
		if len(assigned) == 0 && len(scope) == 0 {
			continue
		}
		// Пакет >5 строк + 24 правила переполняет выходное окно локальной
		// модели: она возвращает 1–2 проверки, а остальные деградируют в
		// needs_review. Дробим заранее; покрытие страниц — в первом чанке.
		const reviewerPacketMaxRows = 5
		var pending []ReviewerPacket
		if prefix == "" && len(assigned) > reviewerPacketMaxRows {
			for i := 0; i < len(assigned); i += reviewerPacketMaxRows {
				end := i + reviewerPacketMaxRows
				if end > len(assigned) {
					end = len(assigned)
				}
				chunkID := fmt.Sprintf("%s.s%d", part.ID, i/reviewerPacketMaxRows)
				var chunkScope pyx.L
				if i == 0 {
					chunkScope = scope
				}
				pending = append(pending, PendingPackets(assigned[i:end], chunkScope, chunkID,
					q.AgentCalls(job), Phases["reviewer"], savedRows, savedPages)...)
			}
		} else {
			pending = PendingPackets(assigned, scope, prefix+part.ID, q.AgentCalls(job), Phases["reviewer"], savedRows, savedPages)
		}
		for len(pending) > 0 {
			packet := pending[0]
			pending = pending[1:]
			assigned, scope, partID := packet.Rows, packet.Scope, packet.PartID
			if len(assigned) == 0 && prefix == "" {
				// Часть без строк ВОР (титульные/технологические листы): вызов
				// модели на 0 строк тратил 3–20 минут на пакет впустую. Покрытие
				// страниц фиксируется программно со статусом no_work.
				cov := pyx.L{}
				for _, sAny := range scope {
					sm, _ := sAny.(pyx.M)
					if sm == nil {
						continue
					}
					k := pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}
					if savedPages[k] {
						continue
					}
					cov = append(cov, pyx.M{"fileId": k.FileID, "page": k.Page, "status": "no_work",
						"reason": "Страница без назначенных строк ВОР — покрытие подтверждено программно"})
					savedPages[k] = true
				}
				if len(cov) > 0 {
					*reviews = append(*reviews, pyx.M{
						"partId": partID, "rowScope": pyx.L{}, "rowChecks": pyx.L{}, "entityChecks": pyx.L{},
						"coverage": cov, "unknowns": pyx.L{}, "ruleChecks": pyx.L{}, "findingChecks": pyx.L{},
						"summary": "Страницы без назначенных строк ВОР проверены программно",
					})
					checkpointAfterPersist(job)
				}
				continue
			}
			var existing pyx.M
			for _, c := range q.AgentCalls(job) {
				if pyx.GetS(c, "phase") == Phases["reviewer"]+".three."+partID {
					existing = c
					break
				}
			}
			packed := ShouldPack(existing)
			entityIDs := map[string]bool{}
			for _, r := range assigned {
				for _, id := range pyx.GetL(r, "entityIds") {
					entityIDs[pyx.Str(id)] = true
				}
				if qb := pyx.GetM(r, "projectQuantityBinding"); qb != nil && pyx.GetS(qb, "entityId") != "" {
					entityIDs[pyx.GetS(qb, "entityId")] = true
				}
			}
			var relevantConstraints []pyx.M
			for _, c := range pyx.GetL(state, "constraints") {
				cm := c.(pyx.M)
				affected := pyx.GetL(cm, "affectedObjectIds")
				match := len(affected) == 0
				for _, r := range assigned {
					if containsStrL(pyx.ToStrList(pyx.Get(r, "constraintRefs")), pyx.GetS(cm, "id")) {
						match = true
					}
					for _, a := range affected {
						if pyx.Str(a) == pyx.GetS(r, "objectId") || containsStrL(pyx.ToStrList(pyx.Get(r, "entityIds")), pyx.Str(a)) {
							match = true
						}
					}
				}
				if match {
					relevantConstraints = append(relevantConstraints, cm)
				}
			}
			approvalIDs := map[string]bool{}
			for _, r := range assigned {
				if id := pyx.GetS(r, "designerApprovalRef"); id != "" {
					approvalIDs[id] = true
				}
			}
			originals := pyx.L{}
			originals = append(originals, scope...)
			for _, r := range assigned {
				originals = append(originals, pyx.GetL(r, "sourceRefs")...)
			}
			for _, e := range pyx.GetL(state, "entities") {
				em := e.(pyx.M)
				if entityIDs[pyx.GetS(em, "id")] {
					originals = append(originals, pyx.GetL(em, "sourceRefs")...)
				}
			}
			for _, c := range relevantConstraints {
				originals = append(originals, pyx.GetL(c, "sourceRefs")...)
			}
			for _, d := range pyx.GetL(state, "documents") {
				dm := d.(pyx.M)
				if approvalIDs[pyx.GetS(dm, "id")] {
					originals = append(originals, pyx.GetL(dm, "sourceRefs")...)
				}
			}
			originals = uniqueRefs(originals)
			hashes := pyx.M{}
			for _, r := range assigned {
				dep := Dependencies(manifest, state, r, sourceContext, output)
				h, err := RowContextSha256(r, dep)
				if err != nil {
					panic(err)
				}
				hashes[pyx.GetS(r, "id")] = h
			}
			data := providerStateFor(q, job, runner, "reviewer", partID, state)
			for k, v := range sourceContext {
				data[k] = v
			}
			data["entities"] = toAnyListOfM(SourceNameContextFacts(state))
			data["rows"] = toAnyListOfM(assigned)
			calcRows := pyx.L{}
			for _, r := range assigned {
				calcRows = append(calcRows, calculated[pyx.GetS(r, "id")])
			}
			data["calculatedRows"] = calcRows
			data["rowContextHashes"] = hashes
			data["formulaResearch"] = pyx.Get(output, "formulaResearch")
			findings := pyx.L{}
			for _, f := range pyx.GetL(output, "findings") {
				fm := f.(pyx.M)
				for _, r := range assigned {
					if containsStrL(pyx.ToStrList(pyx.Get(fm, "rowIds")), pyx.GetS(r, "id")) {
						findings = append(findings, fm)
						break
					}
				}
			}
			data["findings"] = findings
			data["referenceResolution"] = pyx.Get(output, "referenceResolution")
			data["clarifications"] = pyx.Get(manifest, "clarifications")
			if pyx.Get(manifest, "quantityAccountingPolicy") != nil {
				var contexts []pyx.M
				for _, r := range assigned {
					if pyx.GetM(r, "quantityAccounting") != nil {
						contexts = append(contexts, vor.RelatedQuantityRows(output, pyx.GetS(r, "id")))
					}
				}
				unique := map[string]any{}
				for _, c := range contexts {
					unique[Digest(c)] = c
				}
				ctxList := pyx.L{}
				for _, k := range sortedKeys(unique) {
					ctxList = append(ctxList, unique[k])
				}
				data["quantityAccountingContext"] = ctxList
				selectedIDs := map[string]bool{}
				for _, r := range assigned {
					selectedIDs[pyx.GetS(r, "id")] = true
				}
				scopeKeys := map[pyx.RefKey]bool{}
				for _, s := range scope {
					sm := s.(pyx.M)
					scopeKeys[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
				}
				decisionContext := pyx.L{}
				for _, d := range pyx.GetL(output, "projectQuantityDecisions") {
					dm := d.(pyx.M)
					hit := false
					for _, rid := range pyx.GetL(dm, "rowIds") {
						if selectedIDs[pyx.Str(rid)] {
							hit = true
						}
					}
					for _, s := range pyx.GetL(dm, "sourceRefs") {
						sm := s.(pyx.M)
						if scopeKeys[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] {
							hit = true
						}
					}
					if hit {
						decisionContext = append(decisionContext, pyx.DeepCopy(dm))
					}
				}
				data["projectQuantityDecisionContext"] = decisionContext
				for _, c := range contexts {
					for _, rowAny := range pyx.GetL(c, "rows") {
						row := rowAny.(pyx.M)
						if qa := pyx.GetM(row, "quantityAccounting"); qa != nil {
							originals = append(originals, pyx.GetL(qa, "sourceRefs")...)
						}
					}
				}
				for _, d := range decisionContext {
					originals = append(originals, pyx.GetL(d.(pyx.M), "sourceRefs")...)
				}
				originals = uniqueRefs(originals)
			}
			aux := vor.CoordinationAuxiliary(output)
			if len(aux) > 0 {
				selectedIDs := map[string]bool{}
				objectIDs := map[string]bool{}
				for _, r := range assigned {
					selectedIDs[pyx.GetS(r, "id")] = true
					objectIDs[pyx.GetS(r, "objectId")] = true
				}
				reviewedAncillary := map[string]bool{}
				for _, review := range *reviews {
					for _, c := range pyx.GetL(review, "ancillaryReviews") {
						if cm, ok := c.(pyx.M); ok {
							reviewedAncillary[pyx.GetS(cm, "id")] = true
						}
					}
				}
				scoped := pyx.M{}
				for _, k := range []string{"sectionLinks", "ancillaryChecks"} {
					var kept pyx.L
					for _, gAny := range pyx.GetL(aux, k) {
						gm, ok := gAny.(pyx.M)
						if !ok {
							continue
						}
						keep := false
						if k == "sectionLinks" {
							for _, t := range vor.CoordinationTargets(gm) {
								if selectedIDs[t] {
									keep = true
								}
							}
						} else {
							for _, id := range pyx.GetL(gm, "rowIds") {
								if selectedIDs[pyx.Str(id)] {
									keep = true
								}
							}
							if !keep {
								if pyx.GetS(gm, "scope") == "project" {
									if !reviewedAncillary[pyx.GetS(gm, "id")] {
										keep = true
									}
								} else if pyx.GetS(gm, "scope") == "objects" {
									for _, oid := range pyx.GetL(gm, "objectIds") {
										if objectIDs[pyx.Str(oid)] {
											keep = true
										}
									}
								}
							}
						}
						if keep {
							kept = append(kept, gm)
						}
					}
					scoped[k] = kept
				}
				required := pyx.L{}
				required = append(required, originals...)
				for _, values := range scoped {
					for _, g := range values.(pyx.L) {
						required = append(required, pyx.GetL(g.(pyx.M), "sourceRefs")...)
					}
				}
				required = uniqueRefs(required)
				if len(required) <= 100 {
					originals = required
				}
				data["coordinationAuxiliary"] = scoped
				var coordRows pyx.L
				for _, r := range rows {
					for _, g := range pyx.GetL(scoped, "sectionLinks") {
						hit := false
						for _, t := range vor.CoordinationTargets(g.(pyx.M)) {
							if t == pyx.GetS(r, "id") {
								hit = true
							}
						}
						if hit {
							coordRows = append(coordRows, r)
							break
						}
					}
				}
				data["coordinationRows"] = coordRows
			}
			if plan := ReviewerPlan(EvidenceReview(output, toMList(pyx.GetL(state, "entities")),
				append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...), nil, nil),
				rowIDsOf(assigned)); plan != nil {
				data["engineeringEvidencePlan"] = plan
				related := map[string]bool{}
				for _, g := range pyx.GetL(plan, "objectGroups") {
					for _, rid := range pyx.GetL(g.(pyx.M), "rowIds") {
						related[pyx.Str(rid)] = true
					}
				}
				assignedIDs := map[string]bool{}
				for _, r := range assigned {
					assignedIDs[pyx.GetS(r, "id")] = true
				}
				relatedRows := pyx.L{}
				for _, r := range rows {
					if related[pyx.GetS(r, "id")] && !assignedIDs[pyx.GetS(r, "id")] {
						relatedRows = append(relatedRows, r)
					}
				}
				data["relatedObjectRows"] = relatedRows
				extra := pyx.L{}
				for _, g := range pyx.GetL(plan, "objectGroups") {
					extra = append(extra, pyx.GetL(g.(pyx.M), "sourceRefs")...)
				}
				for _, source := range evidenceRefs(extra) {
					sm := source.(pyx.M)
					if len(originals) < 100 && !containsRefKey(originals, pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}) {
						originals = append(originals, source)
					}
				}
			}
			if AutonomyEnabled(manifest) {
				available := map[pyx.RefKey]bool{}
				for _, r := range originals {
					if rm, ok := r.(pyx.M); ok {
						available[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
					}
				}
				allQuestionsList, _ := QuestionUnion(append(append(toMList(pyx.GetL(state, "unknowns")), toMList(pyx.GetL(output, "unknowns"))...), numericQuestions()...))
				questionsForResolution := pyx.L{}
				for _, q := range toMList(allQuestionsList) {
					for _, s := range pyx.GetL(q, "checkedSourceRefs") {
						if sm, ok := s.(pyx.M); ok && available[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] {
							questionsForResolution = append(questionsForResolution, q)
							break
						}
					}
				}
				data["questionsForResolution"] = questionsForResolution
				measurements := pyx.L{}
				for _, m := range pyx.GetL(AutonomousMeasurements(runner, state, rows), "measurements") {
					mm := m.(pyx.M)
					all := true
					for _, s := range pyx.GetL(mm, "sourceRefs") {
						if sm, ok := s.(pyx.M); ok && !available[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] {
							all = false
						}
					}
					if all {
						measurements = append(measurements, mm)
					}
				}
				data["autonomousMeasurements"] = measurements
			}
			originals = capReviewerOriginals(originals, scope, maxReviewerOriginalPages)
			if packed {
				if rData, rScope, rOriginals := RestorePacket(existing, data, scope, originals); rData != nil {
					data, scope, originals = rData, rScope, rOriginals
				} else {
					data = PackedData(data, scope, originals, PackingVersion(existing))
					extra := pyx.L{}
					for _, e := range pyx.GetL(data, "entities") {
						extra = append(extra, pyx.GetL(e.(pyx.M), "sourceRefs")...)
					}
					for _, r := range append(append(pyx.L{}, pyx.GetL(data, "relatedObjectRows")...), pyx.GetL(data, "coordinationRows")...) {
						extra = append(extra, pyx.GetL(r.(pyx.M), "sourceRefs")...)
					}
					for _, c := range pyx.GetL(data, "constraints") {
						extra = append(extra, pyx.GetL(c.(pyx.M), "sourceRefs")...)
					}
					originals = capReviewerOriginals(uniqueRefs(append(originals, extra...)), scope, maxReviewerOriginalPages)
					pyx.GetM(data, "contextPacking")["originalPages"] = sortedPagePairs(reviewerPages(originals))
				}
			}
			var wire, receipt pyx.M
			callErr := func() (err any) {
				defer func() { err = recover() }()
				wire, receipt = runner.Call("reviewer", partID, scope, originals, data)
				return nil
			}()
			if callErr != nil {
				if _, ok := callErr.(*RequestPrepared); ok {
					if job["_reviewer_request_preflight"] == nil {
						panic(callErr)
					}
					continue
				}
				if pl, ok := callErr.(*processing.ProcessingLimit); ok {
					paid := false
					for _, c := range q.AgentCalls(job) {
						if pyx.GetS(c, "phase") == Phases["reviewer"]+".three."+partID {
							paid = true
							break
						}
					}
					if !packed || !ReviewerLocalLimits[pl.Code] || paid {
						panic(callErr)
					}
					children := SplitPacket(assigned, scope, partID)
					if len(children) > 0 {
						pending = append(children, pending...)
					} else {
						pendingLimits = append(pendingLimits, pyx.M{"partId": partID,
							"rowIds": stringsToAnyIface(rowIDsOf(assigned)), "scopePages": pyx.DeepCopyL(scope),
							"code": pl.Code, "newCallStarted": false})
					}
					continue
				}
				panic(callErr)
			}
			persist("reviewer", partID, wire, receipt)
			rowScope := pyx.L{}
			for _, r := range assigned {
				rowScope = append(rowScope, pyx.Get(r, "id"))
			}
			review := pyx.M{}
			for k, v := range pyx.GetM(wire, "outputs") {
				review[k] = v
			}
			review["partId"] = partID
			review["rowScope"] = rowScope
			*reviews = append(*reviews, review)
			checkpointAfterPersist(job)
		}
	}
	if job["_reviewer_request_preflight"] != nil {
		job["_reviewer_preflight_limits"] = pendingLimits
		panic(&PreviewComplete{})
	}
	if len(pendingLimits) > 0 {
		log.Printf("reviewer_packet_size_limit packets=%s", canonjson.MustCanonical(pendingLimits))
		err := processing.NewLimit("executor_context_size_limit", nil, nil, "reviewer")
		err.Diagnostic = pyx.M{"role": "reviewer", "code": "reviewer_packet_size_limit",
			"packets": pendingLimits, "newCallStarted": false,
			"message": "Single dependency group exceeds the request budget; other packets were retained."}
		panic(err)
	}
}

func checkpointAfterPersist(job pyx.M) {
	// checkpoint вызывается вызывающим кодом через hook; здесь — no-op,
	// т.к. в базовом пути checkpoint вызывается из Execute после review_packets.
}

func providerStateFor(q Queue, job pyx.M, runner *RoleExecutor, role, partID string, state pyx.M) pyx.M {
	runner.RequireSavedCall(role, partID)
	data := pyx.M{}
	for k, v := range state {
		data[k] = v
	}
	for _, k := range []string{"readingEvidence", "_pendingEngineeringAnswers", "unappliedAnswers", "dimensionAudit"} {
		delete(data, k)
	}
	return data
}

func stagesToReviews(stages pyx.L) pyx.L {
	out := pyx.L{}
	for _, s := range stages {
		sm := s.(pyx.M)
		review := pyx.M{}
		for k, v := range pyx.GetM(sm, "artifact") {
			if k != "outputs" {
				review[k] = v
			}
		}
		for k, v := range pyx.GetM(pyx.GetM(sm, "artifact"), "outputs") {
			review[k] = v
		}
		review["partId"] = pyx.Get(sm, "partId")
		review["rowScope"] = pyx.L{}
		out = append(out, review)
	}
	return out
}

func reviewsAny(reviews []pyx.M) pyx.L {
	out := pyx.L{}
	for _, r := range reviews {
		out = append(out, r)
	}
	return out
}

func reviews0(reviews []pyx.M) pyx.M {
	if len(reviews) == 0 {
		return pyx.M{}
	}
	return reviews[0]
}

func toSet(in []string) map[string]bool {
	out := map[string]bool{}
	for _, s := range in {
		out[s] = true
	}
	return out
}

func itoa2(n int) string {
	if n == 0 {
		return "0"
	}
	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}
	return out
}

// ---- execution outcome (queue boundary) ----

// ExecutionOutcomeStore — интерфейс для сохранения итога (порт Queue.execution_outcome/save).
type ExecutionOutcomeStore interface {
	ExecutionOutcome(job pyx.M) pyx.M
	SaveExecutionOutcome(job pyx.M, outcome pyx.M) error
	SaveStageArtifact(job pyx.M, stage string, artifact, validation pyx.M) error
}

// executionOutcome — чтение сохранённого итога (nil если очередь не хранит).
func executionOutcome(q Queue, job pyx.M) pyx.M {
	if store, ok := q.(ExecutionOutcomeStore); ok {
		return store.ExecutionOutcome(job)
	}
	return nil
}

func saveExecutionOutcome(q Queue, job pyx.M, outcome pyx.M) {
	if store, ok := q.(ExecutionOutcomeStore); ok {
		_ = store.SaveExecutionOutcome(job, outcome)
	}
}

func saveStageArtifact(q Queue, job pyx.M, stage string, artifact, validation pyx.M) {
	if store, ok := q.(ExecutionOutcomeStore); ok {
		_ = store.SaveStageArtifact(job, stage, artifact, validation)
	}
}

var _ = prep.PageReadingPolicy

func rowIDsOf(rows []pyx.M) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, pyx.GetS(r, "id"))
	}
	return out
}

func containsRefKey(refs pyx.L, key pyx.RefKey) bool {
	for _, r := range refs {
		if rm, ok := r.(pyx.M); ok &&
			(pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))} == key) {
			return true
		}
	}
	return false
}
