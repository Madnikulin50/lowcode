// Порт three_agent_continuation.py: областное продолжение с неизменяемых
// контрольных точек трёх ролей. Coordination/autonomy/normative-ветки
// опущены (политики отсутствуют в манифестах).
package three

import (
	"fmt"
	"sort"

	"github.com/madnikulin50/lowcode/agents/pto/internal/assumptions"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// ContinuationVersion — порт VERSION.
const ContinuationVersion = "INZH-THREE-CONTINUATION-2026.10-29.1"

// ContinuationRegistries — порт REGISTRIES.
var ContinuationRegistries = []string{"calculationTemplates", "referenceCatalogue", "resourceNorms", "objectProvisions"}

// allRefs — порт refs(): все {fileId,page:int} dicts в значении.
func allRefs(value any) []pyx.M {
	var out []pyx.M
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case pyx.M:
			if _, ok := t["fileId"].(string); ok {
				if pyx.IsNumber(t["page"]) {
					out = append(out, t)
				}
			}
			for _, child := range t {
				walk(child)
			}
		case []any:
			for _, child := range t {
				walk(child)
			}
		}
	}
	walk(value)
	return out
}

// pageIndex — порт page_index.
func pageIndex(prepared pyx.M) map[pyx.RefKey]string {
	out := map[pyx.RefKey]string{}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm, _ := p.(pyx.M)
		if pm != nil {
			out[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pyx.GetS(pm, "pagePdfSha256")
		}
	}
	return out
}

// answerAffects — порт answer_affects.
func answerAffects(answer pyx.M, row pyx.M) bool {
	impact := pyx.GetM(answer, "impact")
	if pyx.GetS(impact, "kind") == "technical" {
		return false
	}
	fields := map[[2]string]bool{}
	for _, b := range pyx.GetL(impact, "parameterBindings") {
		bm, _ := b.(pyx.M)
		if bm != nil {
			fields[[2]string{pyx.GetS(bm, "entityId"), pyx.GetS(bm, "field")}] = true
		}
	}
	if len(fields) > 0 {
		for _, b := range vorBindings(row) {
			if fields[b] {
				return true
			}
		}
		for _, id := range pyx.GetL(impact, "rowIds") {
			if pyx.Str(id) == pyx.GetS(row, "id") {
				return true
			}
		}
		return false
	}
	if containsStrL(pyx.ToStrList(pyx.Get(impact, "rowIds")), pyx.GetS(row, "id")) {
		return true
	}
	rowEntities := map[string]bool{}
	for _, e := range pyx.GetL(row, "entityIds") {
		rowEntities[pyx.Str(e)] = true
	}
	for _, e := range pyx.GetL(impact, "entityIds") {
		if rowEntities[pyx.Str(e)] {
			return true
		}
	}
	return len(pyx.GetL(impact, "rowIds")) == 0 && len(pyx.GetL(impact, "entityIds")) == 0
}

func vorBindings(row pyx.M) [][2]string {
	return RowBindings(row)
}

// RuleDependencies — порт rule_dependencies.
func RuleDependencies(manifest pyx.M) pyx.M {
	completion := pyx.M{}
	if vorEnabledShim(manifest) {
		completion["__project_quantities__"] = Digest(vorPOLICYShim())
	}
	if vorAccountingEnabledShim(manifest) {
		completion["__quantity_accounting__"] = Digest(vorAccountingPOLICYShim())
	}
	out := pyx.M{}
	for _, role := range []string{"reader", "composer", "reviewer"} {
		rules := pyx.M{}
		for k, v := range completion {
			rules[k] = v
		}
		for _, r := range RoleRules(role, manifest) {
			rm := r.(pyx.M)
			rules[pyx.GetS(rm, "id")] = Digest(rm)
		}
		rules["__instructions__"] = Digest(Instructions(role))
		rules["__tools__"] = Digest(referenceSearchInstructions(role))
		out[role] = rules
	}
	return out
}

func vorEnabledShim(manifest pyx.M) bool {
	return pyx.Get(manifest, "projectQuantityPolicy") != nil
}

func vorPOLICYShim() pyx.M {
	return pyx.M{"version": "INZH-PROJECT-QUANTITIES-2026.11-06.1", "mode": "explicit_source_assignment"}
}

func vorAccountingEnabledShim(manifest pyx.M) bool {
	return pyx.Get(manifest, "quantityAccountingPolicy") != nil
}

func vorAccountingPOLICYShim() pyx.M {
	return pyx.M{"version": "INZH-QUANTITY-ACCOUNTING-2026.11-06.1", "mode": "coverage_and_single_count"}
}

func vorRelatedShim(output pyx.M, rowID string) pyx.M {
	return vor.RelatedQuantityRows(output, rowID)
}

func referenceSearchInstructions(role string) any {
	for _, r := range pyx.GetL(LoadContract(), "roles") {
		rm := r.(pyx.M)
		if pyx.GetS(rm, "id") == role {
			return pyx.Get(rm, "referenceSearchInstructions")
		}
	}
	return nil
}

// ContinuationPinDbg — экспорт ContinuationPin для тестов.
func ContinuationPinDbg(manifest pyx.M, prepared pyx.M, outcome pyx.M) pyx.M {
	return ContinuationPin(manifest, prepared, outcome)
}

// ContinuationPin — порт pin.
func ContinuationPin(manifest pyx.M, prepared pyx.M, outcome pyx.M) pyx.M {
	return pyx.M{"version": ContinuationVersion,
		"sourceManifestSha256":    Digest(manifest),
		"sourcePreparationSha256": Digest(prepared),
		"sourceOutcomeSha256":     Digest(outcome)}
}

// projection — порт projection (консервативные явные зависимости строки).
func projection(manifest pyx.M, prepared pyx.M, result pyx.M, row pyx.M) pyx.M {
	fields := RowBindings(row)
	ids := map[string]bool{}
	for _, e := range pyx.GetL(row, "entityIds") {
		ids[pyx.Str(e)] = true
	}
	for _, b := range fields {
		ids[b[0]] = true
	}
	var entities []pyx.M
	for _, eAny := range pyx.GetL(result, "effectiveFacts") {
		e, _ := eAny.(pyx.M)
		if e == nil || !ids[pyx.GetS(e, "id")] {
			continue
		}
		selected := map[string]bool{}
		for _, b := range fields {
			if b[0] == pyx.GetS(e, "id") {
				selected[b[1]] = true
			}
		}
		item := pyx.M{}
		for k, v := range e {
			if k != "values" && k != "clarificationSources" {
				item[k] = pyx.DeepCopy(v)
			}
		}
		values := pyx.M{}
		for k, v := range pyx.GetM(e, "values") {
			if len(selected) == 0 || selected[k] {
				values[k] = v
			}
		}
		item["values"] = values
		clarified := pyx.M{}
		for k, v := range pyx.GetM(e, "clarificationSources") {
			if len(selected) == 0 || selected[k] {
				clarified[k] = v
			}
		}
		item["clarificationSources"] = clarified
		entities = append(entities, item)
	}
	sort.Slice(entities, func(i, j int) bool { return pyx.GetS(entities[i], "id") < pyx.GetS(entities[j], "id") })
	var constraints []pyx.M
	rowObject := pyx.GetS(row, "objectId")
	for _, c := range pyx.GetL(result, "constraints") {
		cm, _ := c.(pyx.M)
		if cm == nil {
			continue
		}
		inRefs := false
		for _, id := range pyx.GetL(row, "constraintRefs") {
			if pyx.Str(id) == pyx.GetS(cm, "id") {
				inRefs = true
			}
		}
		affected := pyx.GetL(cm, "affectedObjectIds")
		overlap := len(affected) == 0
		for _, a := range affected {
			if pyx.Str(a) == rowObject || ids[pyx.Str(a)] {
				overlap = true
			}
		}
		if inRefs || overlap {
			constraints = append(constraints, cm)
		}
	}
	sort.Slice(constraints, func(i, j int) bool { return pyx.GetS(constraints[i], "id") < pyx.GetS(constraints[j], "id") })
	brief := pyx.GetM(result, "projectBrief")
	var approvals []pyx.M
	for _, d := range pyx.GetL(brief, "documents") {
		dm, _ := d.(pyx.M)
		if dm != nil && pyx.GetS(dm, "id") == pyx.GetS(row, "designerApprovalRef") {
			approvals = append(approvals, pyx.DeepCopyM(dm))
		}
	}
	sort.Slice(approvals, func(i, j int) bool { return pyx.GetS(approvals[i], "id") < pyx.GetS(approvals[j], "id") })
	assignment := pyx.DeepCopyL(pyx.GetL(brief, "assignmentFacts"))
	sort.Slice(assignment, func(i, j int) bool {
		return canonjson.MustCanonical(assignment[i]) < canonjson.MustCanonical(assignment[j])
	})
	var documents []pyx.M
	for _, d := range pyx.GetL(brief, "documents") {
		dm, _ := d.(pyx.M)
		if dm != nil && pyx.GetS(dm, "type") == "tz" {
			documents = append(documents, pyx.DeepCopyM(dm))
		}
	}
	sort.Slice(documents, func(i, j int) bool { return pyx.GetS(documents[i], "id") < pyx.GetS(documents[j], "id") })
	comments := pyx.DeepCopyL(pyx.GetL(result, "pdComments"))
	sort.Slice(comments, func(i, j int) bool { return pyx.GetS(comments[i].(pyx.M), "id") < pyx.GetS(comments[j].(pyx.M), "id") })
	aux := vor.CoordinationRelated(pyx.GetM(pyx.GetM(result, "cabinetProof"), "composerAuxiliary"), pyx.GetS(row, "id"), row)
	usedPages := map[pyx.RefKey]bool{}
	for _, r := range allRefs(pyx.L{row, pyx.L{}, constraints, approvals, assignment, documents, comments, aux}) {
		usedPages[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}] = true
	}
	for _, e := range entities {
		for _, r := range allRefs(e) {
			usedPages[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}] = true
		}
	}
	pages := pageIndex(prepared)
	pageList := []pyx.RefKey{}
	for k := range usedPages {
		pageList = append(pageList, k)
	}
	sort.Slice(pageList, func(i, j int) bool {
		if pageList[i].FileID != pageList[j].FileID {
			return pageList[i].FileID < pageList[j].FileID
		}
		return pageList[i].Page < pageList[j].Page
	})
	pageEntries := pyx.L{}
	for _, k := range pageList {
		pageEntries = append(pageEntries, pyx.M{"fileId": k.FileID, "page": k.Page, "sha256": pages[k]})
	}
	var answers []pyx.M
	for _, a := range pyx.GetL(manifest, "clarifications") {
		am, _ := a.(pyx.M)
		if am != nil && answerAffects(am, row) {
			answers = append(answers, pyx.DeepCopyM(am))
		}
	}
	sort.Slice(answers, func(i, j int) bool { return pyx.GetS(answers[i], "id") < pyx.GetS(answers[j], "id") })
	registry := pyx.M{}
	for _, k := range ContinuationRegistries {
		registry[k] = pyx.Get(manifest, k)
	}
	value := pyx.M{"row": row, "facts": toAnyListOfM(entities), "constraints": toAnyListOfM(constraints),
		"approvals": toAnyListOfM(approvals), "assignmentFacts": assignment,
		"assignmentDocuments": toAnyListOfM(documents), "pdComments": comments,
		"pages": pageEntries, "answers": toAnyListOfM(answers),
		"rules":       pyx.Get(pyx.GetM(result, "ruleDependencies"), "reviewer"),
		"methodology": pyx.Get(manifest, "methodology"), "projectContext": pyx.Get(manifest, "projectContext"),
		"registry":         registry,
		"sourceSelections": pyx.Get(pyx.GetM(result, "cabinetProof"), "sourceSelections")}
	if len(aux) > 0 {
		value["composerAuxiliary"] = aux
	}
	if pyx.Get(manifest, "quantityAccountingPolicy") != nil {
		value["quantityAccountingContext"] = vorRelatedShim(pyx.M{"rows": pyx.Get(pyx.GetM(result, "cabinetProof"), "composerRows"),
			"projectQuantityDecisions": pyx.Get(pyx.GetM(result, "cabinetProof"), "projectQuantityDecisions")}, pyx.GetS(row, "id"))
	}
	return value
}

// Continuation — порт Continuation.
type Continuation struct {
	Source         pyx.M
	Parent         pyx.M
	Prepared       pyx.M
	Outcome        pyx.M
	Manifest       pyx.M
	Current        pyx.M
	Rules          pyx.M
	OldRules       pyx.M
	RuleChanges    []string
	ChangedPages   map[pyx.RefKey]bool
	ChangedFiles   map[string]bool
	BroadChanges   []string
	OldRows        pyx.L
	OldOutput      pyx.M
	ReadParts      []processing.Part
	ReaderReused   []string
	BaseState      pyx.M
	ReusedReviews  pyx.L
	ReusedRows     pyx.L
	ReusedCoverage pyx.L
	ComposerRows   []string
	Withdrawn      []string
	Scope          pyx.M
	GlobalReasons  []string
	NewEntities    []string
	NeedsComposer  bool
	readerParts    []processing.Part
}

// NewContinuation — порт Continuation.__init__.
func NewContinuation(source pyx.M, manifest pyx.M, prepared pyx.M) *Continuation {
	c := &Continuation{Source: pyx.DeepCopyM(source)}
	c.Parent = pyx.GetM(c.Source, "manifest")
	c.Prepared = pyx.GetM(c.Source, "prepared")
	c.Outcome = pyx.GetM(c.Source, "outcome")
	c.Manifest = manifest
	c.Current = prepared
	resume := pyx.GetM(manifest, "resume")
	if canonjson.MustCanonical(pyx.Get(resume, "threeAgent")) != canonjson.MustCanonical(ContinuationPin(c.Parent, c.Prepared, c.Outcome)) {
		panic(rb("three_agent_continuation_source_changed"))
	}
	if pyx.GetS(resume, "parentJobId") != pyx.GetS(c.Parent, "jobId") || pyx.GetS(manifest, "jobId") == pyx.GetS(c.Parent, "jobId") {
		panic(rb("three_agent_continuation_identity_invalid"))
	}
	for _, k := range []string{"id", "title", "projectId", "discipline"} {
		if canonjson.MustCanonical(pyx.Get(pyx.GetM(c.Parent, "kit"), k)) != canonjson.MustCanonical(pyx.Get(pyx.GetM(manifest, "kit"), k)) {
			panic(rb("three_agent_continuation_scope_changed"))
		}
	}
	if !Enabled(c.Parent) {
		panic(rb("three_agent_continuation_requires_three_checkpoint"))
	}
	r := pyx.GetM(c.Outcome, "result")
	if pyx.GetS(c.Outcome, "contract") != ExecutionContract || pyx.GetS(c.Prepared, "status") != "prepared" {
		panic(rb("three_agent_continuation_checkpoint_invalid"))
	}
	if canonjson.MustCanonical(pyx.Get(r, "threeAgentPolicy")) != canonjson.MustCanonical(Policy()) ||
		pyx.GetS(r, "artifactSha256") != Digest(stripSHA(r)) {
		panic(rb("three_agent_continuation_result_invalid"))
	}
	for _, stageAny := range pyx.GetL(c.Outcome, "stages") {
		stage := stageAny.(pyx.M)
		v := pyx.GetM(stage, "validation")
		if pyx.Get(v, "passed") != true || pyx.GetS(v, "artifactSha256") != Digest(pyx.Get(stage, "artifact")) ||
			pyx.GetS(pyx.GetM(v, "receipt"), "artifactSha256") != Digest(pyx.Get(stage, "artifact")) {
			panic(rb("three_agent_continuation_stage_invalid"))
		}
	}
	parentPages := pageIndex(c.Prepared)
	proofPages := pyx.GetL(pyx.GetM(r, "cabinetProof"), "pages")
	if len(parentPages) != len(proofPages) {
		panic(rb("three_agent_continuation_pages_invalid"))
	}
	for _, p := range proofPages {
		pm, _ := p.(pyx.M)
		if pm == nil || parentPages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] != pyx.GetS(pm, "pagePdfSha256") {
			panic(rb("three_agent_continuation_pages_invalid"))
		}
	}
	c.Rules = RuleDependencies(manifest)
	if pyx.Get(r, "ruleDependencies") == nil {
		panic(rb("three_agent_continuation_dependencies_missing"))
	}
	oldRules, ok := r["ruleDependencies"].(pyx.M)
	if !ok || len(oldRules) != 3 {
		panic(rb("three_agent_continuation_dependencies_missing"))
	}
	c.OldRules = oldRules
	for _, role := range []string{"reader", "composer", "reviewer"} {
		if canonjson.MustCanonical(pyx.Get(c.Rules, role)) != canonjson.MustCanonical(pyx.Get(c.OldRules, role)) {
			c.RuleChanges = append(c.RuleChanges, role)
		}
	}
	oldPages, pages := pageIndex(c.Prepared), pageIndex(prepared)
	c.ChangedPages = map[pyx.RefKey]bool{}
	for k := range oldPages {
		if oldPages[k] != pages[k] {
			c.ChangedPages[k] = true
		}
	}
	for k := range pages {
		if oldPages[k] != pages[k] {
			c.ChangedPages[k] = true
		}
	}
	c.ChangedFiles = map[string]bool{}
	for k := range c.ChangedPages {
		c.ChangedFiles[k.FileID] = true
	}
	oldFiles := map[string]pyx.M{}
	for _, f := range pyx.GetL(c.Parent, "files") {
		if fm, ok := f.(pyx.M); ok {
			oldFiles[pyx.GetS(fm, "id")] = fm
		}
	}
	files := map[string]pyx.M{}
	for _, f := range pyx.GetL(manifest, "files") {
		if fm, ok := f.(pyx.M); ok {
			files[pyx.GetS(fm, "id")] = fm
		}
	}
	for id := range oldFiles {
		if canonjson.MustCanonical(oldFiles[id]) != canonjson.MustCanonical(files[id]) {
			c.ChangedFiles[id] = true
		}
	}
	for id := range files {
		if canonjson.MustCanonical(oldFiles[id]) != canonjson.MustCanonical(files[id]) {
			c.ChangedFiles[id] = true
		}
	}
	for k := range pages {
		if c.ChangedFiles[k.FileID] && oldFiles[k.FileID] == nil {
			c.ChangedPages[k] = true
		}
	}
	ignored := map[string]bool{"jobId": true, "kit": true, "resume": true, "cabinetProtocol": true,
		"files": true, "clarifications": true, "methodology": true, "referenceResolutionAt": true,
		"threeAgentRepairPolicy": true, "threeAgentLaunch": true, "reanalysis": true, "threeAgentSavedRecovery": true}
	keySet := map[string]bool{}
	for k := range c.Parent {
		keySet[k] = true
	}
	for k := range manifest {
		keySet[k] = true
	}
	for k := range keySet {
		if !ignored[k] && canonjson.MustCanonical(pyx.Get(c.Parent, k)) != canonjson.MustCanonical(pyx.Get(manifest, k)) {
			c.BroadChanges = append(c.BroadChanges, k)
		}
	}
	sort.Strings(c.BroadChanges)
	c.OldRows = pyx.DeepCopyL(pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows"))
	c.OldOutput = c.output()
	oldPartsList := processing.Parts(c.Prepared, nil)
	oldParts := map[string]processing.Part{}
	for _, p := range oldPartsList {
		oldParts[p.ID] = p
	}
	currentParts := processing.Parts(prepared, nil)
	byScope := map[string]string{}
	for id, p := range oldParts {
		keys := []string{}
		for _, s := range p.SourceRefs {
			sm := s.(pyx.M)
			keys = append(keys, pyx.GetS(sm, "fileId")+":"+pyx.Str(pyx.Get(sm, "page")))
		}
		sort.Strings(keys)
		byScope[canonjson.MustCanonical(keys)] = id
	}
	occupied := map[string]bool{}
	for id := range oldParts {
		occupied[id] = true
	}
	readings := [][2]any{}
	for _, stageAny := range pyx.GetL(c.Outcome, "stages") {
		stage := stageAny.(pyx.M)
		if pyx.GetS(stage, "role") == "reader" {
			artifact := pyx.GetM(stage, "artifact")
			if artifact != nil {
				readings = append(readings, [2]any{pyx.Get(stage, "partId"), pyx.GetM(artifact, "outputs")})
			}
		}
	}
	rawState := MergeReadings(readings, nil)
	coverage := pyx.GetL(r, "readerCoverage")
	if coverage == nil {
		coverage = pyx.DeepCopyL(pyx.GetL(rawState, "coverage"))
	}
	readPages := map[pyx.RefKey]bool{}
	for _, ref := range coverage {
		if rm, ok := ref.(pyx.M); ok {
			readPages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	c.BaseState = pyx.M{}
	for _, pair := range [][2]string{{"entities", "sourceFacts"}, {"constraints", "constraints"}, {"pdComments", "pdComments"}} {
		c.BaseState[pair[0]] = pyx.DeepCopy(pyx.Get(r, pair[1]))
	}
	brief := pyx.GetM(r, "projectBrief")
	c.BaseState["documents"] = pyx.DeepCopy(pyx.Get(brief, "documents"))
	c.BaseState["assignmentFacts"] = pyx.DeepCopy(pyx.Get(brief, "assignmentFacts"))
	c.BaseState["coverage"] = pyx.DeepCopy(coverage)
	readerUnknowns := pyx.Get(r, "readerUnknowns")
	if readerUnknowns == nil {
		readerUnknowns = pyx.DeepCopy(pyx.Get(rawState, "unknowns"))
	}
	c.BaseState["unknowns"] = readerUnknowns
	for _, key := range []string{"sheetInventory", "sheetRegister", "sectionNeeds", "measurementPlans"} {
		if pyx.Has(rawState, key) {
			c.BaseState[key] = pyx.DeepCopy(pyx.Get(rawState, key))
		}
	}
	c.ReaderReused = []string{}
	for _, part := range currentParts {
		keys := []string{}
		for _, s := range part.SourceRefs {
			sm := s.(pyx.M)
			keys = append(keys, pyx.GetS(sm, "fileId")+":"+pyx.Str(pyx.Get(sm, "page")))
		}
		sort.Strings(keys)
		oldID := byScope[canonjson.MustCanonical(keys)]
		if oldID != "" {
			part.ID = oldID
		} else {
			n := 1
			for occupied[sprintfPart(n)] {
				n++
			}
			part.ID = sprintfPart(n)
			occupied[part.ID] = true
		}
		reusable := oldID != "" && scopeSubset(part, readPages) && !scopeIntersectsChanged(part, c.ChangedPages) && !containsStrL(c.RuleChanges, "reader")
		if reusable {
			c.ReaderReused = append(c.ReaderReused, oldID)
		} else {
			c.ReadParts = append(c.ReadParts, part)
		}
	}
	c.readerParts = currentParts
	keptPages := map[pyx.RefKey]bool{}
	for _, part := range currentParts {
		reused := false
		for _, id := range c.ReaderReused {
			if id == part.ID {
				reused = true
			}
		}
		if !reused {
			continue
		}
		for _, s := range part.SourceRefs {
			if sm, ok := s.(pyx.M); ok {
				keptPages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
			}
		}
	}
	retained := func(record any, allowEmpty bool) bool {
		used := map[pyx.RefKey]bool{}
		for _, r := range allRefs(record) {
			used[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}] = true
		}
		if !mapSubset(used, keptPages) {
			return false
		}
		return len(used) > 0 || (allowEmpty && len(c.ReadParts) == 0 && len(c.ChangedPages) == 0)
	}
	for _, key := range []string{"entities", "constraints", "pdComments", "assignmentFacts", "unknowns"} {
		filtered := pyx.L{}
		for _, v := range pyx.GetL(c.BaseState, key) {
			if retained(v, true) {
				filtered = append(filtered, v)
			}
		}
		c.BaseState[key] = filtered
	}
	for _, key := range []string{"sheetInventory", "sheetRegister", "sectionNeeds"} {
		if !pyx.Has(c.BaseState, key) {
			continue
		}
		filtered := pyx.L{}
		for _, v := range pyx.GetL(c.BaseState, key) {
			if retained(v, false) {
				filtered = append(filtered, v)
			}
		}
		c.BaseState[key] = filtered
	}
	if pyx.Has(c.BaseState, "measurementPlans") {
		filtered := pyx.L{}
		for _, v := range pyx.GetL(c.BaseState, "measurementPlans") {
			if vm, ok := v.(pyx.M); ok && keptPages[pyx.RefKey{FileID: pyx.GetS(vm, "fileId"), Page: pyx.Num(pyx.Get(vm, "page"))}] {
				filtered = append(filtered, v)
			}
		}
		c.BaseState["measurementPlans"] = filtered
	}
	changedContentFiles := map[string]bool{}
	for k := range c.ChangedPages {
		changedContentFiles[k.FileID] = true
	}
	documents := pyx.L{}
	for _, d := range pyx.GetL(c.BaseState, "documents") {
		dm, _ := d.(pyx.M)
		if debugPTO && dm != nil {
			usedDbg := map[pyx.RefKey]bool{}
			for _, r := range allRefs(d) {
				usedDbg[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}] = true
			}
			fmt.Println("PTO CONT doc", pyx.GetS(dm, "id"), "used:", len(usedDbg), "kept:", len(keptPages), "subset:", mapSubset(usedDbg, keptPages), "changedFile:", changedContentFiles[pyx.GetS(dm, "fileId")])
		}
		if dm != nil && !changedContentFiles[pyx.GetS(dm, "fileId")] && retained(d, false) {
			documents = append(documents, d)
		}
	}
	c.BaseState["documents"] = documents
	coverageKept := pyx.L{}
	for _, p := range pyx.GetL(c.BaseState, "coverage") {
		pm, _ := p.(pyx.M)
		if pm != nil && keptPages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] {
			coverageKept = append(coverageKept, p)
		}
	}
	c.BaseState["coverage"] = coverageKept
	for _, pair := range [][2]string{{"importedProjectBrief", "projectBrief"}, {"importedInputDocuments", "inputDocuments"}} {
		if pyx.Has(r, pair[0]) {
			c.BaseState[pair[1]] = pyx.DeepCopy(pyx.Get(r, pair[0]))
		}
	}
	if pyx.GetL(r, "legacyUnknowns") != nil {
		c.BaseState["legacyUnknowns"] = pyx.DeepCopy(pyx.Get(r, "legacyUnknowns"))
	}
	c.ReusedReviews = pyx.L{}
	c.ReusedRows = pyx.L{}
	c.ReusedCoverage = pyx.L{}
	c.ComposerRows = []string{}
	c.Withdrawn = []string{}
	return c
}

func sprintfPart(n int) string {
	digits := "0000"
	s := itoa2(n)
	if len(s) >= 4 {
		return "p" + s
	}
	return "p" + digits[:4-len(s)] + s
}

func scopeSubset(part processing.Part, pages map[pyx.RefKey]bool) bool {
	for _, s := range part.SourceRefs {
		if sm, ok := s.(pyx.M); ok && !pages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] {
			return false
		}
	}
	return true
}

func scopeIntersectsChanged(part processing.Part, changed map[pyx.RefKey]bool) bool {
	for _, s := range part.SourceRefs {
		if sm, ok := s.(pyx.M); ok && changed[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] {
			return true
		}
	}
	return false
}

func mapSubset(a, b map[pyx.RefKey]bool) bool {
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// output — порт _output.
func (c *Continuation) output() pyx.M {
	r := pyx.GetM(c.Outcome, "result")
	out := pyx.M{}
	var lastComposer pyx.M
	for _, stageAny := range pyx.GetL(c.Outcome, "stages") {
		stage := stageAny.(pyx.M)
		if pyx.GetS(stage, "role") == "composer" {
			lastComposer = pyx.GetM(stage, "artifact")
		}
	}
	if lastComposer != nil {
		for k, v := range pyx.GetM(lastComposer, "outputs") {
			out[k] = v
		}
	} else {
		for _, k := range []string{"rows", "materials", "formulaResearch", "referencePlan", "findings", "workSuggestions", "unknowns", "ruleChecks"} {
			out[k] = pyx.L{}
		}
	}
	if pyx.Get(c.Manifest, "quantityAccountingPolicy") != nil {
		out["projectQuantityDecisions"] = pyx.DeepCopy(pyx.Get(pyx.GetM(r, "cabinetProof"), "projectQuantityDecisions"))
	}
	if pyx.Get(r, "composerUnknowns") != nil {
		out["unknowns"] = pyx.DeepCopy(pyx.Get(r, "composerUnknowns"))
	}
	rowsByID := map[string]string{}
	for _, rowAny := range pyx.GetL(r, "rows") {
		if row, ok := rowAny.(pyx.M); ok {
			rowsByID[pyx.GetS(row, "id")] = pyx.GetS(row, "kind")
		}
	}
	rows := pyx.L{}
	materials := pyx.L{}
	for _, rowAny := range pyx.GetL(pyx.GetM(r, "cabinetProof"), "composerRows") {
		row, ok := rowAny.(pyx.M)
		if !ok {
			continue
		}
		if rowsByID[pyx.GetS(row, "id")] == "material" {
			materials = append(materials, pyx.DeepCopy(row))
		} else {
			rows = append(rows, pyx.DeepCopy(row))
		}
	}
	out["rows"] = rows
	out["materials"] = materials
	for _, k := range []string{"formulaResearch", "referencePlan", "findings", "workSuggestions"} {
		if pyx.Has(r, k) {
			out[k] = pyx.DeepCopy(pyx.Get(r, k))
		}
	}
	if pyx.Get(r, "referenceResolution") != nil {
		out["referenceResolution"] = pyx.DeepCopy(pyx.Get(r, "referenceResolution"))
		out["internetSearch"] = pyx.DeepCopy(pyx.Get(r, "internetSearch"))
	}
	return out
}

// RetireAnsweredParameters — порт retire_answered_parameters.
func (c *Continuation) RetireAnsweredParameters(state pyx.M) {
	answers := map[string]pyx.M{}
	for _, a := range pyx.GetL(c.Manifest, "clarifications") {
		if am, ok := a.(pyx.M); ok {
			answers[pyx.GetS(am, "id")] = am
		}
	}
	answered := func(question pyx.M) bool {
		identity := pyx.M{"id": pyx.Get(question, "id"), "kind": pyx.Get(question, "kind"),
			"rows":     pyx.SortedStrings(pyx.ToStrList(pyx.Get(question, "rowIds"))),
			"bindings": pyx.DeepCopy(pyx.Get(question, "parameterBindings")),
			"refs":     pyx.DeepCopy(pyx.Get(question, "checkedSourceRefs"))}
		dbID := pyx.GetS(pyx.GetM(c.Manifest, "kit"), "id") + ":three:" + Digest(identity)[:32]
		answer := answers[pyx.GetS(question, "id")]
		if answer == nil {
			answer = answers[dbID]
		}
		if answer == nil || pyx.GetS(pyx.GetM(answer, "impact"), "kind") != "engineering" ||
			len(pyx.GetL(question, "parameterBindings")) == 0 {
			return false
		}
		for _, b := range pyx.GetL(question, "parameterBindings") {
			bm := b.(pyx.M)
			found := false
			for _, p := range pyx.GetL(state, "parameterAnswers") {
				pm, _ := p.(pyx.M)
				if pm != nil && pyx.GetS(pm, "entityId") == pyx.GetS(bm, "entityId") &&
					pyx.GetS(pm, "field") == pyx.GetS(bm, "field") &&
					pyx.GetS(pm, "questionId") == pyx.GetS(answer, "id") &&
					pyx.Str(pyx.Get(pm, "revision")) == pyx.Str(pyx.Get(answer, "revision")) {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	unknowns := pyx.L{}
	for _, q := range pyx.GetL(state, "unknowns") {
		if qm, ok := q.(pyx.M); ok && !answered(qm) {
			unknowns = append(unknowns, q)
		}
	}
	state["unknowns"] = unknowns
	oldUnknowns := pyx.L{}
	for _, q := range pyx.GetL(c.OldOutput, "unknowns") {
		if qm, ok := q.(pyx.M); ok && !answered(qm) {
			oldUnknowns = append(oldUnknowns, q)
		}
	}
	c.OldOutput["unknowns"] = oldUnknowns
}

// Composition — порт composition.
func (c *Continuation) Composition(state pyx.M) pyx.M {
	old := pyx.GetM(c.Outcome, "result")
	before := map[string]pyx.M{}
	for _, e := range pyx.GetL(old, "sourceFacts") {
		if em, ok := e.(pyx.M); ok {
			before[pyx.GetS(em, "id")] = em
		}
	}
	after := map[string]pyx.M{}
	for _, e := range pyx.GetL(state, "entities") {
		if em, ok := e.(pyx.M); ok {
			after[pyx.GetS(em, "id")] = em
		}
	}
	changed := map[string]bool{}
	for id := range before {
		if canonjson.MustCanonical(before[id]) != canonjson.MustCanonical(after[id]) {
			changed[id] = true
		}
	}
	for id := range after {
		if canonjson.MustCanonical(before[id]) != canonjson.MustCanonical(after[id]) {
			changed[id] = true
		}
	}
	globalDocs := map[string]bool{}
	for _, d := range pyx.GetL(pyx.GetM(old, "projectBrief"), "documents") {
		if dm, ok := d.(pyx.M); ok && (pyx.GetS(dm, "type") == "tz" || pyx.GetS(dm, "type") == "approval") {
			globalDocs[pyx.GetS(dm, "fileId")] = true
		}
	}
	assignmentChanged := sortedShas(pyx.GetL(pyx.GetM(old, "projectBrief"), "assignmentFacts")) != sortedShas(pyx.GetL(state, "assignmentFacts"))
	assignmentSourceChanged := false
	for _, r := range allRefs(pyx.GetL(pyx.GetM(old, "projectBrief"), "assignmentFacts")) {
		if c.ChangedPages[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}] {
			assignmentSourceChanged = true
		}
	}
	pdChanged := sortedShas(pyx.GetL(old, "pdComments")) != sortedShas(pyx.GetL(state, "pdComments"))
	oldConstraints := map[string]pyx.M{}
	for _, cnd := range pyx.GetL(old, "constraints") {
		if cm, ok := cnd.(pyx.M); ok {
			oldConstraints[pyx.GetS(cm, "id")] = cm
		}
	}
	newConstraints := map[string]pyx.M{}
	for _, cnd := range pyx.GetL(state, "constraints") {
		if cm, ok := cnd.(pyx.M); ok {
			newConstraints[pyx.GetS(cm, "id")] = cm
		}
	}
	var constraints []pyx.M
	for id := range oldConstraints {
		if canonjson.MustCanonical(oldConstraints[id]) != canonjson.MustCanonical(newConstraints[id]) {
			if oldConstraints[id] != nil {
				constraints = append(constraints, oldConstraints[id])
			}
			if newConstraints[id] != nil {
				constraints = append(constraints, newConstraints[id])
			}
		}
	}
	for id := range newConstraints {
		if _, ok := oldConstraints[id]; !ok {
			constraints = append(constraints, newConstraints[id])
		}
	}
	globalChange := assignmentChanged || assignmentSourceChanged || pdChanged || len(c.BroadChanges) > 0 ||
		containsStrL(c.RuleChanges, "composer") ||
		canonjson.MustCanonical(pyx.Get(c.Parent, "methodology")) != canonjson.MustCanonical(pyx.Get(c.Manifest, "methodology"))
	for f := range c.ChangedFiles {
		if globalDocs[f] {
			globalChange = true
		}
	}
	answersBefore := map[string]pyx.M{}
	for _, a := range pyx.GetL(c.Parent, "clarifications") {
		if am, ok := a.(pyx.M); ok {
			answersBefore[pyx.GetS(am, "id")] = am
		}
	}
	var answers []pyx.M
	for _, a := range pyx.GetL(c.Manifest, "clarifications") {
		am, ok := a.(pyx.M)
		if !ok {
			continue
		}
		if canonjson.MustCanonical(am) != canonjson.MustCanonical(answersBefore[pyx.GetS(am, "id")]) {
			answers = append(answers, am)
		}
	}
	var semanticAnswers []pyx.M
	for _, a := range answers {
		kind := pyx.GetS(pyx.GetM(a, "impact"), "kind")
		if (kind == "engineering" || kind == "vor" || kind == "documents") && pyx.Get(a, "parameterChange") == nil {
			semanticAnswers = append(semanticAnswers, a)
		}
	}
	affected := map[string]bool{}
	var oldRowsList []pyx.M
	for _, rowAny := range c.OldRows {
		if row, ok := rowAny.(pyx.M); ok {
			oldRowsList = append(oldRowsList, row)
		}
	}
	for _, row := range oldRowsList {
		if globalChange {
			affected[pyx.GetS(row, "id")] = true
			continue
		}
		rowEntities := map[string]bool{}
		for _, e := range pyx.GetL(row, "entityIds") {
			rowEntities[pyx.Str(e)] = true
		}
		hit := false
		for id := range rowEntities {
			if changed[id] {
				hit = true
			}
		}
		for _, v := range allRefs(row) {
			if c.ChangedPages[pyx.RefKey{FileID: pyx.GetS(v, "fileId"), Page: pyx.Num(pyx.Get(v, "page"))}] {
				hit = true
			}
		}
		if !hit {
			rowObj := pyx.GetS(row, "objectId")
			for _, cnd := range constraints {
				affectedList := pyx.GetL(cnd, "affectedObjectIds")
				overlap := len(affectedList) == 0
				for _, a := range affectedList {
					if pyx.Str(a) == rowObj || rowEntities[pyx.Str(a)] {
						overlap = true
					}
				}
				inRefs := false
				for _, id := range pyx.GetL(row, "constraintRefs") {
					if pyx.Str(id) == pyx.GetS(cnd, "id") {
						inRefs = true
					}
				}
				if inRefs || overlap {
					hit = true
				}
			}
		}
		if !hit {
			for _, a := range semanticAnswers {
				if answerAffects(a, row) {
					hit = true
				}
			}
		}
		if hit {
			affected[pyx.GetS(row, "id")] = true
		}
	}
	currentAnswerIDs := map[string]bool{}
	for _, q := range pyx.GetL(c.Manifest, "clarifications") {
		if qm, ok := q.(pyx.M); ok {
			currentAnswerIDs[pyx.GetS(qm, "id")] = true
		}
	}
	for _, a := range pyx.GetL(c.Parent, "clarifications") {
		am, ok := a.(pyx.M)
		if !ok || currentAnswerIDs[pyx.GetS(am, "id")] {
			continue
		}
		kind := pyx.GetS(pyx.GetM(am, "impact"), "kind")
		if (kind == "engineering" || kind == "vor" || kind == "documents") && pyx.Get(am, "parameterChange") == nil {
			for _, row := range oldRowsList {
				affected[pyx.GetS(row, "id")] = true
			}
			break
		}
	}
	affected = vor.ExpandScope(c.OldOutput, keysOf(affected))
	currentPages := pageIndex(c.Current)
	for _, row := range oldRowsList {
		withdraw := false
		if len(pyx.GetL(row, "entityIds")) > 0 {
			anyAfter := false
			for _, e := range pyx.GetL(row, "entityIds") {
				if after[pyx.Str(e)] != nil {
					anyAfter = true
				}
			}
			if !anyAfter {
				withdraw = true
			}
		}
		if len(pyx.GetL(row, "sourceRefs")) > 0 {
			anyPage := false
			for _, s := range pyx.GetL(row, "sourceRefs") {
				if sm, ok := s.(pyx.M); ok {
					if _, ok := currentPages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}]; ok {
						anyPage = true
					}
				}
			}
			if !anyPage {
				withdraw = true
			}
		}
		if withdraw {
			c.Withdrawn = append(c.Withdrawn, pyx.GetS(row, "id"))
		}
	}
	withdrawnSet := map[string]bool{}
	for _, id := range c.Withdrawn {
		withdrawnSet[id] = true
	}
	for id := range affected {
		if !withdrawnSet[id] {
			c.ComposerRows = append(c.ComposerRows, id)
		}
	}
	sort.Strings(c.ComposerRows)
	complete := true
	if v := pyx.Get(old, "compositionCompleted"); v != nil {
		complete = pyx.GetB(old, "compositionCompleted")
	} else {
		complete = len(c.OldRows) > 0
	}
	newEntities := map[string]bool{}
	for id := range after {
		if before[id] == nil {
			newEntities[id] = true
		}
	}
	if !complete {
		c.NewEntities = sortedKeys(newEntities)
	} else {
		allNew := map[string]bool{}
		for id := range after {
			if before[id] == nil {
				allNew[id] = true
			}
		}
		c.NewEntities = sortedKeys(allNew)
	}
	c.NeedsComposer = len(c.ComposerRows) > 0 || len(c.NewEntities) > 0 || !complete
	c.GlobalReasons = []string{}
	addReason := func(yes bool, text string) {
		if yes {
			c.GlobalReasons = append(c.GlobalReasons, text)
		}
	}
	addReason(assignmentChanged, "Изменилось общее задание")
	addReason(assignmentSourceChanged, "Изменился источник общего задания")
	addReason(pdChanged, "Изменились замечания к проекту")
	changedGlobalDoc := false
	for f := range c.ChangedFiles {
		if globalDocs[f] {
			changedGlobalDoc = true
		}
	}
	addReason(changedGlobalDoc, "Изменился документ задания или согласования")
	addReason(len(c.BroadChanges) > 0, "Изменились общие политики")
	addReason(containsStrL(c.RuleChanges, "composer"), "Изменились правила составителя")
	addReason(canonjson.MustCanonical(pyx.Get(c.Parent, "methodology")) != canonjson.MustCanonical(pyx.Get(c.Manifest, "methodology")), "Изменилась методика")
	targetIDs := map[string]bool{}
	for id := range changed {
		targetIDs[id] = true
	}
	for _, id := range c.NewEntities {
		targetIDs[id] = true
	}
	for _, row := range oldRowsList {
		if affected[pyx.GetS(row, "id")] {
			for _, e := range pyx.GetL(row, "entityIds") {
				targetIDs[pyx.Str(e)] = true
			}
		}
	}
	scopePages := map[pyx.RefKey]bool{}
	for _, eAny := range pyx.GetL(state, "entities") {
		e, _ := eAny.(pyx.M)
		if e == nil || !targetIDs[pyx.GetS(e, "id")] {
			continue
		}
		for _, r := range pyx.GetL(e, "sourceRefs") {
			if rm, ok := r.(pyx.M); ok {
				scopePages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
			}
		}
	}
	if globalChange {
		for k := range currentPages {
			scopePages[k] = true
		}
	} else {
		for k := range c.ChangedPages {
			if _, ok := currentPages[k]; ok {
				scopePages[k] = true
			}
		}
	}
	pageList := []pyx.RefKey{}
	for k := range scopePages {
		pageList = append(pageList, k)
	}
	sort.Slice(pageList, func(i, j int) bool {
		if pageList[i].FileID != pageList[j].FileID {
			return pageList[i].FileID < pageList[j].FileID
		}
		return pageList[i].Page < pageList[j].Page
	})
	sourcePages := pyx.L{}
	for _, k := range pageList {
		sourcePages = append(sourcePages, pyx.M{"fileId": k.FileID, "page": k.Page})
	}
	previousRows := pyx.L{}
	for _, rowAny := range c.OldRows {
		row, ok := rowAny.(pyx.M)
		if !ok {
			continue
		}
		inComposer := false
		for _, id := range c.ComposerRows {
			if id == pyx.GetS(row, "id") {
				inComposer = true
			}
		}
		if inComposer {
			previousRows = append(previousRows, row)
		}
	}
	preserved := []string{}
	for _, row := range oldRowsList {
		if !affected[pyx.GetS(row, "id")] && !withdrawnSet[pyx.GetS(row, "id")] {
			preserved = append(preserved, pyx.GetS(row, "id"))
		}
	}
	scopeEntityIDs := []string{}
	for id := range targetIDs {
		scopeEntityIDs = append(scopeEntityIDs, id)
	}
	sort.Strings(scopeEntityIDs)
	c.Scope = pyx.M{"rowIds": toAnyList(c.ComposerRows), "entityIds": toAnyList(scopeEntityIDs),
		"sourcePages": sourcePages, "previousRows": previousRows,
		"withdrawnRowIds": pyx.DeepCopy(pyx.Get(c.Outcome, "withdrawnRowIds")),
		"preservedRowIds": toAnyList(preserved)}
	if w := c.Scope["withdrawnRowIds"]; w == nil {
		c.Scope["withdrawnRowIds"] = toAnyList(c.Withdrawn)
	}
	return c.Scope
}

func keysOf(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}

func sortedShas(l pyx.L) string {
	shas := []string{}
	for _, v := range l {
		shas = append(shas, Digest(v))
	}
	sort.Strings(shas)
	return canonjson.MustCanonical(shas)
}

// Merge — порт merge (fresh=nil — использование сохранённого составления).
func (c *Continuation) Merge(fresh pyx.M) pyx.M {
	fresh = pyx.DeepCopyM(fresh)
	if fresh != nil {
		for _, group := range []string{"findings", "unknowns"} {
			referenceKeys := map[string]bool{}
			if group == "findings" {
				referenceKeys = map[string]bool{"findingId": true, "findingIds": true, "internetFindingIds": true}
			} else {
				referenceKeys = map[string]bool{"questionId": true, "questionIds": true}
			}
			oldIDs := map[string]pyx.M{}
			for _, v := range pyx.GetL(c.OldOutput, group) {
				if vm, ok := v.(pyx.M); ok {
					oldIDs[pyx.GetS(vm, "id")] = vm
				}
			}
			aliases := map[string]string{}
			for _, v := range pyx.GetL(fresh, group) {
				vm, ok := v.(pyx.M)
				if !ok {
					continue
				}
				id := pyx.GetS(vm, "id")
				if oldIDs[id] != nil && canonjson.MustCanonical(oldIDs[id]) != canonjson.MustCanonical(vm) {
					aliases[id] = "continued:" + Digest(pyx.L{pyx.Get(c.Manifest, "jobId"), group, id})[:16]
				}
			}
			if len(aliases) == 0 {
				continue
			}
			var rewrite func(value any, key string) any
			rewrite = func(value any, key string) any {
				switch t := value.(type) {
				case pyx.M:
					out := pyx.M{}
					for k, v := range t {
						out[k] = rewrite(v, k)
					}
					return out
				case []any:
					out := pyx.L{}
					for _, v := range t {
						out = append(out, rewrite(v, key))
					}
					return out
				case string:
					if referenceKeys[key] {
						if alias, ok := aliases[t]; ok {
							return alias
						}
					}
					return t
				}
				return value
			}
			fresh = rewrite(fresh, "").(pyx.M)
			for _, v := range pyx.GetL(fresh, group) {
				vm := v.(pyx.M)
				if alias, ok := aliases[pyx.GetS(vm, "id")]; ok {
					vm["id"] = alias
				}
			}
		}
	}
	old := pyx.DeepCopyM(c.OldOutput)
	removed := map[string]bool{}
	for _, id := range c.Withdrawn {
		removed[id] = true
	}
	for _, id := range c.ComposerRows {
		removed[id] = true
	}
	if fresh != nil || len(removed) > 0 || len(c.ChangedPages) > 0 {
		old["technicalSpecification"] = nil
	}
	if fresh != nil {
		returned := append(pyx.L{}, pyx.GetL(fresh, "rows")...)
		returned = append(returned, pyx.GetL(fresh, "materials")...)
		scopeIDs := map[string]bool{}
		for _, id := range pyx.ToStrList(pyx.Get(c.Scope, "entityIds")) {
			scopeIDs[id] = true
		}
		scopePages := map[pyx.RefKey]bool{}
		for _, s := range pyx.GetL(c.Scope, "sourcePages") {
			if sm, ok := s.(pyx.M); ok {
				scopePages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
			}
		}
		composerSet := map[string]bool{}
		for _, id := range c.ComposerRows {
			composerSet[id] = true
		}
		for _, rowAny := range returned {
			row, ok := rowAny.(pyx.M)
			if !ok {
				continue
			}
			if containsStrL(c.Withdrawn, pyx.GetS(row, "id")) {
				panic(rb("three_agent_continuation_withdrawn_identity_reused"))
			}
			if composerSet[pyx.GetS(row, "id")] {
				continue
			}
			overlap := false
			for _, e := range pyx.GetL(row, "entityIds") {
				if scopeIDs[pyx.Str(e)] {
					overlap = true
				}
			}
			pageOverlap := false
			for _, r := range allRefs(row) {
				if scopePages[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}] {
					pageOverlap = true
				}
			}
			if !overlap && !pageOverlap {
				panic(rb("three_agent_continuation_composer_scope_violation"))
			}
		}
		preserved := map[string]bool{}
		for _, rowAny := range c.OldRows {
			row, ok := rowAny.(pyx.M)
			if ok && !removed[pyx.GetS(row, "id")] {
				preserved[pyx.GetS(row, "id")] = true
			}
		}
		keptOperations := map[[2]string]bool{}
		for _, rowAny := range c.OldRows {
			row, ok := rowAny.(pyx.M)
			if ok && preserved[pyx.GetS(row, "id")] {
				keptOperations[[2]string{pyx.GetS(row, "objectId"), pyx.GetS(row, "operationKey")}] = true
			}
		}
		combined := pyx.M{}
		for k, v := range c.OldOutput {
			combined[k] = v
		}
		combined["sectionLinks"] = append(append(pyx.L{}, pyx.GetL(fresh, "sectionLinks")...), pyx.GetL(c.OldOutput, "sectionLinks")...)
		for _, rowAny := range returned {
			row, ok := rowAny.(pyx.M)
			if !ok {
				continue
			}
			key := [2]string{pyx.GetS(row, "objectId"), pyx.GetS(row, "operationKey")}
			if !keptOperations[key] {
				continue
			}
			for _, pAny := range c.OldRows {
				p, ok := pAny.(pyx.M)
				if !ok || !preserved[pyx.GetS(p, "id")] {
					continue
				}
				if [2]string{pyx.GetS(p, "objectId"), pyx.GetS(p, "operationKey")} == key && !vor.ProposedPair(combined, row, p) {
					panic(rb("three_agent_continuation_duplicate_operation"))
				}
			}
		}
		for _, rowAny := range returned {
			if row, ok := rowAny.(pyx.M); ok && preserved[pyx.GetS(row, "id")] {
				panic(rb("three_agent_continuation_composer_scope_violation"))
			}
		}
		missing := map[string]bool{}
		for _, id := range c.ComposerRows {
			missing[id] = true
		}
		for _, rowAny := range returned {
			if row, ok := rowAny.(pyx.M); ok {
				delete(missing, pyx.GetS(row, "id"))
			}
		}
		if len(missing) > 0 {
			panic(rb("three_agent_continuation_row_disposition_missing"))
		}
	}
	for _, key := range []string{"rows", "materials"} {
		kept := pyx.L{}
		for _, r := range pyx.GetL(old, key) {
			if rm, ok := r.(pyx.M); ok && !removed[pyx.GetS(rm, "id")] {
				kept = append(kept, r)
			}
		}
		if fresh != nil {
			kept = append(kept, pyx.DeepCopyL(pyx.GetL(fresh, key))...)
		}
		old[key] = kept
	}
	if pyx.Has(old, "assumptions") || (fresh != nil && pyx.Has(fresh, "assumptions")) {
		allowed := map[string]bool{}
		if fresh != nil {
			for _, r := range append(pyx.GetL(fresh, "rows"), pyx.GetL(fresh, "materials")...) {
				if rm, ok := r.(pyx.M); ok {
					allowed[pyx.GetS(rm, "id")] = true
				}
			}
		}
		old["assumptions"] = assumptions.MergeProposals(pyx.GetL(old, "assumptions"),
			pyx.GetL(fresh, "assumptions"), removed, allowed)
	}
	if pyx.Get(c.Manifest, "quantityAccountingPolicy") != nil && fresh != nil {
		changed := map[[2]string]bool{}
		for _, d := range pyx.GetL(fresh, "projectQuantityDecisions") {
			dm, _ := d.(pyx.M)
			if dm != nil {
				changed[[2]string{pyx.GetS(dm, "entityId"), pyx.GetS(dm, "field")}] = true
			}
		}
		kept := pyx.L{}
		for _, d := range pyx.GetL(old, "projectQuantityDecisions") {
			dm, _ := d.(pyx.M)
			if dm == nil {
				continue
			}
			rowHit := false
			for _, id := range pyx.GetL(dm, "rowIds") {
				if removed[pyx.Str(id)] {
					rowHit = true
				}
			}
			if !changed[[2]string{pyx.GetS(dm, "entityId"), pyx.GetS(dm, "field")}] && !rowHit {
				kept = append(kept, d)
			}
		}
		old["projectQuantityDecisions"] = append(kept, pyx.DeepCopyL(pyx.GetL(fresh, "projectQuantityDecisions"))...)
	}
	allowedFresh := map[string]bool{}
	for _, r := range append(pyx.GetL(fresh, "rows"), pyx.GetL(fresh, "materials")...) {
		if rm, ok := r.(pyx.M); ok {
			allowedFresh[pyx.GetS(rm, "id")] = true
		}
	}
	vor.MergeAux(old, fresh, removed, allowedFresh, true)
	for _, key := range []string{"formulaResearch", "referencePlan"} {
		kept := pyx.L{}
		for _, r := range pyx.GetL(old, key) {
			if rm, ok := r.(pyx.M); ok && !removed[pyx.GetS(rm, "rowId")] {
				kept = append(kept, r)
			}
		}
		if fresh != nil {
			kept = append(kept, pyx.DeepCopyL(pyx.GetL(fresh, key))...)
		}
		old[key] = kept
	}
	currentPages := pageIndex(c.Current)
	for _, key := range []string{"findings", "workSuggestions", "unknowns"} {
		kept := pyx.L{}
		for _, itemAny := range pyx.GetL(old, key) {
			item, ok := itemAny.(pyx.M)
			if !ok {
				continue
			}
			valid := true
			for _, r := range allRefs(item) {
				if _, ok := currentPages[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}]; !ok {
					valid = false
				}
			}
			if !valid {
				continue
			}
			rowIDs := pyx.GetL(item, "rowIds")
			if len(rowIDs) > 0 {
				subset := true
				for _, id := range rowIDs {
					if !removed[pyx.Str(id)] {
						subset = false
					}
				}
				if subset {
					continue
				}
			}
			value := pyx.DeepCopyM(item)
			if len(rowIDs) > 0 {
				keptIDs := pyx.L{}
				for _, id := range rowIDs {
					if !removed[pyx.Str(id)] {
						keptIDs = append(keptIDs, id)
					}
				}
				value["rowIds"] = keptIDs
			}
			kept = append(kept, value)
		}
		var incoming pyx.L
		if fresh != nil {
			incoming = pyx.DeepCopyL(pyx.GetL(fresh, key))
		}
		ids := map[string]pyx.M{}
		for _, v := range kept {
			if vm, ok := v.(pyx.M); ok {
				ids[pyx.GetS(vm, "id")] = vm
			}
		}
		for _, v := range incoming {
			vm, ok := v.(pyx.M)
			if !ok {
				continue
			}
			if existing, dup := ids[pyx.GetS(vm, "id")]; dup &&
				canonjson.MustCanonical(existing) != canonjson.MustCanonical(vm) {
				panic(rb("three_agent_continuation_aux_identity_conflict"))
			}
		}
		combined := kept
		for _, v := range incoming {
			if vm, ok := v.(pyx.M); ok {
				if _, dup := ids[pyx.GetS(vm, "id")]; !dup {
					combined = append(combined, v)
				}
			}
		}
		old[key] = combined
	}
	if fresh != nil && pyx.Has(fresh, "referenceResolution") {
		old["referenceResolution"] = pyx.DeepCopy(pyx.Get(fresh, "referenceResolution"))
		old["internetSearch"] = pyx.DeepCopy(pyx.Get(fresh, "internetSearch"))
	}
	return old
}

// Review — порт review (восстановление сохранённых проверок).
func (c *Continuation) Review(result pyx.M, state pyx.M, sourceContext pyx.M, rows []pyx.M, calls []pyx.M) []pyx.M {
	if debugPTO {
		fmt.Println("PTO CONT review entry rows:", len(rows))
	}
	c.ReusedReviews = pyx.L{}
	c.ReusedRows = pyx.L{}
	c.ReusedCoverage = pyx.L{}
	current := pyx.M{}
	for k, v := range result {
		current[k] = v
	}
	current["effectiveFacts"] = pyx.Get(state, "entities")
	current["constraints"] = pyx.Get(state, "constraints")
	current["projectBrief"] = pyx.M{"documents": pyx.Get(state, "documents"), "assignmentFacts": pyx.Get(state, "assignmentFacts")}
	current["pdComments"] = pyx.Get(state, "pdComments")
	current["ruleDependencies"] = c.Rules
	proof := pyx.GetM(result, "cabinetProof")
	if proof == nil {
		proof = pyx.M{}
	}
	proofCopy := pyx.M{}
	for k, v := range proof {
		proofCopy[k] = v
	}
	proofCopy["sourceSelections"] = sourceContext
	current["cabinetProof"] = proofCopy
	old := pyx.GetM(c.Outcome, "result")
	original := map[string]pyx.M{}
	for _, rowAny := range c.OldRows {
		if row, ok := rowAny.(pyx.M); ok {
			original[pyx.GetS(row, "id")] = row
		}
	}
	calculated := map[string]pyx.M{}
	for _, rowAny := range pyx.GetL(result, "rows") {
		if row, ok := rowAny.(pyx.M); ok {
			calculated[pyx.GetS(row, "id")] = row
		}
	}
	before := map[string]pyx.M{}
	for _, rowAny := range pyx.GetL(old, "rows") {
		if row, ok := rowAny.(pyx.M); ok {
			before[pyx.GetS(row, "id")] = row
		}
	}
	evidenceCodes := map[string][]string{}
	for _, cnd := range pyx.GetL(pyx.GetM(old, "engineeringEvidence"), "rowChecks") {
		if cm, ok := cnd.(pyx.M); ok {
			evidenceCodes[pyx.GetS(cm, "rowId")] = pyx.ToStrList(pyx.Get(cm, "codes"))
		}
	}
	calculationChecks := func(value pyx.M, derived []string) []string {
		out := []string{}
		for _, c := range pyx.ToStrList(pyx.Get(value, "checks")) {
			if len(c) >= len("three_agent_") && c[:len("three_agent_")] == "three_agent_" {
				continue
			}
			if len(c) >= len("cross_section_") && c[:len("cross_section_")] == "cross_section_" {
				continue
			}
			if c == "ancillary_applicability_pending" {
				continue
			}
			skip := false
			for _, d := range derived {
				if c == d {
					skip = true
				}
			}
			if !skip {
				out = append(out, c)
			}
		}
		sort.Strings(out)
		return out
	}
	same := map[string]bool{}
	for _, row := range rows {
		previous := original[pyx.GetS(row, "id")]
		if previous == nil {
			if debugPTO {
				fmt.Println("PTO CONT no previous for", pyx.GetS(row, "id"))
			}
			continue
		}
		if canonjson.MustCanonical(previous) != canonjson.MustCanonical(row) {
			if debugPTO {
				fmt.Println("PTO CONT row changed", pyx.GetS(row, "id"))
			}
			continue
		}
		projOld := projection(c.Parent, c.Prepared, old, previous)
		projNew := projection(c.Manifest, c.Current, current, row)
		if canonjson.MustCanonical(projOld) != canonjson.MustCanonical(projNew) {
			if debugPTO {
				a, b := canonjson.MustCanonical(projOld), canonjson.MustCanonical(projNew)
				n := len(a)
				if len(b) < n {
					n = len(b)
				}
				at := 0
				for at < n && a[at] == b[at] {
					at++
				}
				fmt.Println("PTO CONT projection diff at", at, "old:", a[at:at+120], "new:", b[at:at+120])
			}
			continue
		}
		if pyx.Str(pyx.Get(before[pyx.GetS(row, "id")], "programCalculatedQuantity")) !=
			pyx.Str(pyx.Get(calculated[pyx.GetS(row, "id")], "programCalculatedQuantity")) {
			continue
		}
		if canonjson.MustCanonical(calculationChecks(before[pyx.GetS(row, "id")], evidenceCodes[pyx.GetS(row, "id")])) !=
			canonjson.MustCanonical(calculationChecks(calculated[pyx.GetS(row, "id")], nil)) {
			continue
		}
		same[pyx.GetS(row, "id")] = true
	}
	if len(c.BroadChanges) > 0 {
		same = map[string]bool{}
	}
	unchangedPages := map[pyx.RefKey]bool{}
	for k := range pageIndex(c.Current) {
		if !c.ChangedPages[k] {
			unchangedPages[k] = true
		}
	}
	if canonjson.MustCanonical(pyx.Get(c.Parent, "methodology")) != canonjson.MustCanonical(pyx.Get(c.Manifest, "methodology")) {
		unchangedPages = map[pyx.RefKey]bool{}
	}
	if debugPTO {
		fmt.Println("PTO CONT same:", len(same), "broad:", c.BroadChanges, "ruleChanges:", c.RuleChanges)
	}
	reviewerRuleChanged := containsStrL(c.RuleChanges, "reviewer")
	var oldParts []pyx.M
	for _, partAny := range pyx.GetL(old, "threeAgentReview") {
		if pm, ok := partAny.(pyx.M); ok {
			oldParts = append(oldParts, pm)
		}
	}
	if partsObj := pyx.GetM(old, "threeAgentReview"); partsObj != nil {
		oldParts = nil
		for _, partAny := range pyx.GetL(partsObj, "parts") {
			if pm, ok := partAny.(pyx.M); ok {
				oldParts = append(oldParts, pm)
			}
		}
	}
	completedPackets := []pyx.M{}
	for _, call := range calls {
		if len(pyx.GetS(call, "phase")) > len("reviewer.three.") && pyx.GetS(call, "phase")[:len("reviewer.three.")] == "reviewer.three." &&
			pyx.GetS(call, "state") == "completed" && pyx.GetM(call, "artifact_json") != nil {
			completedPackets = append(completedPackets, pyx.GetM(pyx.GetM(call, "artifact_json"), "outputs"))
		}
	}
	for _, part := range oldParts {
		rowChecks := pyx.L{}
		for _, cnd := range pyx.GetL(part, "rowChecks") {
			cm := cnd.(pyx.M)
			if same[pyx.GetS(cm, "rowId")] {
				rowChecks = append(rowChecks, pyx.DeepCopy(cnd))
			}
		}
		covered := pyx.L{}
		for _, cnd := range pyx.GetL(part, "coverage") {
			if cm, ok := cnd.(pyx.M); ok {
				k := pyx.RefKey{FileID: pyx.GetS(cm, "fileId"), Page: pyx.Num(pyx.Get(cm, "page"))}
				if unchangedPages[k] && !reviewerRuleChanged && len(c.BroadChanges) == 0 {
					covered = append(covered, pyx.DeepCopy(cnd))
				}
			}
		}
		if len(rowChecks) == 0 && len(covered) == 0 {
			continue
		}
		if pyx.Get(part, "sourceJobId") != nil && len(covered) > 0 {
			// Восстановление неполного унаследованного пакета из точного сохранённого ответа.
			packet := pyx.M(nil)
			for _, priorAny := range completedPackets {
				prior := pyx.M{"outputs": priorAny}
				_ = prior
			}
			for _, priorOutputs := range completedPackets {
				rowIDs := map[string]bool{}
				for _, cnd := range pyx.GetL(priorOutputs, "rowChecks") {
					rowIDs[pyx.GetS(cnd.(pyx.M), "rowId")] = true
				}
				rowCheckIDs := map[string]bool{}
				for _, cnd := range rowChecks {
					rowCheckIDs[pyx.GetS(cnd.(pyx.M), "rowId")] = true
				}
				subset := true
				for id := range rowCheckIDs {
					if !rowIDs[id] {
						subset = false
					}
				}
				suffix := "." + pyx.GetS(priorOutputs, "partId")
				idOK := len(pyx.GetS(part, "partId")) > len(suffix) && pyx.GetS(part, "partId")[len(pyx.GetS(part, "partId"))-len(suffix):] == suffix
				inSame := true
				for id := range rowIDs {
					if !same[id] {
						inSame = false
					}
				}
				if !idOK || !subset || !inSame {
					continue
				}
				containsAll := true
				for _, cnd := range rowChecks {
					found := false
					for _, pc := range pyx.GetL(priorOutputs, "rowChecks") {
						if canonjson.MustCanonical(pc) == canonjson.MustCanonical(cnd) {
							found = true
						}
					}
					if !found {
						containsAll = false
					}
				}
				allUnconfirmed := true
				for id := range rowCheckIDs {
					if pyx.GetS(before[id], "status") == "confirmed" {
						allUnconfirmed = false
					}
				}
				coverageEqual := canonjson.MustCanonical(pyx.GetL(priorOutputs, "coverage")) == canonjson.MustCanonical(covered)
				if containsAll && allUnconfirmed && coverageEqual {
					packet = priorOutputs
					break
				}
			}
			if packet != nil {
				continue
			}
		}
		scope := []string{}
		for _, cnd := range rowChecks {
			scope = append(scope, pyx.GetS(cnd.(pyx.M), "rowId"))
		}
		used := map[[2]string]bool{}
		for _, row := range rows {
			inScope := false
			for _, id := range scope {
				if id == pyx.GetS(row, "id") {
					inScope = true
				}
			}
			if !inScope {
				continue
			}
			for _, b := range RowBindings(row) {
				used[b] = true
			}
		}
		review := pyx.M{}
		for k, v := range part {
			review[k] = pyx.DeepCopy(v)
		}
		reviewID := "saved." + Digest(pyx.Get(c.Parent, "jobId"))[:8] + "." + pyx.GetS(part, "partId")
		review["partId"] = reviewID
		review["rowScope"] = toAnyList(scope)
		review["rowChecks"] = rowChecks
		review["coverage"] = covered
		entityChecks := pyx.L{}
		for _, cnd := range pyx.GetL(part, "entityChecks") {
			cm := cnd.(pyx.M)
			if used[[2]string{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}] {
				entityChecks = append(entityChecks, pyx.DeepCopy(cnd))
			}
		}
		review["entityChecks"] = entityChecks
		findingChecks := pyx.L{}
		for _, cnd := range pyx.GetL(part, "findingChecks") {
			cm := cnd.(pyx.M)
			keep := false
			for _, f := range pyx.GetL(c.OldOutput, "findings") {
				fm, ok := f.(pyx.M)
				if !ok || pyx.GetS(fm, "id") != pyx.GetS(cm, "findingId") {
					continue
				}
				for _, rid := range pyx.GetL(fm, "rowIds") {
					if containsStrL(scope, pyx.Str(rid)) {
						keep = true
					}
				}
			}
			if keep {
				findingChecks = append(findingChecks, pyx.DeepCopy(cnd))
			}
		}
		review["findingChecks"] = findingChecks
		unknowns := pyx.L{}
		for _, q := range pyx.GetL(part, "unknowns") {
			qm, ok := q.(pyx.M)
			if !ok {
				continue
			}
			if len(pyx.GetL(qm, "rowIds")) == 0 {
				unknowns = append(unknowns, pyx.DeepCopy(q))
				continue
			}
			overlap := false
			for _, id := range pyx.GetL(qm, "rowIds") {
				if containsStrL(scope, pyx.Str(id)) {
					overlap = true
				}
			}
			if overlap {
				unknowns = append(unknowns, pyx.DeepCopy(q))
			}
		}
		review["unknowns"] = unknowns
		review["sourceJobId"] = pyx.Get(c.Parent, "jobId")
		review["sourcePartId"] = pyx.Get(part, "partId")
		unscoped := false
		for _, q := range pyx.GetL(review, "unknowns") {
			if len(pyx.GetL(q.(pyx.M), "rowIds")) == 0 {
				unscoped = true
			}
		}
		if unscoped && canonjson.MustCanonical(pyx.Get(review, "rowScope")) != canonjson.MustCanonical(pyx.Get(part, "rowScope")) {
			review["rowChecks"] = pyx.L{}
			review["rowScope"] = pyx.L{}
			review["entityChecks"] = pyx.L{}
			scope = []string{}
		}
		c.ReusedReviews = append(c.ReusedReviews, review)
		for _, cnd := range pyx.GetL(review, "rowChecks") {
			cm := cnd.(pyx.M)
			c.ReusedRows = append(c.ReusedRows, pyx.M{"rowId": pyx.Get(cm, "rowId"), "partId": pyx.Get(review, "partId"),
				"sourcePartId": pyx.Get(part, "partId"), "sourceRowContextSha256": pyx.Get(cm, "rowContextSha256")})
		}
		for _, cnd := range pyx.GetL(review, "coverage") {
			cm := cnd.(pyx.M)
			c.ReusedCoverage = append(c.ReusedCoverage, pyx.M{"fileId": pyx.Get(cm, "fileId"),
				"page": pyx.Get(cm, "page"), "partId": pyx.Get(review, "partId")})
		}
	}
	out := make([]pyx.M, len(c.ReusedReviews))
	for i, v := range c.ReusedReviews {
		out[i] = pyx.DeepCopyM(v.(pyx.M))
	}
	return out
}

// Report — порт report.
func (c *Continuation) Report(result pyx.M) pyx.M {
	r := pyx.GetM(c.Outcome, "result")
	changedPages := []pyx.RefKey{}
	for k := range c.ChangedPages {
		changedPages = append(changedPages, k)
	}
	sort.Slice(changedPages, func(i, j int) bool {
		if changedPages[i].FileID != changedPages[j].FileID {
			return changedPages[i].FileID < changedPages[j].FileID
		}
		return changedPages[i].Page < changedPages[j].Page
	})
	changedPageList := pyx.L{}
	for _, k := range changedPages {
		changedPageList = append(changedPageList, pyx.M{"fileId": k.FileID, "page": k.Page})
	}
	readPartIDs := []string{}
	for _, p := range c.ReadParts {
		readPartIDs = append(readPartIDs, p.ID)
	}
	invalidated := []string{}
	if result != nil {
		reusedRowIDs := map[string]bool{}
		for _, row := range c.ReusedRows {
			reusedRowIDs[pyx.GetS(row.(pyx.M), "rowId")] = true
		}
		oldStatus := map[string]string{}
		for _, rowAny := range pyx.GetL(r, "rows") {
			if row, ok := rowAny.(pyx.M); ok {
				oldStatus[pyx.GetS(row, "id")] = pyx.GetS(row, "status")
			}
		}
		for _, rowAny := range pyx.GetL(result, "rows") {
			row, ok := rowAny.(pyx.M)
			if !ok {
				continue
			}
			if reusedRowIDs[pyx.GetS(row, "id")] && oldStatus[pyx.GetS(row, "id")] == "confirmed" &&
				pyx.Get(row, "quantity") == nil && pyx.Get(row, "programCalculatedQuantity") != nil {
				invalidated = append(invalidated, pyx.GetS(row, "id"))
			}
		}
	}
	withdrawnRows := pyx.L{}
	withdrawnSet := map[string]bool{}
	for _, id := range c.Withdrawn {
		withdrawnSet[id] = true
	}
	for _, rowAny := range pyx.GetL(r, "rows") {
		row, ok := rowAny.(pyx.M)
		if !ok || !withdrawnSet[pyx.GetS(row, "id")] {
			continue
		}
		entry := pyx.M{}
		for _, k := range []string{"id", "name", "kind", "quantity", "unit", "sourceRefs", "status"} {
			entry[k] = pyx.DeepCopy(pyx.Get(row, k))
		}
		withdrawnRows = append(withdrawnRows, entry)
	}
	imported := pyx.Get(r, "importedEvidence")
	if imported == nil {
		imported = pyx.Get(pyx.GetM(r, "continuation"), "importedEvidence")
	}
	return pyx.M{"version": ContinuationVersion, "sourceJobId": pyx.Get(c.Parent, "jobId"),
		"importedEvidence":  pyx.DeepCopy(imported),
		"sourceProofSha256": Digest(CompactCabinetProof(pyx.GetM(r, "cabinetProof"))),
		"changedPages":      changedPageList, "changedRuleRoles": toAnyList(c.RuleChanges),
		"broadChanges": toAnyList(c.BroadChanges), "globalReasons": toAnyList(c.GlobalReasons),
		"reusedReaderParts": toAnyList(c.ReaderReused), "readerParts": toAnyList(readPartIDs),
		"composerRows": toAnyList(c.ComposerRows), "reusedRows": pyx.DeepCopy(c.ReusedRows),
		"reusedCoverage":  pyx.DeepCopy(c.ReusedCoverage),
		"invalidatedRows": toAnyList(invalidated), "withdrawnRows": withdrawnRows}
}

// DecorateProof — порт decorate_proof.
func (c *Continuation) DecorateProof(proof pyx.M) {
	r := pyx.GetM(c.Outcome, "result")
	originals := pyx.GetL(pyx.GetM(r, "cabinetProof"), "reviewOriginals")
	for _, partAny := range c.ReusedReviews {
		part := partAny.(pyx.M)
		var source pyx.M
		for _, o := range originals {
			if om, ok := o.(pyx.M); ok && pyx.GetS(om, "partId") == pyx.GetS(part, "sourcePartId") {
				source = om
			}
		}
		if source == nil {
			continue
		}
		proof["reviewOriginals"] = append(pyx.GetL(proof, "reviewOriginals"), pyx.M{
			"partId": pyx.Get(part, "partId"), "pages": pyx.DeepCopy(pyx.Get(source, "pages"))})
	}
	for _, callAny := range pyx.GetL(pyx.GetM(r, "cabinetProof"), "roleCalls") {
		call, ok := callAny.(pyx.M)
		if !ok {
			continue
		}
		entry := pyx.M{}
		for k, v := range call {
			entry[k] = pyx.DeepCopy(v)
		}
		entry["sourceJobId"] = pyx.Get(call, "sourceJobId")
		if entry["sourceJobId"] == nil {
			entry["sourceJobId"] = pyx.Get(c.Parent, "jobId")
		}
		receipt := pyx.M{}
		for k, v := range pyx.GetM(call, "receipt") {
			receipt[k] = pyx.DeepCopy(v)
		}
		receipt["reused"] = true
		entry["receipt"] = receipt
		proof["roleCalls"] = append(pyx.GetL(proof, "roleCalls"), entry)
	}
}

var _ = contracts.NewBlock

// NewContinuationDbg — экспорт для тестов.
func NewContinuationDbg(source pyx.M, manifest pyx.M, prepared pyx.M) *Continuation {
	return NewContinuation(source, manifest, prepared)
}

// ReadPartsDbg — экспорт ReadParts.
func (c *Continuation) ReadPartsDbg() []processing.Part { return c.ReadParts }

// ReaderReusedDbg — экспорт ReaderReused.
func (c *Continuation) ReaderReusedDbg() []string { return c.ReaderReused }

// ReviewDbg — экспорт Review.
func (c *Continuation) ReviewDbg(result pyx.M, state pyx.M, sourceContext pyx.M, rows []pyx.M, calls []pyx.M) []pyx.M {
	return c.Review(result, state, sourceContext, rows, calls)
}

// BaseStateDbg — экспорт BaseState.
func (c *Continuation) BaseStateDbg() pyx.M { return c.BaseState }

// OldRowsDbg — экспорт OldRows.
func (c *Continuation) OldRowsDbg() pyx.L { return c.OldRows }
