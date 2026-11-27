// Порт remark_review.py: ограниченный разбор недостающих входов после первого
// прохода проверяющего. Режим verified_inputs: только явно переданные кандидаты.
package vor

import (
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// RemarkReviewPolicy — порт remark_review.POLICY.
var RemarkReviewPolicy = pyx.M{"version": "INZH-REMARK-REVIEW-2026.11-07.1", "mode": "verified_inputs"}

const (
	remarkMaxRows       = 12
	remarkMaxCandidates = 8
)

// RemarkReviewEnabled — порт remark_review.enabled.
func RemarkReviewEnabled(manifest pyx.M) bool {
	pin := pyx.Get(manifest, "threeAgentRemarkReviewPolicy")
	if pin == nil {
		return false
	}
	if canonjson.MustCanonical(pin) != canonjson.MustCanonical(RemarkReviewPolicy) || pyx.Get(manifest, "threeAgentRepairPolicy") == nil {
		panic(rb("three_agent_remark_review_policy_invalid"))
	}
	return true
}

func remarkPages(refs pyx.L) map[pyx.RefKey]bool {
	out := map[pyx.RefKey]bool{}
	for _, r := range refs {
		rm, _ := r.(pyx.M)
		if rm != nil {
			out[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	return out
}

// RemarkPlanRow — порт remark_review.plan_row: план разбора одной строки
// или nil, если строка не подходит под режим.
// rejectedFields — множество "entityId\x00field" уже отклонённых привязок.
func RemarkPlanRow(original pyx.M, row pyx.M, questions pyx.L, result pyx.M, state pyx.M, rejectedFields map[[2]string]bool) pyx.M {
	if pyx.Get(row, "programCalculatedQuantity") != nil || pyx.GetM(original, "calculationChain") != nil {
		return nil
	}
	if pyx.GetS(pyx.GetM(row, "draftCalculation"), "status") == "assumed" {
		return nil
	}
	generated := map[string]bool{}
	for _, q := range pyx.GetL(result, "calculationQuestions") {
		qm, _ := q.(pyx.M)
		if qm != nil {
			generated[pyx.GetS(qm, "id")] = true
		}
	}
	if len(questions) == 0 {
		return nil
	}
	for _, q := range questions {
		qm, _ := q.(pyx.M)
		if qm == nil || !generated[pyx.GetS(qm, "id")] {
			return nil
		}
	}
	allowedChecks := map[string]bool{"missing_numeric_input": true, "three_agent_engineering_review_pending": true}
	for _, q := range questions {
		qm := q.(pyx.M)
		allowedChecks["three_agent_question_pending:"+pyx.GetS(qm, "id")] = true
	}
	for _, c := range pyx.GetL(row, "checks") {
		if !allowedChecks[pyx.Str(c)] {
			return nil
		}
	}
	missing := map[string]pyx.M{}
	for _, v := range pyx.GetL(row, "inputDetails") {
		vm, _ := v.(pyx.M)
		if vm != nil && pyx.GetS(vm, "status") == "missing" {
			missing[pyx.GetS(vm, "variable")] = vm
		}
	}
	unknown := []string{}
	for _, i := range pyx.GetL(original, "inputs") {
		im, _ := i.(pyx.M)
		if im != nil && pyx.GetS(im, "valueSource") == "unknown" {
			unknown = append(unknown, pyx.GetS(im, "variable"))
		}
	}
	if len(unknown) == 0 || !sameStringSet(unknown, keysOf(missing)) {
		return nil
	}
	type key struct{ eid, field string }
	numeric := map[key]pyx.M{}
	for _, c := range pyx.GetL(pyx.GetM(result, "numericSourceReview"), "checks") {
		cm, _ := c.(pyx.M)
		if cm != nil {
			numeric[key{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}] = cm
		}
	}
	entities := map[string]pyx.M{}
	for _, e := range pyx.GetL(state, "entities") {
		em, _ := e.(pyx.M)
		if em != nil {
			entities[pyx.GetS(em, "id")] = em
		}
	}
	readable := map[pyx.RefKey]bool{}
	for _, p := range pyx.GetL(state, "coverage") {
		pm, _ := p.(pyx.M)
		if pm != nil && pyx.GetS(pm, "status") == "read" {
			readable[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
		}
	}
	documents := map[string]bool{}
	for _, d := range pyx.GetL(state, "documents") {
		dm, _ := d.(pyx.M)
		if dm == nil {
			continue
		}
		t := pyx.GetS(dm, "type")
		if (t == "design" || t == "tz" || t == "survey") && pyx.Get(dm, "isCurrent") == true && pyx.Get(dm, "readable") == true {
			documents[pyx.GetS(dm, "fileId")] = true
		}
	}
	if inventory := pyx.GetM(result, "sourceInventory"); inventory != nil {
		for p := range readable {
			_ = p
		}
		filtered := map[pyx.RefKey]bool{}
		for _, p := range pyx.GetL(inventory, "pages") {
			pm, _ := p.(pyx.M)
			if pm == nil {
				continue
			}
			k := pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}
			roles := pyx.GetL(pm, "roles")
			isComparisonOnly := len(roles) == 1 && pyx.Str(roles[0]) == "comparison"
			if readable[k] && pyx.GetS(pm, "versionStatus") == "working" && pyx.GetS(pm, "suitability") != "unreadable" && !isComparisonOnly {
				filtered[k] = true
			}
		}
		readable = filtered
	}
	proposals := pyx.L{}
	for _, variable := range unknown {
		candidates := pyx.L{}
		expected := formula.Unit(pyx.Get(missing[variable], "expectedUnit"))
		if expected == "" {
			return nil
		}
		entityIDs := uniqueStrings(pyx.ToStrList(pyx.Get(original, "entityIds")))
		for _, entityID := range entityIDs {
			entity := entities[entityID]
			k := key{entityID, variable}
			check := numeric[k]
			if entity == nil || rejectedFields[[2]string{entityID, variable}] || pyx.GetS(check, "status") != "matched_native" && pyx.GetS(check, "status") != "matched_ocr" || !pyx.GetB(check, "quantityInputAllowed") {
				continue
			}
			value := pyx.Get(pyx.GetM(entity, "values"), variable)
			refs := pyx.GetL(entity, "sourceRefs")
			if value == nil || pyx.Str(value) != pyx.GetS(check, "value") || len(refs) == 0 || !pyx.Subset(remarkPages(refs), readable) {
				continue
			}
			foreign := false
			for _, r := range refs {
				rm, _ := r.(pyx.M)
				if rm != nil && !documents[pyx.GetS(rm, "fileId")] {
					foreign = true
				}
			}
			if foreign {
				continue
			}
			if !MeasurementField(entity, variable) || formula.Unit(ParameterUnit(entity, variable)) != expected ||
				UnselectedBinding(entityID, variable, pyx.L{entity}) {
				continue
			}
			candidates = append(candidates, pyx.M{"entityId": entityID, "field": variable, "value": value,
				"unit": expected, "sourceRefs": pyx.DeepCopy(refs)})
		}
		if len(candidates) == 0 || len(candidates) > remarkMaxCandidates {
			return nil
		}
		proposals = append(proposals, pyx.M{"variable": variable, "candidates": candidates})
	}
	qs := pyx.L{}
	for _, q := range questions {
		qm := q.(pyx.M)
		qs = append(qs, pyx.M{"id": pyx.Get(qm, "id"), "request": pyx.Get(qm, "requestedDocumentOrParameter")})
	}
	return pyx.M{"rowId": pyx.Get(row, "id"), "questions": qs, "inputs": proposals}
}

func keysOf(m map[string]pyx.M) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func sameStringSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := map[string]bool{}
	for _, s := range a {
		as[s] = true
	}
	for _, s := range b {
		if !as[s] {
			return false
		}
	}
	return true
}

// RemarkMergeInputs — порт remark_review.merge_inputs: копирует только
// разрешённые привязки из оплаченного ответа.
func RemarkMergeInputs(output pyx.M, fresh pyx.M, plan pyx.M) pyx.M {
	revised := pyx.DeepCopyM(output)
	planned := map[string]pyx.M{}
	for _, p := range pyx.GetL(plan, "questionReview") {
		pm, _ := p.(pyx.M)
		if pm != nil {
			planned[pyx.GetS(pm, "rowId")] = pm
		}
	}
	replacements := map[string]pyx.L{}
	for _, group := range []string{"rows", "materials"} {
		incoming := map[string]pyx.M{}
		for _, row := range pyx.GetL(fresh, group) {
			rm, _ := row.(pyx.M)
			if rm != nil {
				incoming[pyx.GetS(rm, "id")] = rm
			}
		}
		for _, rowAny := range pyx.GetL(revised, group) {
			row, ok := rowAny.(pyx.M)
			if !ok {
				continue
			}
			task := planned[pyx.GetS(row, "id")]
			proposed := incoming[pyx.GetS(row, "id")]
			if task == nil || proposed == nil {
				continue
			}
			byVariable := map[string]pyx.M{}
			for _, v := range pyx.GetL(proposed, "inputs") {
				vm, _ := v.(pyx.M)
				if vm != nil {
					byVariable[pyx.GetS(vm, "variable")] = vm
				}
			}
			accepted := map[string]pyx.M{}
			for _, itemAny := range pyx.GetL(task, "inputs") {
				item := itemAny.(pyx.M)
				variable := pyx.GetS(item, "variable")
				answer := byVariable[variable]
				if answer == nil {
					continue
				}
				if pyx.GetS(answer, "valueSource") != "entity" {
					continue
				}
				for _, c := range pyx.GetL(item, "candidates") {
					cm := c.(pyx.M)
					if pyx.GetS(answer, "entityId") == pyx.GetS(cm, "entityId") && pyx.GetS(answer, "field") == pyx.GetS(cm, "field") {
						accepted[variable] = answer
					}
				}
			}
			if len(accepted) == len(pyx.GetL(task, "inputs")) {
				newInputs := pyx.L{}
				for _, v := range pyx.GetL(row, "inputs") {
					vm := v.(pyx.M)
					variable := pyx.GetS(vm, "variable")
					if a, ok := accepted[variable]; ok {
						newInputs = append(newInputs, pyx.DeepCopy(a))
					} else {
						newInputs = append(newInputs, pyx.DeepCopy(vm))
					}
				}
				replacements[pyx.GetS(row, "id")] = newInputs
			}
		}
	}
	for _, rowAny := range append(pyx.GetL(revised, "rows"), pyx.GetL(revised, "materials")...) {
		row, ok := rowAny.(pyx.M)
		if !ok {
			continue
		}
		rowID := pyx.GetS(row, "id")
		newInputs, ok := replacements[rowID]
		if !ok {
			continue
		}
		scope := ExpandScope(output, []string{rowID})
		if len(scope) <= len(replacements) {
			all := true
			for id := range scope {
				if _, ok := replacements[id]; !ok {
					all = false
				}
			}
			if all {
				row["inputs"] = newInputs
			}
		}
	}
	return revised
}
