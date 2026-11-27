// Порт three_agent_repair.py: один ограниченный цикл исправления
// составитель/проверяющий. Долговечный вызов составителя — сама попытка.
package three

import (
	"sort"

	"github.com/madnikulin50/lowcode/agents/pto/internal/assumptions"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// RepairPolicy — порт POLICY.
var RepairPolicy = pyx.M{"version": "INZH-THREE-REPAIR-2026.10-29.1", "maxCycles": int64(1)}

// RepairPolicyDbg — экспорт RepairPolicy для тестов.
func RepairPolicyDbg() pyx.M { return RepairPolicy }

// RepairPart — порт PART.
const RepairPart = "repair1"

// RepairCall — порт CALL.
const RepairCall = "composer.three." + RepairPart

var repairEvidenceCodes = map[string]bool{
	"object_views_unresolved":            true,
	"object_surface_overlap_unresolved":  true,
	"reference_applicability_unverified": true,
}

// RepairEnabled — порт three_agent_repair.enabled.
func RepairEnabled(manifest pyx.M, source any) bool {
	value := pyx.Get(manifest, "threeAgentRepairPolicy")
	var previous pyx.M
	if src, ok := source.(pyx.M); ok && src != nil {
		previous = pyx.GetM(pyx.GetM(pyx.GetM(src, "outcome"), "result"), "automaticRepair")
	}
	if value == nil {
		if previous != nil {
			panic(rb("three_agent_repair_policy_required"))
		}
		return false
	}
	vm, ok := value.(pyx.M)
	if !ok || canonjson.MustCanonical(vm) != canonjson.MustCanonical(RepairPolicy) {
		panic(rb("three_agent_repair_policy_invalid"))
	}
	if previous != nil &&
		(pyx.GetS(previous, "version") != pyx.GetS(RepairPolicy, "version") ||
			pyx.Num(pyx.Get(previous, "maxCycles")) != 1 ||
			(pyx.Num(pyx.Get(previous, "usedCycles")) != 0 && pyx.Num(pyx.Get(previous, "usedCycles")) != 1)) {
		panic(rb("three_agent_repair_history_invalid"))
	}
	return true
}

// RepairQueue — дополнительные методы очереди для ремонтного бюджета.
type RepairQueue interface {
	GetThreeRepair(job pyx.M, rootID string) (pyx.M, error)
	ClaimThreeRepair(job pyx.M, rootID, planSHA string) (pyx.M, error)
}

// Repair — порт Repair.
type Repair struct {
	Queue         Queue
	Job           pyx.M
	Active        bool
	ReviewRemarks bool
	Inherited     pyx.M
	Value         pyx.M
	Ledger        pyx.M
}

// NewRepair — конструктор (порт Repair.__init__).
func NewRepair(q Queue, job pyx.M, manifest pyx.M, source any) *Repair {
	r := &Repair{Queue: q, Job: job, Active: RepairEnabled(manifest, source), ReviewRemarks: vor.RemarkReviewEnabled(manifest)}
	var previous pyx.M
	if src, ok := source.(pyx.M); ok && src != nil {
		previous = pyx.GetM(pyx.GetM(pyx.GetM(src, "outcome"), "result"), "automaticRepair")
	}
	if previous != nil && pyx.Num(pyx.Get(previous, "usedCycles")) != 0 {
		r.Inherited = pyx.DeepCopyM(previous)
	}
	if r.Inherited != nil {
		r.Value = pyx.DeepCopyM(r.Inherited)
	} else {
		rootJobID := pyx.GetS(previous, "rootJobId")
		if rootJobID == "" {
			if src, ok := source.(pyx.M); ok {
				rootJobID = pyx.GetS(pyx.GetM(src, "manifest"), "jobId")
			}
		}
		if rootJobID == "" {
			rootJobID = pyx.GetS(job, "id")
		}
		r.Value = pyx.M{"version": pyx.GetS(RepairPolicy, "version"), "maxCycles": int64(1),
			"usedCycles": int64(0), "rootJobId": rootJobID, "attemptJobId": nil, "attemptReceipt": nil,
			"plan": nil, "baseline": nil, "status": "not_needed", "blockedRows": pyx.L{}, "remainingRemarks": pyx.L{}}
	}
	if r.ReviewRemarks {
		r.Value["questionReviewVersion"] = pyx.GetS(vor.RemarkReviewPolicy, "version")
	}
	if r.Active {
		rq, ok := q.(RepairQueue)
		if !ok {
			panic(rb("three_agent_repair_storage_required"))
		}
		ledger, err := rq.GetThreeRepair(job, pyx.GetS(r.Value, "rootJobId"))
		if err != nil {
			panic(err)
		}
		if ledger != nil {
			r.Ledger = ledger
			r.Value["usedCycles"] = int64(1)
			r.Value["attemptJobId"] = pyx.Get(ledger, "attemptJobId")
			r.Value["budgetClaim"] = pyx.DeepCopy(ledger)
			if pyx.GetS(ledger, "attemptJobId") != pyx.GetS(job, "id") {
				r.Inherited = pyx.DeepCopyM(r.Value)
			}
		}
	}
	return r
}

// Claim — порт claim.
func (r *Repair) Claim() bool {
	rq := r.Queue.(RepairQueue)
	ledger, err := rq.ClaimThreeRepair(r.Job, pyx.GetS(r.Value, "rootJobId"), pyx.GetS(pyx.GetM(r.Value, "plan"), "sha256"))
	if err != nil {
		panic(err)
	}
	r.Ledger = ledger
	r.Value["usedCycles"] = int64(1)
	r.Value["attemptJobId"] = pyx.Get(ledger, "attemptJobId")
	r.Value["budgetClaim"] = pyx.DeepCopy(ledger)
	if pyx.GetS(ledger, "attemptJobId") != pyx.GetS(r.Job, "id") {
		r.Inherited = pyx.DeepCopyM(r.Value)
		r.Value["status"] = "draft_with_remarks"
		return false
	}
	if pyx.GetS(ledger, "planSha256") != pyx.GetS(pyx.GetM(r.Value, "plan"), "sha256") {
		panic(rb("three_agent_repair_attempt_changed"))
	}
	return true
}

// repairCall — порт call().
func (r *Repair) repairCall() pyx.M {
	for _, c := range r.Queue.AgentCalls(r.Job) {
		if pyx.GetS(c, "phase") == RepairCall {
			return c
		}
	}
	return nil
}

// Sync — порт sync.
func (r *Repair) Sync() {
	if !r.Active {
		return
	}
	call := r.repairCall()
	if call != nil {
		if r.Inherited != nil {
			panic(rb("three_agent_repair_limit_exceeded"))
		}
		r.Value["usedCycles"] = int64(1)
		r.Value["attemptJobId"] = pyx.Get(r.Job, "id")
		r.Value["attemptReceipt"] = pyx.M{"callKey": RepairCall,
			"requestSha256": pyx.Get(call, "request_sha256"), "state": pyx.Get(call, "state")}
	}
}

// rowRefs — порт three_agent_continuation.refs: sourceRefs + technologyBasis.
func rowRefs(row pyx.M) pyx.L {
	out := append(pyx.L{}, pyx.GetL(row, "sourceRefs")...)
	out = append(out, pyx.GetL(row, "technologyBasis")...)
	return out
}

// Plan — порт plan.
func (r *Repair) Plan(result pyx.M, output pyx.M, state pyx.M, reviews []pyx.M, summarize bool) pyx.M {
	if !r.Active {
		return nil
	}
	raw := append(pyx.L{}, pyx.GetL(output, "rows")...)
	raw = append(raw, pyx.GetL(output, "materials")...)
	byID := map[string]pyx.M{}
	for _, rowAny := range raw {
		if row, ok := rowAny.(pyx.M); ok {
			byID[pyx.GetS(row, "id")] = row
		}
	}
	decisions := map[string]pyx.M{}
	for _, p := range reviews {
		for _, c := range pyx.GetL(p, "rowChecks") {
			cm := c.(pyx.M)
			decisions[pyx.GetS(cm, "rowId")] = cm
		}
	}
	questions := []pyx.M{}
	for _, q := range pyx.GetL(state, "unknowns") {
		if qm, ok := q.(pyx.M); ok {
			questions = append(questions, qm)
		}
	}
	for _, q := range pyx.GetL(output, "unknowns") {
		if qm, ok := q.(pyx.M); ok {
			questions = append(questions, qm)
		}
	}
	for _, p := range reviews {
		for _, q := range pyx.GetL(p, "unknowns") {
			if qm, ok := q.(pyx.M); ok {
				questions = append(questions, qm)
			}
		}
	}
	if r.ReviewRemarks {
		for _, q := range pyx.GetL(result, "calculationQuestions") {
			if qm, ok := q.(pyx.M); ok {
				questions = append(questions, qm)
			}
		}
	}
	for _, qAny := range CompositionQuestionsFor(output) {
		if qm, ok := qAny.(pyx.M); ok {
			questions = append(questions, qm)
		}
	}
	if pyx.Get(result, "numericSourceReview") != nil {
		var entities []pyx.M
		for _, e := range pyx.GetL(state, "entities") {
			if em, ok := e.(pyx.M); ok {
				entities = append(entities, em)
			}
		}
		for _, qAny := range vor.NumericQuestions(pyx.GetM(result, "numericSourceReview"), pyx.GetL(state, "entities"), raw) {
			if qm, ok := qAny.(pyx.M); ok {
				questions = append(questions, qm)
			}
		}
		_ = entities
	}
	resolved := map[string]bool{}
	for _, d := range pyx.GetL(pyx.GetM(result, "questionReconciliation"), "decisions") {
		dm := d.(pyx.M)
		if pyx.GetS(dm, "status") == "found_in_project" {
			resolved[pyx.GetS(dm, "questionId")] = true
		}
	}
	matchedQuestions := map[string]bool{}
	for _, g := range pyx.GetL(pyx.GetM(result, "engineeringEvidence"), "objectGroups") {
		for _, q := range pyx.GetL(g.(pyx.M), "questionIds") {
			matchedQuestions[pyx.Str(q)] = true
		}
	}
	var filtered []pyx.M
	for _, q := range questions {
		if !resolved[pyx.GetS(q, "id")] {
			filtered = append(filtered, q)
		}
	}
	questions = filtered
	negativeFields := map[[2]string]bool{}
	negativeRules := [][2]any{} // (check, rowScope)
	for _, p := range reviews {
		for _, c := range pyx.GetL(p, "entityChecks") {
			cm := c.(pyx.M)
			if pyx.GetS(cm, "verdict") != "pass" {
				negativeFields[[2]string{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}] = true
			}
		}
		for _, c := range pyx.GetL(p, "ruleChecks") {
			cm := c.(pyx.M)
			if pyx.GetS(cm, "status") == "needs_review" {
				negativeRules = append(negativeRules, [2]any{cm, pyx.Get(p, "rowScope")})
			}
		}
	}
	findings := map[string]pyx.M{}
	for _, p := range reviews {
		for _, c := range pyx.GetL(p, "findingChecks") {
			cm := c.(pyx.M)
			findings[pyx.GetS(cm, "findingId")] = cm
		}
	}
	candidates := []string{}
	blocked := pyx.L{}
	remarks := pyx.L{}
	reviewTasks := map[string]pyx.M{}
	var entities []pyx.M
	for _, e := range pyx.GetL(state, "entities") {
		if em, ok := e.(pyx.M); ok {
			entities = append(entities, em)
		}
	}
	scopeRows := []pyx.M{}
	for _, rowAny := range raw {
		row, ok := rowAny.(pyx.M)
		if !ok {
			continue
		}
		entry := pyx.DeepCopyM(row)
		if containsM(pyx.GetL(output, "materials"), row) {
			entry["kind"] = "material"
		} else {
			entry["kind"] = "work"
		}
		scopeRows = append(scopeRows, entry)
	}
	for _, rowAny := range pyx.GetL(result, "rows") {
		row, ok := rowAny.(pyx.M)
		if !ok || pyx.GetS(row, "status") == "confirmed" {
			continue
		}
		original := byID[pyx.GetS(row, "id")]
		if original == nil {
			continue
		}
		decision := decisions[pyx.GetS(row, "id")]
		scoped := pyx.DeepCopyM(original)
		scoped["kind"] = pyx.Get(row, "kind")
		var qs []pyx.M
		for _, q := range questions {
			if QuestionInScope(q, scoped) || (!pyx.Has(q, "effect") && len(pyx.GetL(q, "rowIds")) == 0 &&
				pyx.GetS(q, "objectId") == "" && len(pyx.GetL(q, "parameterBindings")) == 0) {
				qs = append(qs, q)
			}
		}
		missing := []pyx.M{}
		for _, q := range qs {
			if kind := pyx.GetS(q, "kind"); kind == "engineering" || kind == "documents" || kind == "technical" {
				if !(matchedQuestions[pyx.GetS(q, "id")] && pyx.GetS(q, "cause") == "measurement_not_performed") {
					missing = append(missing, q)
				}
			}
		}
		rejectedNumber := false
		for _, b := range vor.RowBindings(original) {
			if negativeFields[b] {
				rejectedNumber = true
			}
		}
		reasonParts := []string{}
		seenReason := map[string]bool{}
		addReason := func(s string) {
			if s != "" && !seenReason[s] {
				seenReason[s] = true
				reasonParts = append(reasonParts, s)
			}
		}
		for _, q := range qs {
			addReason(pyx.GetS(q, "requestedDocumentOrParameter"))
		}
		if decision != nil && pyx.GetS(decision, "verdict") != "pass" {
			addReason(pyx.GetS(decision, "reason"))
		}
		for _, p := range reviews {
			for _, c := range pyx.GetL(p, "entityChecks") {
				cm := c.(pyx.M)
				if pyx.GetS(cm, "verdict") == "pass" {
					continue
				}
				key := [2]string{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}
				for _, b := range vor.RowBindings(original) {
					if b == key {
						addReason("Не подтверждено числовое основание: " + pyx.GetS(cm, "reason"))
					}
				}
			}
		}
		for _, pair := range negativeRules {
			c := pair[0].(pyx.M)
			scope := pyx.ToStrList(pair[1])
			if containsStrL(pyx.ToStrList(pyx.Get(c, "rowIds")), pyx.GetS(row, "id")) || containsStrL(scope, pyx.GetS(row, "id")) {
				addReason(pyx.GetS(c, "reason"))
			}
		}
		for _, f := range pyx.GetL(output, "findings") {
			fm := f.(pyx.M)
			if !containsStrL(pyx.ToStrList(pyx.Get(fm, "rowIds")), pyx.GetS(row, "id")) {
				continue
			}
			c := findings[pyx.GetS(fm, "id")]
			if c != nil && pyx.GetS(c, "status") != "suitable" {
				addReason(pyx.GetS(c, "reason"))
			}
		}
		reason := joinNonEmpty(reasonParts)
		if reason == "" {
			reason = "Проверить основание и применимость расчёта позиции."
		}
		technical := []pyx.M{}
		for _, q := range qs {
			if owner, _ := QuestionOwner(q, entities, scopeRows); owner == "internal" {
				technical = append(technical, q)
			}
		}
		engineering := []pyx.M{}
		for _, q := range missing {
			if owner, _ := QuestionOwner(q, entities, scopeRows); owner == "engineer" {
				engineering = append(engineering, q)
			}
		}
		evidenceHit := false
		for _, c := range pyx.ToStrList(pyx.Get(row, "checks")) {
			if repairEvidenceCodes[c] {
				evidenceHit = true
			}
		}
		internalOnly := (len(technical) > 0 || evidenceHit) && len(engineering) == 0
		requiresEngineer := len(engineering) > 0 || (!internalOnly && (rejectedNumber || pyx.Get(row, "programCalculatedQuantity") == nil))
		owner := "system"
		if internalOnly {
			owner = "internal"
		} else if len(engineering) > 0 || rejectedNumber || pyx.Get(row, "programCalculatedQuantity") == nil {
			owner = "engineer"
		}
		remarks = append(remarks, pyx.M{"rowId": pyx.Get(row, "id"), "reason": reason,
			"requiresEngineer": requiresEngineer, "owner": owner})
		if r.ReviewRemarks {
			approvalPending := pyx.GetB(row, "requiresDesignerApproval") && pyx.Get(row, "designerApprovalRef") == nil
			task := pyx.M(nil)
			if decision != nil && !rejectedNumber && !approvalPending {
				rejected := map[[2]string]bool{}
				for k := range negativeFields {
					rejected[k] = true
				}
				task = vor.RemarkPlanRow(original, row, toAnyListOfM(qs), result, state, rejected)
			}
			if task != nil {
				candidates = append(candidates, pyx.GetS(row, "id"))
				reviewTasks[pyx.GetS(row, "id")] = task
			} else {
				blocked = append(blocked, pyx.M{"rowId": pyx.Get(row, "id"), "reason": reason})
			}
			continue
		}
		if len(missing) > 0 || rejectedNumber || pyx.Get(row, "programCalculatedQuantity") == nil ||
			(pyx.GetB(row, "requiresDesignerApproval") && pyx.Get(row, "designerApprovalRef") == nil) ||
			decision == nil {
			blocked = append(blocked, pyx.M{"rowId": pyx.Get(row, "id"), "reason": reason})
			continue
		}
		badCheck := false
		for _, code := range pyx.ToStrList(pyx.Get(row, "checks")) {
			if len(code) < len("three_agent_") || code[:len("three_agent_")] != "three_agent_" {
				if !repairEvidenceCodes[code] {
					badCheck = true
				}
			}
		}
		if badCheck {
			blocked = append(blocked, pyx.M{"rowId": pyx.Get(row, "id"), "reason": reason})
			continue
		}
		unscoped := false
		for _, q := range qs {
			if len(pyx.GetL(q, "rowIds")) == 0 && len(pyx.GetL(q, "parameterBindings")) == 0 && pyx.GetS(q, "objectId") == "" {
				unscoped = true
			}
		}
		if len(qs) > 0 && unscoped {
			blocked = append(blocked, pyx.M{"rowId": pyx.Get(row, "id"), "reason": "Нужно уточнить область замечания: " + reason})
			continue
		}
		candidates = append(candidates, pyx.GetS(row, "id"))
	}
	r.Value["blockedRows"] = blocked
	r.Value["remainingRemarks"] = remarks
	if summarize {
		return nil
	}
	r.Sync()
	if r.Inherited != nil {
		if len(remarks) > 0 {
			r.Value["status"] = "draft_with_remarks"
		} else {
			r.Value["status"] = "resolved"
		}
		return nil
	}
	if r.ReviewRemarks {
		sort.Strings(candidates)
		if len(candidates) > 12 {
			candidates = candidates[:12]
		}
	}
	eligible := map[string]bool{}
	for _, id := range candidates {
		eligible[id] = true
	}
	filteredCandidates := []string{}
	for _, id := range candidates {
		scope := vor.ExpandScope(output, []string{id})
		ok := true
		for s := range scope {
			if !eligible[s] {
				ok = false
			}
		}
		if ok {
			filteredCandidates = append(filteredCandidates, id)
		}
	}
	candidates = filteredCandidates
	if len(candidates) == 0 {
		if len(remarks) > 0 {
			allInternal := true
			for _, remarkAny := range remarks {
				if pyx.GetS(remarkAny.(pyx.M), "owner") != "internal" {
					allInternal = false
				}
			}
			if allInternal {
				r.Value["status"] = "technical_stop"
			} else {
				r.Value["status"] = "awaiting_data"
			}
		} else {
			r.Value["status"] = "not_needed"
		}
		return nil
	}
	ids := map[string]bool{}
	for _, id := range candidates {
		ids[id] = true
	}
	entitySet := map[string]bool{}
	pageSet := map[pyx.RefKey]bool{}
	for _, rowAny := range raw {
		row, ok := rowAny.(pyx.M)
		if !ok || !ids[pyx.GetS(row, "id")] {
			continue
		}
		for _, e := range pyx.GetL(row, "entityIds") {
			entitySet[pyx.Str(e)] = true
		}
		for _, s := range rowRefs(row) {
			if sm, ok := s.(pyx.M); ok {
				pageSet[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
			}
		}
	}
	entitiesList := sortedKeys(entitySet)
	pagesList := []pyx.RefKey{}
	for k := range pageSet {
		pagesList = append(pagesList, k)
	}
	sort.Slice(pagesList, func(i, j int) bool {
		if pagesList[i].FileID != pagesList[j].FileID {
			return pagesList[i].FileID < pagesList[j].FileID
		}
		return pagesList[i].Page < pagesList[j].Page
	})
	sourcePages := pyx.L{}
	for _, k := range pagesList {
		sourcePages = append(sourcePages, pyx.M{"fileId": k.FileID, "page": k.Page})
	}
	preserved := []string{}
	for id := range byID {
		if !ids[id] {
			preserved = append(preserved, id)
		}
	}
	sort.Strings(preserved)
	rowIDs := []string{}
	for id := range ids {
		rowIDs = append(rowIDs, id)
	}
	sort.Strings(rowIDs)
	planRemarks := pyx.L{}
	for _, remarkAny := range remarks {
		rm := remarkAny.(pyx.M)
		if ids[pyx.GetS(rm, "rowId")] {
			planRemarks = append(planRemarks, pyx.DeepCopy(rm))
		}
	}
	plan := pyx.M{"rowIds": rowIDs, "preservedRowIds": preserved,
		"entityIds": toAnyList(entitiesList), "sourcePages": sourcePages, "remarks": planRemarks}
	if r.ReviewRemarks {
		tasks := pyx.L{}
		for _, id := range rowIDs {
			tasks = append(tasks, reviewTasks[id])
		}
		plan["questionReview"] = tasks
		extraPages := map[pyx.RefKey]bool{}
		for k := range pageSet {
			extraPages[k] = true
		}
		for _, taskAny := range tasks {
			task := taskAny.(pyx.M)
			for _, itemAny := range pyx.GetL(task, "inputs") {
				item := itemAny.(pyx.M)
				for _, candAny := range pyx.GetL(item, "candidates") {
					cand := candAny.(pyx.M)
					for _, ref := range pyx.GetL(cand, "sourceRefs") {
						if rm, ok := ref.(pyx.M); ok {
							extraPages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
						}
					}
				}
			}
		}
		mergedPages := []pyx.RefKey{}
		for k := range extraPages {
			mergedPages = append(mergedPages, k)
		}
		sort.Slice(mergedPages, func(i, j int) bool {
			if mergedPages[i].FileID != mergedPages[j].FileID {
				return mergedPages[i].FileID < mergedPages[j].FileID
			}
			return mergedPages[i].Page < mergedPages[j].Page
		})
		allPages := pyx.L{}
		for _, k := range mergedPages {
			allPages = append(allPages, pyx.M{"fileId": k.FileID, "page": k.Page})
		}
		plan["sourcePages"] = allPages
		for _, remarkAny := range planRemarks {
			rm := remarkAny.(pyx.M)
			rm["requiresEngineer"] = false
			rm["owner"] = "system"
		}
	}
	evidenceRows := pyx.L{}
	for _, c := range pyx.GetL(pyx.GetM(result, "engineeringEvidence"), "rowChecks") {
		cm := c.(pyx.M)
		if !ids[pyx.GetS(cm, "rowId")] {
			continue
		}
		hit := false
		for _, code := range pyx.ToStrList(pyx.Get(cm, "codes")) {
			if repairEvidenceCodes[code] {
				hit = true
			}
		}
		if hit {
			evidenceRows = append(evidenceRows, cm)
		}
	}
	if len(evidenceRows) > 0 {
		plan["engineeringEvidencePlan"] = ReviewerPlan(pyx.GetM(result, "engineeringEvidence"), rowIDs)
	}
	plan["sha256"] = Digest(plan)
	r.Value["plan"] = pyx.DeepCopy(plan)
	r.Value["baseline"] = pyx.M{"composerRows": pyx.DeepCopy(raw),
		"reviewParts": pyx.DeepCopy(reviewsAny(reviews)), "calculatedRows": pyx.DeepCopy(pyx.Get(result, "rows"))}
	r.Value["status"] = "ready"
	return pyx.DeepCopyM(plan)
}

func containsM(l pyx.L, v pyx.M) bool {
	canon := canonjson.MustCanonical(v)
	for _, item := range l {
		if canonjson.MustCanonical(item) == canon {
			return true
		}
	}
	return false
}

func joinNonEmpty(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += "; "
		}
		out += p
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Merge — порт merge.
func (r *Repair) Merge(output pyx.M, fresh pyx.M) pyx.M {
	if r.ReviewRemarks {
		return vor.RemarkMergeInputs(output, fresh, pyx.GetM(r.Value, "plan"))
	}
	plan := pyx.GetM(r.Value, "plan")
	targets := map[string]bool{}
	for _, id := range pyx.ToStrList(pyx.Get(plan, "rowIds")) {
		targets[id] = true
	}
	previous := append(pyx.L{}, pyx.GetL(output, "rows")...)
	previous = append(previous, pyx.GetL(output, "materials")...)
	incoming := append(pyx.L{}, pyx.GetL(fresh, "rows")...)
	incoming = append(incoming, pyx.GetL(fresh, "materials")...)
	incomingIDs := map[string]bool{}
	for _, rowAny := range incoming {
		if row, ok := rowAny.(pyx.M); ok {
			incomingIDs[pyx.GetS(row, "id")] = true
		}
	}
	for id := range targets {
		if !incomingIDs[id] {
			panic(rb("three_agent_repair_row_disposition_missing"))
		}
	}
	var preserved []pyx.M
	for _, rowAny := range previous {
		if row, ok := rowAny.(pyx.M); ok && !targets[pyx.GetS(row, "id")] {
			preserved = append(preserved, row)
		}
	}
	ids := map[string]bool{}
	operations := map[[2]string]bool{}
	for _, row := range preserved {
		ids[pyx.GetS(row, "id")] = true
		operations[[2]string{pyx.GetS(row, "objectId"), pyx.GetS(row, "operationKey")}] = true
	}
	scopePages := map[pyx.RefKey]bool{}
	for _, s := range pyx.GetL(plan, "sourcePages") {
		if sm, ok := s.(pyx.M); ok {
			scopePages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
		}
	}
	planEntities := map[string]bool{}
	for _, e := range pyx.ToStrList(pyx.Get(plan, "entityIds")) {
		planEntities[e] = true
	}
	byIDPrevious := map[string]pyx.M{}
	for _, rowAny := range previous {
		if row, ok := rowAny.(pyx.M); ok {
			byIDPrevious[pyx.GetS(row, "id")] = row
		}
	}
	for _, rowAny := range incoming {
		row, ok := rowAny.(pyx.M)
		if !ok {
			continue
		}
		extra := false
		for _, e := range pyx.GetL(row, "entityIds") {
			if !planEntities[pyx.Str(e)] {
				extra = true
			}
		}
		if extra {
			panic(rb("three_agent_repair_scope_violation"))
		}
		if targets[pyx.GetS(row, "id")] {
			prev := byIDPrevious[pyx.GetS(row, "id")]
			if prev != nil && pyx.GetS(row, "objectId") != pyx.GetS(prev, "objectId") {
				panic(rb("three_agent_repair_scope_violation"))
			}
		}
		op := [2]string{pyx.GetS(row, "objectId"), pyx.GetS(row, "operationKey")}
		if ids[pyx.GetS(row, "id")] || operations[op] {
			panic(rb("three_agent_repair_scope_violation"))
		}
		if !targets[pyx.GetS(row, "id")] {
			overlap := false
			for _, e := range pyx.GetL(row, "entityIds") {
				if planEntities[pyx.Str(e)] {
					overlap = true
				}
			}
			pageOverlap := false
			for _, s := range rowRefs(row) {
				if sm, ok := s.(pyx.M); ok && scopePages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] {
					pageOverlap = true
				}
			}
			if !overlap && !pageOverlap {
				panic(rb("three_agent_repair_scope_violation"))
			}
		}
		ids[pyx.GetS(row, "id")] = true
		operations[op] = true
	}
	allowed := map[string]bool{}
	for id := range incomingIDs {
		allowed[id] = true
	}
	merged := pyx.DeepCopyM(output)
	for _, group := range []string{"rows", "materials"} {
		kept := pyx.L{}
		for _, rowAny := range pyx.GetL(merged, group) {
			if row, ok := rowAny.(pyx.M); ok && !targets[pyx.GetS(row, "id")] {
				kept = append(kept, row)
			}
		}
		merged[group] = append(kept, pyx.DeepCopyL(pyx.GetL(fresh, group))...)
	}
	if pyx.Has(output, "assumptions") || pyx.Has(fresh, "assumptions") {
		merged["assumptions"] = assumptions.MergeProposals(pyx.GetL(output, "assumptions"),
			pyx.GetL(fresh, "assumptions"), targets, allowed)
	}
	vor.MergeAux(merged, fresh, targets, allowed, false)
	for _, group := range []string{"formulaResearch", "referencePlan"} {
		for _, itemAny := range pyx.GetL(fresh, group) {
			if item, ok := itemAny.(pyx.M); ok && !allowed[pyx.GetS(item, "rowId")] {
				panic(rb("three_agent_repair_scope_violation"))
			}
		}
		kept := pyx.L{}
		for _, itemAny := range pyx.GetL(merged, group) {
			if item, ok := itemAny.(pyx.M); ok && !targets[pyx.GetS(item, "rowId")] {
				kept = append(kept, item)
			}
		}
		merged[group] = append(kept, pyx.DeepCopyL(pyx.GetL(fresh, group))...)
	}
	for _, group := range []string{"findings", "workSuggestions", "unknowns"} {
		kept := pyx.L{}
		for _, itemAny := range pyx.GetL(merged, group) {
			item, ok := itemAny.(pyx.M)
			if !ok {
				continue
			}
			rows := map[string]bool{}
			for _, id := range pyx.GetL(item, "rowIds") {
				rows[pyx.Str(id)] = true
			}
			if len(rows) > 0 {
				subset := true
				for id := range rows {
					if !targets[id] {
						subset = false
					}
				}
				if subset {
					continue
				}
			}
			value := pyx.DeepCopyM(item)
			if len(rows) > 0 {
				keptRows := pyx.L{}
				for _, id := range pyx.GetL(item, "rowIds") {
					if !targets[pyx.Str(id)] {
						keptRows = append(keptRows, id)
					}
				}
				value["rowIds"] = keptRows
			}
			kept = append(kept, value)
		}
		for _, itemAny := range pyx.GetL(fresh, group) {
			if item, ok := itemAny.(pyx.M); ok {
				for _, id := range pyx.GetL(item, "rowIds") {
					if !allowed[pyx.Str(id)] {
						panic(rb("three_agent_repair_scope_violation"))
					}
				}
			}
		}
		old := map[string]pyx.M{}
		for _, itemAny := range kept {
			if item, ok := itemAny.(pyx.M); ok {
				old[pyx.GetS(item, "id")] = item
			}
		}
		for _, itemAny := range pyx.GetL(fresh, group) {
			if item, ok := itemAny.(pyx.M); ok {
				if existing, dup := old[pyx.GetS(item, "id")]; dup &&
					canonjson.MustCanonical(existing) != canonjson.MustCanonical(item) {
					panic(rb("three_agent_repair_aux_identity_conflict"))
				}
			}
		}
		result := kept
		for _, itemAny := range pyx.GetL(fresh, group) {
			if item, ok := itemAny.(pyx.M); ok {
				if _, dup := old[pyx.GetS(item, "id")]; !dup {
					result = append(result, pyx.DeepCopy(item))
				}
			}
		}
		merged[group] = result
	}
	if pyx.Has(fresh, "referenceResolution") {
		merged["referenceResolution"] = pyx.DeepCopy(pyx.Get(fresh, "referenceResolution"))
		merged["internetSearch"] = pyx.DeepCopy(pyx.Get(fresh, "internetSearch"))
	}
	return merged
}

// RetainedReviews — порт retained_reviews.
func (r *Repair) RetainedReviews(reviews []pyx.M, rows []pyx.M, output pyx.M, targets map[string]bool) []pyx.M {
	if targets == nil {
		targets = map[string]bool{}
		for _, id := range pyx.ToStrList(pyx.Get(pyx.GetM(r.Value, "plan"), "rowIds")) {
			targets[id] = true
		}
	}
	var keptRows []pyx.M
	for _, row := range rows {
		if !targets[pyx.GetS(row, "id")] {
			keptRows = append(keptRows, row)
		}
	}
	used := map[[2]string]bool{}
	for _, row := range keptRows {
		for _, b := range vor.RowBindings(row) {
			used[b] = true
		}
	}
	retained := make([]pyx.M, len(reviews))
	for i, review := range reviews {
		retained[i] = pyx.DeepCopyM(review)
	}
	keptIDs := map[string]bool{}
	for _, row := range keptRows {
		keptIDs[pyx.GetS(row, "id")] = true
	}
	for _, part := range retained {
		superseded := []string{}
		for _, id := range pyx.ToStrList(pyx.Get(part, "rowScope")) {
			if targets[id] {
				superseded = append(superseded, id)
			}
		}
		sort.Strings(superseded)
		part["repairSupersededRows"] = toAnyList(superseded)
		scope := pyx.L{}
		for _, id := range pyx.GetL(part, "rowScope") {
			if !targets[pyx.Str(id)] {
				scope = append(scope, id)
			}
		}
		part["rowScope"] = scope
		rowChecks := pyx.L{}
		for _, c := range pyx.GetL(part, "rowChecks") {
			if cm, ok := c.(pyx.M); ok && !targets[pyx.GetS(cm, "rowId")] {
				rowChecks = append(rowChecks, c)
			}
		}
		part["rowChecks"] = rowChecks
		entityChecks := pyx.L{}
		for _, c := range pyx.GetL(part, "entityChecks") {
			if cm, ok := c.(pyx.M); ok && used[[2]string{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}] {
				entityChecks = append(entityChecks, c)
			}
		}
		part["entityChecks"] = entityChecks
		findingChecks := pyx.L{}
		for _, c := range pyx.GetL(part, "findingChecks") {
			cm, ok := c.(pyx.M)
			if !ok {
				continue
			}
			keep := false
			for _, f := range pyx.GetL(output, "findings") {
				fm, ok := f.(pyx.M)
				if !ok || pyx.GetS(fm, "id") != pyx.GetS(cm, "findingId") {
					continue
				}
				for _, rid := range pyx.GetL(fm, "rowIds") {
					if containsStrL(pyx.ToStrList(scope), pyx.Str(rid)) {
						keep = true
					}
				}
			}
			if keep {
				findingChecks = append(findingChecks, c)
			}
		}
		part["findingChecks"] = findingChecks
		if !r.ReviewRemarks {
			unknowns := pyx.L{}
			for _, q := range pyx.GetL(part, "unknowns") {
				qm, ok := q.(pyx.M)
				if !ok {
					continue
				}
				if len(pyx.GetL(qm, "rowIds")) == 0 {
					unknowns = append(unknowns, q)
					continue
				}
				outside := false
				for _, id := range pyx.GetL(qm, "rowIds") {
					if !targets[pyx.Str(id)] {
						outside = true
					}
				}
				if outside {
					unknowns = append(unknowns, q)
				}
			}
			part["unknowns"] = unknowns
		}
		// coordination sectionChecks/ancillaryReviews: без политик поля отсутствуют.
	}
	return retained
}

// Remaining — порт remaining.
func (r *Repair) Remaining(result pyx.M, output pyx.M, state pyx.M, reviews []pyx.M, technical bool) {
	if !r.Active {
		return
	}
	r.Sync()
	r.Plan(result, output, state, reviews, true)
	remarks := r.Value["remainingRemarks"]
	if technical {
		if pyx.Num(r.Value["usedCycles"]) != 0 {
			r.Value["status"] = "technical_stop"
		} else {
			r.Value["status"] = "awaiting_response"
		}
	} else if pyx.Num(r.Value["usedCycles"]) != 0 {
		if sizeOf(remarks) > 0 {
			r.Value["status"] = "draft_with_remarks"
		} else {
			r.Value["status"] = "resolved"
		}
	} else if sizeOf(remarks) > 0 {
		allInternal := true
		for _, remarkAny := range pyx.ToList(remarks) {
			if pyx.GetS(remarkAny.(pyx.M), "owner") != "internal" {
				allInternal = false
			}
		}
		if allInternal {
			r.Value["status"] = "technical_stop"
		} else {
			r.Value["status"] = "awaiting_data"
		}
	} else {
		r.Value["status"] = "not_needed"
	}
}

func sizeOf(v any) int { return len(pyx.ToList(v)) }

// Report — порт report.
func (r *Repair) Report(result pyx.M) pyx.M {
	if !r.Active {
		return nil
	}
	r.Sync()
	value := pyx.DeepCopyM(r.Value)
	if result != nil {
		filtered := pyx.L{}
		for _, v := range pyx.GetL(value, "remainingRemarks") {
			vm, ok := v.(pyx.M)
			if !ok {
				continue
			}
			for _, rowAny := range pyx.GetL(result, "rows") {
				row, ok := rowAny.(pyx.M)
				if ok && pyx.GetS(row, "id") == pyx.GetS(vm, "rowId") && pyx.GetS(row, "status") != "confirmed" {
					filtered = append(filtered, v)
				}
			}
		}
		value["remainingRemarks"] = filtered
	}
	before := map[string]pyx.M{}
	if baseline := pyx.GetM(value, "baseline"); baseline != nil {
		for _, rowAny := range pyx.GetL(baseline, "calculatedRows") {
			if row, ok := rowAny.(pyx.M); ok && pyx.GetS(row, "status") == "confirmed" {
				before[pyx.GetS(row, "id")] = row
			}
		}
	}
	invalidated := []string{}
	if result != nil && pyx.Num(value["usedCycles"]) != 0 {
		for _, rowAny := range pyx.GetL(result, "rows") {
			row, ok := rowAny.(pyx.M)
			if !ok {
				continue
			}
			if before[pyx.GetS(row, "id")] != nil && pyx.Get(row, "quantity") == nil &&
				pyx.Get(row, "programCalculatedQuantity") != nil {
				invalidated = append(invalidated, pyx.GetS(row, "id"))
			}
		}
	}
	value["invalidatedRows"] = toAnyList(invalidated)
	return value
}

var _ = contracts.NewBlock
