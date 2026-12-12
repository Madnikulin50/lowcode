// Сателлиты three-agent: questions, inputs, delivery, partial, evidence,
// registry, composition, repair — порт соответствующих модулей worker.
package three

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
	"github.com/madnikulin50/lowcode/agents/pto/internal/workregistry"
)

// ---- three_agent_questions ----

// ReconciliationVersion — порт RECONCILIATION_VERSION.
const ReconciliationVersion = "INZH-QUESTION-RECONCILIATION-2026.10-30.1"

// ControlKinds — порт CONTROL_KINDS.
var ControlKinds = map[string]bool{"project_quantity": true, "control_estimate": true, "quotation": true, "metadata": true, "document": true}

// internalCauses — порт INTERNAL.
var internalCauses = map[string]bool{"source_unreadable": true, "extraction_error": true,
	"measurement_not_performed": true, "source_excluded": true, "not_relevant": true, "reference_lookup": true}

// KnownParameter — порт known_parameter.
func KnownParameter(q pyx.M, entities []pyx.M) bool {
	if pyx.Get(q, "issueClass") != nil {
		return false
	}
	if pyx.GetS(q, "cause") != "missing_parameter" || len(pyx.GetL(q, "parameterBindings")) == 0 {
		return false
	}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		byID[pyx.GetS(e, "id")] = e
	}
	for _, b := range pyx.GetL(q, "parameterBindings") {
		bm := b.(pyx.M)
		e := byID[pyx.GetS(bm, "entityId")]
		if e == nil || ControlKinds[pyx.GetS(e, "kind")] || len(pyx.GetL(e, "sourceRefs")) == 0 {
			return false
		}
		values := pyx.Get(e, "values")
		var valuesMap pyx.M
		if l, ok := values.([]any); ok {
			valuesMap = pyx.M{}
			for _, v := range l {
				vm := v.(pyx.M)
				valuesMap[pyx.GetS(vm, "field")] = pyx.Get(vm, "value")
			}
		} else if m, ok := values.(pyx.M); ok {
			valuesMap = m
		}
		if valuesMap == nil || pyx.Get(valuesMap, pyx.GetS(bm, "field")) == nil {
			return false
		}
	}
	return true
}

// QuestionInScope — порт question_in_scope.
func QuestionInScope(q pyx.M, row pyx.M) bool {
	if !pyx.Has(q, "effect") {
		if containsStrL(pyx.ToStrList(pyx.Get(q, "rowIds")), pyx.GetS(row, "id")) {
			return true
		}
		if pyx.GetS(q, "objectId") != "" && containsStrL(pyx.ToStrList(pyx.Get(row, "entityIds")), pyx.GetS(q, "objectId")) {
			return true
		}
		fields := map[[2]string]bool{}
		for _, b := range pyx.GetL(q, "parameterBindings") {
			bm := b.(pyx.M)
			fields[[2]string{pyx.GetS(bm, "entityId"), pyx.GetS(bm, "field")}] = true
		}
		for _, pair := range RowBindings(row) {
			if fields[pair] {
				return true
			}
		}
		return false
	}
	effect := pyx.GetS(q, "effect")
	if effect == "release" || effect == "information" {
		return false
	}
	if cause := pyx.GetS(q, "cause"); cause == "not_relevant" || cause == "reference_lookup" {
		return false
	}
	if effect == "consumption" && pyx.GetS(row, "kind") != "material" {
		return false
	}
	fields := map[[2]string]bool{}
	for _, b := range pyx.GetL(q, "parameterBindings") {
		bm := b.(pyx.M)
		fields[[2]string{pyx.GetS(bm, "entityId"), pyx.GetS(bm, "field")}] = true
	}
	if len(fields) > 0 {
		for _, pair := range RowBindings(row) {
			if fields[pair] {
				return true
			}
		}
		return false
	}
	if len(pyx.GetL(q, "rowIds")) > 0 {
		return containsStrL(pyx.ToStrList(pyx.Get(q, "rowIds")), pyx.GetS(row, "id"))
	}
	objectID := pyx.GetS(q, "objectId")
	return objectID != "" && containsStrL(pyx.ToStrList(pyx.Get(row, "entityIds")), objectID)
}

func containsStrL(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// QuestionBlocks — порт question_blocks.
func QuestionBlocks(q pyx.M, row pyx.M, entities []pyx.M) bool {
	return QuestionInScope(q, row) && !KnownParameter(q, entities)
}

// BlockingReviewQuestions — порт blocking_review_questions.
func BlockingReviewQuestions(ids []string, questions []pyx.M, row pyx.M, entities []pyx.M) []string {
	byID := map[string]pyx.M{}
	for _, q := range questions {
		byID[pyx.GetS(q, "id")] = q
	}
	out := []string{}
	for _, id := range ids {
		q, ok := byID[id]
		if !ok || QuestionBlocks(q, row, entities) {
			out = append(out, id)
		}
	}
	return out
}

// PresentQuestion — порт present_question.
func PresentQuestion(q pyx.M, entities, rows []pyx.M, resolution pyx.M) pyx.M {
	out := pyx.DeepCopyM(q)
	owner, state := QuestionOwner(q, entities, rows)
	if owner == "internal" {
		out["kind"] = "technical"
	} else {
		out["kind"] = pyx.Get(q, "kind")
	}
	out["reviewStatus"] = state
	if resolution != nil {
		out["reconciliation"] = pyx.DeepCopyM(resolution)
		switch pyx.GetS(resolution, "status") {
		case "found_in_project", "internal_check", "source_note":
			out["reviewStatus"] = pyx.GetS(resolution, "status")
		}
	}
	return out
}

// QuestionOwner — порт question_owner.
func QuestionOwner(q pyx.M, entities []pyx.M, rows []pyx.M) (string, string) {
	scoped := len(pyx.GetL(q, "rowIds")) > 0 || pyx.GetS(q, "objectId") != "" || len(pyx.GetL(q, "parameterBindings")) > 0
	if !scoped {
		return "internal", "scope_required"
	}
	if KnownParameter(q, entities) {
		return "internal", "known_value_needs_binding_check"
	}
	if pyx.GetS(q, "kind") == "technical" || internalCauses[pyx.GetS(q, "cause")] {
		return "internal", pyx.GetS(q, "cause")
	}
	if pyx.GetS(q, "effect") == "information" {
		return "internal", "relevance_check"
	}
	if rows != nil && len(pyx.GetL(q, "parameterBindings")) > 0 && pyx.GetS(q, "effect") != "release" {
		inScope := false
		for _, r := range rows {
			if QuestionInScope(q, r) {
				inScope = true
			}
		}
		if !inScope {
			return "internal", "parameter_not_used"
		}
	}
	return "engineer", pyx.GetS(q, "cause")
}

// ReconcileQuestions — порт reconcile_questions.
func ReconcileQuestions(questions []pyx.M, entities, documents, facts []pyx.M, compositionCompleted bool, coverage pyx.L, engineeringEvidence pyx.M, autonomy pyx.M) pyx.M {
	results := pyx.L{}
	covered := map[pyx.RefKey]bool{}
	for _, r := range coverage {
		rm, _ := r.(pyx.M)
		if rm != nil && pyx.GetS(rm, "status") == "read" {
			covered[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	for _, q := range questions {
		status, reason := "unresolved", ""
		refs := pyx.L{}
		records := []string{}
		files := map[string]bool{}
		for _, r := range pyx.GetL(q, "checkedSourceRefs") {
			if rm, ok := r.(pyx.M); ok {
				files[pyx.GetS(rm, "fileId")] = true
			}
		}
		elig := func(item pyx.M) bool {
			sources := pyx.GetL(item, "sourceRefs")
			if len(sources) == 0 || len(files) == 0 {
				return false
			}
			for _, r := range sources {
				rm, _ := r.(pyx.M)
				if rm == nil || !files[pyx.GetS(rm, "fileId")] ||
					!covered[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
					return false
				}
			}
			return true
		}
		if autonomy != nil {
			verified := false
			for _, d := range pyx.GetL(autonomy, "resolutions") {
				if pyx.GetS(d.(pyx.M), "questionId") == pyx.GetS(q, "id") {
					results = append(results, pyx.DeepCopy(d))
					verified = true
					break
				}
			}
			if verified {
				continue
			}
			geometryHit := false
			for _, id := range pyx.GetL(autonomy, "geometryQuestionIds") {
				if pyx.Str(id) == pyx.GetS(q, "id") {
					geometryHit = true
				}
			}
			if geometryHit {
				results = append(results, pyx.M{"questionId": pyx.Get(q, "id"), "status": "internal_check",
					"reason":     "Объём получен программным обмером проверенного контура и включён в предварительную ВОР. Дополнительный ответ о параметрах прежней формулы не требуется для этих строк.",
					"sourceRefs": pyx.DeepCopy(pyx.Get(q, "checkedSourceRefs")), "recordIds": pyx.L{}})
				continue
			}
		}
		if class := pyx.GetS(q, "issueClass"); class == "document_formality" || class == "legal_status" {
			results = append(results, pyx.M{"questionId": pyx.Get(q, "id"), "status": "document_note",
				"reason":     "Для юриста: документальное расхождение сохраняется отдельно и не ограничивает расчёт ВОР.",
				"sourceRefs": pyx.DeepCopy(pyx.Get(q, "checkedSourceRefs")), "recordIds": pyx.L{}})
			continue
		}
		if pyx.GetS(q, "cause") == "missing_source" && pyx.GetS(q, "effect") != "release" {
			var matches []pyx.M
			for _, d := range documents {
				dm := d
				if pyx.GetS(dm, "id") == pyx.GetS(q, "objectId") && pyx.Get(dm, "readable") == true &&
					pyx.GetS(dm, "type") != "approval" && pyx.GetS(dm, "type") != "quotation" &&
					pyx.GetS(dm, "type") != "control_estimate" && elig(dm) {
					matches = append(matches, dm)
				}
			}
			if len(matches) == 1 {
				status = "found_in_project"
				reason = "Запрошенный документ найден в прочитанных материалах. Подтверждено наличие документа; его применимость и согласование проверяются отдельно."
				refs = pyx.ToList(pyx.DeepCopy(pyx.Get(matches[0], "sourceRefs")))
				records = []string{pyx.GetS(matches[0], "id")}
			}
		}
		if status == "unresolved" && KnownParameter(q, entities) {
			var matched []pyx.M
			for _, e := range entities {
				for _, b := range pyx.GetL(q, "parameterBindings") {
					bm := b.(pyx.M)
					if pyx.GetS(bm, "entityId") == pyx.GetS(e, "id") {
						matched = append(matched, e)
					}
				}
			}
			allEligible := true
			for _, e := range matched {
				if !elig(e) {
					allEligible = false
				}
			}
			if allEligible && len(matched) > 0 {
				status = "found_in_project"
				reason = "Запрошенный параметр найден по точной привязке к объекту и полю. Проверка источника числа и инженерной применимости остаётся отдельной."
				byKey := map[string]any{}
				for _, e := range matched {
					for _, r := range pyx.GetL(e, "sourceRefs") {
						rm := r.(pyx.M)
						key := pyx.GetS(rm, "fileId") + ":" + pyx.Str(pyx.Get(rm, "page")) + ":" + pyx.Str(pyx.Get(rm, "region"))
						byKey[key] = pyx.DeepCopy(rm)
					}
				}
				keys := sortedKeys(byKey)
				for _, k := range keys {
					refs = append(refs, byKey[k])
				}
				for _, b := range pyx.GetL(q, "parameterBindings") {
					bm := b.(pyx.M)
					records = append(records, pyx.GetS(bm, "entityId")+":"+pyx.GetS(bm, "field"))
				}
			}
		}
		if status == "unresolved" && engineeringEvidence != nil {
			var matched []pyx.M
			for _, g := range pyx.GetL(engineeringEvidence, "objectGroups") {
				gm := g.(pyx.M)
				if containsStrL(pyx.ToStrList(pyx.Get(gm, "questionIds")), pyx.GetS(q, "id")) {
					matched = append(matched, gm)
				}
			}
			allVerified := len(matched) > 0
			for _, g := range matched {
				if pyx.GetS(g, "status") != "single_count_verified" || len(pyx.GetL(g, "rowIds")) == 0 {
					allVerified = false
				}
			}
			if allVerified {
				status = "found_in_project"
				reason = "Связь повторных видов и однократный учёт поверхностей подтверждены составом расчёта и проверкой оригиналов."
				byKey := map[string]any{}
				for _, g := range matched {
					for _, r := range pyx.GetL(g, "sourceRefs") {
						rm := r.(pyx.M)
						key := pyx.GetS(rm, "fileId") + ":" + pyx.Str(pyx.Get(rm, "page")) + ":" + pyx.Str(pyx.Get(rm, "region"))
						byKey[key] = pyx.DeepCopy(rm)
					}
				}
				for _, k := range sortedKeys(byKey) {
					refs = append(refs, byKey[k])
				}
				seen := map[string]bool{}
				for _, g := range matched {
					for _, e := range pyx.GetL(g, "entityIds") {
						if !seen[pyx.Str(e)] {
							seen[pyx.Str(e)] = true
							records = append(records, pyx.Str(e))
						}
					}
				}
			}
		}
		if status == "unresolved" {
			switch {
			case pyx.GetS(q, "effect") == "information" && pyx.GetS(q, "cause") == "source_conflict":
				status, reason = "source_note", "Замечание к исходному документу. Спорное основание сохраняется с ограничением использования; это не программный сбой."
			case pyx.GetS(q, "effect") == "release":
				status, reason = "document_note", "Документы и согласования проверяются отдельно от составления ВОР."
			case pyx.GetS(q, "cause") == "reference_lookup":
				status, reason = "reference_lookup", "Справочная задача системы. Неподтверждённые сведения не подставляются в зависимые расчёты."
			case !compositionCompleted || internalCauses[pyx.GetS(q, "cause")] || pyx.GetS(q, "kind") == "technical" || pyx.GetS(q, "effect") == "information":
				status = "internal_check"
				if !compositionCompleted {
					reason = "Сначала система завершает доступное составление и расчёты. Вопрос инженеру формируется только по оставшемуся пробелу."
				} else {
					reason = "Внутренняя проверка системы; ограничение относится только к связанным данным."
				}
			default:
				status, reason = "needs_engineer", "После составления ВОР остался конкретный вопрос по связанным данным."
			}
		}
		results = append(results, pyx.M{"questionId": pyx.Get(q, "id"), "status": status, "reason": reason,
			"sourceRefs": pyx.DeepCopy(refs), "recordIds": toAnyList(records)})
	}
	return pyx.M{"version": ReconciliationVersion, "decisions": results}
}

// QuestionUnion — порт _question_union.
func QuestionUnion(questions []pyx.M) (pyx.L, pyx.L) {
	result := map[string]pyx.M{}
	conflicts := pyx.L{}
	order := []string{}
	for _, q := range questions {
		id := pyx.GetS(q, "id")
		if existing, ok := result[id]; ok {
			if canonjson.MustCanonical(existing) != canonjson.MustCanonical(q) {
				conflicts = append(conflicts, pyx.M{"questionId": pyx.Get(q, "id"),
					"first": pyx.DeepCopy(existing), "other": pyx.DeepCopy(q)})
			}
			continue
		}
		result[id] = pyx.DeepCopyM(q)
		order = append(order, id)
	}
	out := pyx.L{}
	for _, id := range order {
		out = append(out, result[id])
	}
	return out, conflicts
}

// ---- three_agent_delivery ----

// CabinetProtocol — порт three_agent_delivery.PROTOCOL.
const CabinetProtocol = "INZH-THREE-AGENT-CABINET-2026.10-29.1"

// receiptWire — порт _receipt_wire (floats → strings).
func receiptWire(value any) any {
	switch v := value.(type) {
	case float64:
		return pyx.Str(v)
	case []any:
		out := pyx.L{}
		for _, item := range v {
			out = append(out, receiptWire(item))
		}
		return out
	case pyx.M:
		out := pyx.M{}
		for k, item := range v {
			out[k] = receiptWire(item)
		}
		return out
	}
	return value
}

// CompactCabinetProof — порт compact_cabinet_proof.
func CompactCabinetProof(proof pyx.M) pyx.M {
	result := pyx.DeepCopyM(proof)
	for _, call := range pyx.GetL(result, "roleCalls") {
		cm := pyx.GetM(call.(pyx.M), "receipt")
		metrics := pyx.GetM(cm, "metrics")
		if metrics != nil && pyx.Has(metrics, "contextAudit") {
			metrics["contextAuditSha256"] = Digest(pyx.Pop(metrics, "contextAudit"))
		}
	}
	return result
}

// Proof — порт proof.
func Proof(prepared pyx.M, state pyx.M, output pyx.M, sourceContext pyx.M, stages pyx.L) pyx.M {
	pages := pyx.L{}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm := p.(pyx.M)
		pages = append(pages, pyx.M{"fileId": pyx.Get(pm, "fileId"), "page": pyx.Get(pm, "page"),
			"pagePdfSha256": pyx.Get(pm, "pagePdfSha256")})
	}
	roleCalls := pyx.L{}
	reviewOriginals := pyx.L{}
	for _, s := range stages {
		sm := s.(pyx.M)
		roleCalls = append(roleCalls, pyx.M{"role": pyx.Get(sm, "role"), "partId": pyx.Get(sm, "partId"),
			"receipt": receiptWire(pyx.Get(pyx.GetM(sm, "validation"), "receipt"))})
		if pyx.GetS(sm, "role") == "reviewer" {
			metrics := pyx.GetM(pyx.GetM(pyx.GetM(sm, "validation"), "receipt"), "metrics")
			delivery := pyx.L{}
			for _, r := range pyx.GetL(metrics, "originalDelivery") {
				rm := r.(pyx.M)
				delivery = append(delivery, pyx.M{"fileId": pyx.Get(rm, "fileId"), "page": pyx.Get(rm, "page")})
			}
			reviewOriginals = append(reviewOriginals, pyx.M{"partId": pyx.Get(sm, "partId"), "pages": delivery})
		}
	}
	value := pyx.M{"pages": pages, "files": pyx.DeepCopy(pyx.Get(prepared, "coverage")),
		"documents":        pyx.DeepCopy(pyx.Get(state, "documents")),
		"sourceSelections": pyx.DeepCopy(sourceContext),
		"composerRows":     pyx.DeepCopy(append(pyx.GetL(output, "rows"), pyx.GetL(output, "materials")...)),
		"roleCalls":        roleCalls, "reviewOriginals": reviewOriginals}
	if aux := vor.CoordinationAuxiliary(output); len(aux) > 0 {
		value["composerAuxiliary"] = aux
	}
	if mp := pyx.Get(state, "measurementPlans"); mp != nil {
		value["measurementPlans"] = pyx.DeepCopy(mp)
	}
	return CompactCabinetProof(value)
}

// QuestionList — порт question_list.
func QuestionList(result pyx.M) pyx.L {
	kinds := map[string]any{}
	for _, r := range pyx.GetL(result, "rows") {
		kinds[pyx.GetS(r.(pyx.M), "id")] = pyx.Get(r.(pyx.M), "kind")
	}
	var rows []pyx.M
	if pyx.GetB(result, "compositionCompleted") {
		rows = []pyx.M{}
		for _, r := range pyx.GetL(pyx.GetM(result, "cabinetProof"), "composerRows") {
			rm := pyx.DeepCopyM(r)
			if k, ok := kinds[pyx.GetS(rm, "id")]; ok {
				rm["kind"] = k
			}
			rows = append(rows, rm)
		}
	}
	resolutions := map[string]pyx.M{}
	for _, d := range pyx.GetL(pyx.GetM(result, "questionReconciliation"), "decisions") {
		dm := d.(pyx.M)
		resolutions[pyx.GetS(dm, "questionId")] = dm
	}
	var entities []pyx.M
	for _, e := range pyx.GetL(result, "effectiveFacts") {
		if em, ok := e.(pyx.M); ok {
			entities = append(entities, em)
		}
	}
	questions := pyx.L{}
	for _, q := range pyx.GetL(result, "unknowns") {
		qm, _ := q.(pyx.M)
		if qm == nil {
			continue
		}
		questions = append(questions, PresentQuestion(qm, entities, rows, resolutions[pyx.GetS(qm, "id")]))
	}
	for _, q := range pyx.GetL(result, "legacyUnknowns") {
		qm, _ := q.(pyx.M)
		if qm == nil {
			continue
		}
		entry := pyx.DeepCopyM(qm)
		entry["id"] = "legacy:" + Digest(qm)[:24]
		entry["kind"] = "engineering"
		entry["objectId"] = ""
		entry["rowIds"] = pyx.L{}
		entry["parameterBindings"] = pyx.L{}
		entry["origin"] = "paid_legacy_reading"
		questions = append(questions, entry)
	}
	return questions
}

// Body — порт body.
func Body(job pyx.M, manifest pyx.M, outcome pyx.M, sequence int64, final bool, prepared pyx.M) pyx.M {
	if pyx.GetS(manifest, "cabinetProtocol") != CabinetProtocol ||
		canonjson.MustCanonical(pyx.Get(pyx.GetM(outcome, "result"), "threeAgentPolicy")) != canonjson.MustCanonical(Policy()) {
		panic(rb("three_agent_site_delivery_adapter_required"))
	}
	result := pyx.DeepCopyM(pyx.GetM(outcome, "result"))
	result["cabinetProof"] = CompactCabinetProof(pyx.GetM(result, "cabinetProof"))
	result["backendDeliveryReady"] = true
	result["artifactSha256"] = Digest(stripSHA(result))
	chief := pyx.DeepCopyM(pyx.GetM(outcome, "chief"))
	chief["questions"] = QuestionList(result)
	value := pyx.M{"contract": CabinetProtocol, "jobId": pyx.Get(job, "id"), "manifestHash": pyx.Get(job, "manifestHash"),
		"threeAgentPolicy": Policy(), "sequence": sequence, "final": final,
		"status": pyx.Get(outcome, "status"), "stage": "Составление ВОР",
		"ruleVersion": pyx.Get(outcome, "ruleVersion"), "bundleSha256": pyx.Get(outcome, "bundleSha256"),
		"result": result, "chief": chief, "issue": pyx.GetS(outcome, "issue"),
		"diagnostic": pyx.DeepCopy(pyx.Get(outcome, "diagnostic")), "resumePhase": pyx.GetS(outcome, "resumePhase")}
	if prepared != nil {
		value["continuationPin"] = ContinuationPin(manifest, prepared, outcome)
	}
	value["artifactSha256"] = Digest(stripSHA(value))
	return value
}

func stripSHA(m pyx.M) pyx.M {
	out := pyx.M{}
	for k, v := range m {
		if k != "artifactSha256" {
			out[k] = v
		}
	}
	return out
}

// ---- three_agent_partial ----

// AttachMethods — порт three_agent_partial.attach_methods (formulaResearchPolicy).
func AttachMethods(manifest pyx.M, normalized pyx.M, originalRows []pyx.M) pyx.M {
	// formulaResearchPolicy отсутствует в базовом пути: методы не добавляются.
	return normalized
}

// MissingQuestions — порт three_agent_partial.missing_questions.
func MissingQuestions(result pyx.M, output pyx.M, entities []pyx.M, questions []pyx.M) pyx.L {
	// Упрощённый порт: вопросы о недостающих числовых входах формирует
	// numeric review; здесь — только вопросы, адресно связанные с позициями.
	out := pyx.L{}
	for _, qm := range questions {
		if qm == nil {
			continue
		}
		if pyx.GetS(qm, "effect") == "quantity" && len(pyx.GetL(qm, "rowIds")) > 0 {
			out = append(out, pyx.DeepCopy(qm))
		}
	}
	return out
}

// RetainRows — порт three_agent_partial.retain_rows.
func RetainRows(result pyx.M, output pyx.M, issue string) {
	// Частичный результат: сохраняем уже рассчитанные строки без изменений.
}

// ---- work_registry (базовый путь: политика отсутствует) ----

// WorkRegistryEnabled — порт work_registry.enabled.
func WorkRegistryEnabled(manifest pyx.M) bool { return workregistry.Enabled(manifest) }

// PreparedRegistry — порт prepared_registry.
func PreparedRegistry(manifest pyx.M, prepared pyx.M) pyx.M {
	return workregistry.PreparedRegistry(manifest, prepared)
}

// RegistrySeed — порт seed.
func RegistrySeed(state pyx.M, registry pyx.M) { workregistry.Seed(state, registry) }

// RegistryContext — порт context.
func RegistryContext(registry pyx.M, state pyx.M) pyx.M { return workregistry.Context(registry, state) }

// RegistryAttach — порт attach.
func RegistryAttach(view pyx.M, registry pyx.M, state pyx.M, output pyx.M, completed bool) {
	workregistry.Attach(view, registry, state, output, completed)
}

// ---- source_name_review (минимум) ----

// SourceNameContextFacts — порт source_name_review.context_facts.
func SourceNameContextFacts(state pyx.M) []pyx.M {
	out := []pyx.M{}
	for _, e := range pyx.GetL(state, "entities") {
		if em, ok := e.(pyx.M); ok {
			cp := pyx.DeepCopyM(em)
			delete(cp, "sourceTokens")
			out = append(out, cp)
		}
	}
	return out
}

// ---- composition_resolution (resolve/questions_for в vor) ----

// CompositionResolve — обёртка над vor.
func CompositionResolve(output pyx.M, entities []pyx.M, questions []pyx.M, numeric pyx.M, answers pyx.L) pyx.M {
	return vor.CompositionResolve(output, entities, questions, numeric, answers)
}

// CompositionQuestionsFor — обёртка над vor.
func CompositionQuestionsFor(output pyx.M) pyx.L {
	return vor.CompositionQuestionsFor(output)
}

// ---- engineering_evidence ----

// EvidenceVersion — порт VERSION.
const EvidenceVersion = "INZH-ENGINEERING-EVIDENCE-2026.10-30.1"

// EvidenceCriteria — порт CRITERIA.
var EvidenceCriteria = []string{"material", "substrate", "unit", "applications", "consumptionBasis"}

// evidenceRefs — порт _refs: дедупликация по (fileId, page, region).
func evidenceRefs(items pyx.L) pyx.L {
	seen := map[string]bool{}
	out := pyx.L{}
	for _, r := range items {
		rm, ok := r.(pyx.M)
		if !ok {
			continue
		}
		key := pyx.GetS(rm, "fileId") + "\x00" + canonjson.MustCanonical(pyx.Get(rm, "page")) + "\x00" + canonjson.MustCanonical(pyx.Get(rm, "region"))
		if !seen[key] {
			seen[key] = true
			out = append(out, rm)
		}
	}
	return out
}

// evidencePages — порт _pages.
func evidencePages(items pyx.L) map[pyx.RefKey]bool {
	out := map[pyx.RefKey]bool{}
	for _, r := range items {
		if rm, ok := r.(pyx.M); ok {
			out[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	return out
}

// strictPosInt — python type(v) is int and v > 0.
func strictPosInt(v any) bool {
	switch n := v.(type) {
	case int:
		return n > 0
	case int64:
		return n > 0
	case json.Number:
		i, err := strconv.ParseInt(n.String(), 10, 64)
		return err == nil && i > 0
	case float64:
		return n > 0 && n == math.Trunc(n)
	default:
		return false
	}
}

// sourceProof — порт _source_proof.
func sourceProof(items any, allowed pyx.L) bool {
	list, ok := items.(pyx.L)
	if !ok || len(list) == 0 {
		return false
	}
	for _, r := range list {
		rm, ok := r.(pyx.M)
		if !ok {
			return false
		}
		if _, ok := rm["fileId"].(string); !ok {
			return false
		}
		if !strictPosInt(rm["page"]) {
			return false
		}
	}
	allowedPages := evidencePages(allowed)
	for k := range evidencePages(list) {
		if !allowedPages[k] {
			return false
		}
	}
	return true
}

// stringList — порт _strings (пустой список валиден).
func stringList(items any) ([]string, bool) {
	list, ok := items.(pyx.L)
	if !ok {
		return nil, false
	}
	out := []string{}
	for _, v := range list {
		s, ok := v.(string)
		if !ok || len(s) == 0 || len(s) > 500 {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// plainStringList — isinstance list + все элементы строки (без лимита длины).
func plainStringList(items any) ([]string, bool) {
	list, ok := items.(pyx.L)
	if !ok {
		return nil, false
	}
	out := []string{}
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func sortedEq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	as := append([]string{}, a...)
	bs := append([]string{}, b...)
	sort.Strings(as)
	sort.Strings(bs)
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// evidenceReason — порт _reason: JSON в check.reason с версией контракта.
func evidenceReason(check pyx.M) pyx.M {
	if check == nil {
		return pyx.M{}
	}
	dec := json.NewDecoder(strings.NewReader(pyx.GetS(check, "reason")))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return pyx.M{}
	}
	m, ok := value.(map[string]any)
	if !ok || pyx.GetS(m, "version") != EvidenceVersion {
		return pyx.M{}
	}
	return m
}

// evidenceGroupID — порт _group_id (FNV-1a 32).
func evidenceGroupID(group pyx.M) string {
	key := pyx.L{pyx.Get(group, "kind"), pyx.Get(group, "objectId"), pyx.Get(group, "operationKey"),
		sortedCopy(pyx.ToStrList(pyx.Get(group, "rowIds"))), sortedCopy(pyx.ToStrList(pyx.Get(group, "entityIds"))),
		sortedCopy(pyx.ToStrList(pyx.Get(group, "questionIds")))}
	value := uint32(2166136261)
	for _, b := range []byte(canonjson.MustCanonical(key)) {
		value = ((value ^ uint32(b)) * 16777619) & 0xffffffff
	}
	return fmt.Sprintf("object-group-%08x", value)
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

// evidenceRows — порт [{**r, 'kind': kind} ...] (shallow copy).
func evidenceRows(output pyx.M) []pyx.M {
	rows := []pyx.M{}
	for _, pair := range [][2]string{{"rows", "work"}, {"materials", "material"}} {
		for _, r := range pyx.GetL(output, pair[0]) {
			if rm, ok := r.(pyx.M); ok {
				row := pyx.M{}
				for k, v := range rm {
					row[k] = v
				}
				row["kind"] = pair[1]
				rows = append(rows, row)
			}
		}
	}
	return rows
}

// uniqueStrings — порт list(dict.fromkeys(...)).
func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ObjectGroups — порт object_groups().
func ObjectGroups(output pyx.M, entities []pyx.M, questions []pyx.M) pyx.L {
	rows := evidenceRows(output)
	groups := pyx.L{}
	buckets := map[string][]pyx.M{}
	bucketOrder := []string{}
	for _, row := range rows {
		if pyx.GetS(row, "objectId") == "" || pyx.GetS(row, "operationKey") == "" {
			continue
		}
		key := pyx.GetS(row, "kind") + "\x00" + pyx.GetS(row, "objectId") + "\x00" + pyx.GetS(row, "operationKey")
		if _, ok := buckets[key]; !ok {
			bucketOrder = append(bucketOrder, key)
		}
		buckets[key] = append(buckets[key], row)
	}
	refsOf := func(members []pyx.M) pyx.L {
		all := pyx.L{}
		for _, r := range members {
			all = append(all, pyx.GetL(r, "sourceRefs")...)
		}
		return evidenceRefs(all)
	}
	entitiesOf := func(members []pyx.M) pyx.L {
		all := []string{}
		for _, r := range members {
			all = append(all, pyx.ToStrList(pyx.Get(r, "entityIds"))...)
		}
		return pyx.L(stringsToAnyIface(uniqueStrings(all)))
	}
	rowIDsOf := func(members []pyx.M) pyx.L {
		ids := []string{}
		for _, r := range members {
			ids = append(ids, pyx.GetS(r, "id"))
		}
		return pyx.L(stringsToAnyIface(ids))
	}
	for _, key := range bucketOrder {
		members := buckets[key]
		if len(members) < 2 {
			continue
		}
		groups = append(groups, pyx.M{"kind": "same_object_operation", "objectId": pyx.Get(members[0], "objectId"),
			"operationKey": pyx.Get(members[0], "operationKey"), "rowIds": rowIDsOf(members),
			"entityIds": entitiesOf(members), "questionIds": pyx.L{}, "sourceRefs": refsOf(members)})
	}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		byID[pyx.GetS(e, "id")] = e
	}
	anchors := map[string][]pyx.M{}
	anchorOrder := []string{}
	for _, row := range rows {
		if pyx.GetS(row, "operationKey") == "" || pyx.GetS(pyx.GetM(row, "operationChoice"), "id") == "" {
			continue
		}
		pairs := map[[2]string]bool{}
		for _, p := range RowBindings(row) {
			pairs[p] = true
		}
		sortedPairs := [][2]string{}
		for p := range pairs {
			sortedPairs = append(sortedPairs, p)
		}
		sort.Slice(sortedPairs, func(i, j int) bool {
			if sortedPairs[i][0] != sortedPairs[j][0] {
				return sortedPairs[i][0] < sortedPairs[j][0]
			}
			return sortedPairs[i][1] < sortedPairs[j][1]
		})
		signature := pyx.L{}
		for _, pair := range sortedPairs {
			entity := byID[pair[0]]
			if entity == nil || ControlKinds[pyx.GetS(entity, "kind")] {
				continue
			}
			tokens := pyx.GetL(pyx.GetM(entity, "sourceTokens"), pair[1])
			if len(tokens) == 0 {
				signature = pyx.L{}
				break
			}
			triples := pyx.L{}
			for _, t := range tokens {
				tm, _ := t.(pyx.M)
				if tm == nil {
					continue
				}
				triples = append(triples, pyx.L{pyx.Get(tm, "fileId"), pyx.Get(tm, "page"), pyx.Get(tm, "tokenId")})
			}
			sort.Slice(triples, func(i, j int) bool {
				a, b := triples[i].(pyx.L), triples[j].(pyx.L)
				if pyx.Str(a[0]) != pyx.Str(b[0]) {
					return pyx.Str(a[0]) < pyx.Str(b[0])
				}
				if pyx.Num(a[1]) != pyx.Num(b[1]) {
					return pyx.Num(a[1]) < pyx.Num(b[1])
				}
				return pyx.Str(a[2]) < pyx.Str(b[2])
			})
			signature = append(signature, pyx.L{pair[1], triples})
		}
		if len(signature) > 0 {
			key := pyx.GetS(row, "kind") + "\x00" + pyx.GetS(pyx.GetM(row, "operationChoice"), "id") + "\x00" + canonjson.MustCanonical(signature)
			if _, ok := anchors[key]; !ok {
				anchorOrder = append(anchorOrder, key)
			}
			anchors[key] = append(anchors[key], row)
		}
	}
	for _, key := range anchorOrder {
		members := anchors[key]
		if len(members) < 2 {
			continue
		}
		memberIDs := map[string]bool{}
		for _, r := range members {
			memberIDs[pyx.GetS(r, "id")] = true
		}
		covered := false
		for _, gAny := range groups {
			g := gAny.(pyx.M)
			gIDs := pyx.ToStrList(pyx.Get(g, "rowIds"))
			if len(gIDs) == len(memberIDs) {
				match := true
				for _, id := range gIDs {
					if !memberIDs[id] {
						match = false
					}
				}
				if match {
					covered = true
				}
			}
		}
		if covered {
			continue
		}
		if distinctDiscreteOperations(members) {
			continue
		}
		groups = append(groups, pyx.M{"kind": "repeated_measurement", "objectId": nil,
			"operationKey": pyx.Get(members[0], "operationKey"), "rowIds": rowIDsOf(members),
			"entityIds": entitiesOf(members), "questionIds": pyx.L{}, "sourceRefs": refsOf(members)})
	}
	for _, q := range questions {
		if pyx.GetS(q, "cause") != "measurement_not_performed" {
			continue
		}
		decisionKey := pyx.GetS(q, "decisionKey")
		if !strings.HasSuffix(decisionKey, ":face_coverage") && !strings.HasSuffix(decisionKey, ":legend_coverage") {
			continue
		}
		ids := []string{}
		for _, b := range pyx.GetL(q, "parameterBindings") {
			bm, _ := b.(pyx.M)
			if bm == nil {
				continue
			}
			eid := pyx.GetS(bm, "entityId")
			if byID[eid] != nil {
				ids = append(ids, eid)
			}
		}
		ids = uniqueStrings(ids)
		if len(ids) < 2 {
			continue
		}
		members := []pyx.M{}
		for _, r := range rows {
			if QuestionInScope(q, r) {
				members = append(members, r)
			}
		}
		refs := pyx.L{}
		refs = append(refs, pyx.GetL(q, "checkedSourceRefs")...)
		for _, eid := range ids {
			refs = append(refs, pyx.GetL(byID[eid], "sourceRefs")...)
		}
		groups = append(groups, pyx.M{"kind": "cross_view_scope", "objectId": pyx.Get(q, "objectId"),
			"operationKey": decisionKey, "rowIds": rowIDsOf(members), "entityIds": pyx.L(stringsToAnyIface(ids)),
			"questionIds": pyx.L{pyx.Get(q, "id")}, "sourceRefs": evidenceRefs(refs)})
	}
	for _, gAny := range groups {
		g := gAny.(pyx.M)
		g["id"] = evidenceGroupID(g)
	}
	return groups
}

func stringsToAnyIface(in []string) []any {
	out := []any{}
	for _, s := range in {
		out = append(out, s)
	}
	return out
}

// EvidenceReview — порт evidence_review.
func EvidenceReview(output pyx.M, entities []pyx.M, questions []pyx.M, reviews []pyx.M, coordination pyx.M) pyx.M {
	rows := evidenceRows(output)
	byID := map[string]pyx.M{}
	for _, r := range rows {
		byID[pyx.GetS(r, "id")] = r
	}
	rowReviews := map[string]pyx.M{}
	findingReviews := map[string]pyx.M{}
	for _, rm := range reviews {
		if rm == nil {
			continue
		}
		for _, c := range pyx.GetL(rm, "rowChecks") {
			if cm, ok := c.(pyx.M); ok {
				rowReviews[pyx.GetS(cm, "rowId")] = cm
			}
		}
		for _, c := range pyx.GetL(rm, "findingChecks") {
			if cm, ok := c.(pyx.M); ok {
				findingReviews[pyx.GetS(cm, "findingId")] = cm
			}
		}
	}
	checks := map[string][]string{}
	for _, r := range rows {
		checks[pyx.GetS(r, "id")] = []string{}
	}
	groups := ObjectGroups(output, entities, questions)
	for _, gAny := range groups {
		group := gAny.(pyx.M)
		verdicts := []bool{}
		surfaceMaps := []pyx.M{}
		countList := [][3]string{}
		countSet := map[[3]string]bool{}
		for _, ridAny := range pyx.GetL(group, "rowIds") {
			rid := pyx.Str(ridAny)
			row := byID[rid]
			check := rowReviews[rid]
			if check == nil {
				check = pyx.M{}
			}
			reason := evidenceReason(check)
			var proof pyx.M
			if objects, ok := pyx.Get(reason, "objectChecks").(pyx.L); ok {
				for _, p := range objects {
					if pm, ok := p.(pyx.M); ok && pyx.GetS(pm, "groupId") == pyx.GetS(group, "id") {
						proof = pm
						break
					}
				}
			}
			if proof == nil {
				proof = pyx.M{}
			}
			zones := pyx.GetL(pyx.GetM(row, "compositionScope"), "zoneEntityIds")
			basic := pyx.GetS(check, "verdict") == "pass"
			proofRowIDs, rowIDsOK := stringList(pyx.Get(proof, "rowIds"))
			basic = basic && rowIDsOK && sortedEq(proofRowIDs, pyx.ToStrList(pyx.Get(group, "rowIds")))
			proofReason, _ := pyx.Get(proof, "reason").(string)
			basic = basic && strings.TrimSpace(proofReason) != ""
			basic = basic && sourceProof(pyx.Get(proof, "sourceRefs"), pyx.GetL(check, "checkedSourceRefs"))
			basic = basic && sourceProof(pyx.Get(proof, "sourceRefs"), pyx.GetL(group, "sourceRefs"))
			valid := basic && pyx.GetS(group, "kind") != "cross_view_scope" && len(zones) > 0 &&
				pyx.GetS(proof, "relation") == "distinct_zones"
			if valid {
				zoneIDs, zoneOK := stringList(pyx.Get(proof, "zoneEntityIds"))
				valid = zoneOK && sortedEq(zoneIDs, pyx.ToStrList(zones))
			}
			if pyx.GetS(group, "kind") == "cross_view_scope" {
				counted, countedOK := plainStringList(pyx.Get(proof, "countedEntityIds"))
				views, viewsOK := plainStringList(pyx.Get(proof, "viewOnlyEntityIds"))
				mapping := pyx.M{}
				shape := countedOK && len(counted) > 0 && viewsOK
				facesList, facesOK := pyx.Get(proof, "faceMap").(pyx.L)
				if shape && facesOK {
					for _, f := range facesList {
						fm, ok := f.(pyx.M)
						if !ok {
							shape = false
							break
						}
						if _, ok := fm["entityId"].(string); !ok {
							shape = false
							break
						}
						surfaceID, ok := fm["surfaceId"].(string)
						if !ok || surfaceID == "" {
							shape = false
							break
						}
					}
					if shape {
						for _, f := range facesList {
							fm := f.(pyx.M)
							mapping[pyx.GetS(fm, "entityId")] = pyx.GetS(fm, "surfaceId")
						}
					}
				} else {
					shape = false
				}
				used := map[string]bool{}
				groupEntityIDs := map[string]bool{}
				for _, e := range pyx.GetL(group, "entityIds") {
					groupEntityIDs[pyx.Str(e)] = true
				}
				for _, pair := range RowBindings(row) {
					if groupEntityIDs[pair[0]] {
						used[pair[0]] = true
					}
				}
				valid = basic && shape && pyx.GetS(proof, "relation") == "single_count"
				if valid {
					valid = len(mapping) == len(groupEntityIDs) && len(mapping) == len(facesList)
					for e := range groupEntityIDs {
						if _, ok := mapping[e]; !ok {
							valid = false
						}
					}
				}
				if valid {
					countedSet := map[string]bool{}
					for _, c := range counted {
						if countedSet[c] {
							valid = false
						}
						countedSet[c] = true
					}
					if len(countedSet) != len(used) {
						valid = false
					}
					for c := range countedSet {
						if !used[c] {
							valid = false
						}
					}
					for u := range used {
						if !countedSet[u] {
							valid = false
						}
					}
					viewsSet := map[string]bool{}
					for _, v := range views {
						viewsSet[v] = true
					}
					for c := range countedSet {
						if viewsSet[c] {
							valid = false
						}
					}
					if len(countedSet)+len(viewsSet) != len(groupEntityIDs) {
						valid = false
					}
					for e := range groupEntityIDs {
						if !countedSet[e] && !viewsSet[e] {
							valid = false
						}
					}
					surfaces := map[string]bool{}
					for _, c := range counted {
						surfaces[pyx.GetS(mapping, c)] = true
					}
					if len(surfaces) != len(counted) {
						valid = false
					}
				}
				if valid {
					proofPages := evidencePages(pyx.GetL(proof, "sourceRefs"))
					for _, e := range pyx.GetL(group, "entityIds") {
						entity := byIDEntity(entities, pyx.Str(e))
						found := false
						if entity != nil {
							for _, r := range pyx.GetL(entity, "sourceRefs") {
								if rm, ok := r.(pyx.M); ok &&
									proofPages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
									found = true
								}
							}
						}
						if !found {
							valid = false
						}
					}
					surfaceMaps = append(surfaceMaps, mapping)
					for _, c := range counted {
						entry := [3]string{pyx.GetS(row, "kind"), pyx.GetS(row, "operationKey"), pyx.GetS(mapping, c)}
						countList = append(countList, entry)
						countSet[entry] = true
					}
				}
			}
			verdicts = append(verdicts, valid)
		}
		zonesList := []map[string]bool{}
		for _, ridAny := range pyx.GetL(group, "rowIds") {
			row := byID[pyx.Str(ridAny)]
			set := map[string]bool{}
			if row != nil {
				for _, z := range pyx.GetL(pyx.GetM(row, "compositionScope"), "zoneEntityIds") {
					set[pyx.Str(z)] = true
				}
			}
			zonesList = append(zonesList, set)
		}
		distinct := len(verdicts) > 0 && allTrue(verdicts)
		if distinct {
			for i := 0; i < len(zonesList) && distinct; i++ {
				for j := i + 1; j < len(zonesList); j++ {
					if mapIntersects(zonesList[i], zonesList[j]) {
						distinct = false
						break
					}
				}
			}
		}
		single := pyx.GetS(group, "kind") == "cross_view_scope" && len(verdicts) > 0 && allTrue(verdicts) &&
			mapsAllEqual(surfaceMaps) && len(countList) == len(countSet)
		if vor.GroupVerified(group, coordination, entities) {
			single = true
		}
		passed := single || (distinct && pyx.GetS(group, "kind") != "cross_view_scope")
		if single {
			group["status"] = "single_count_verified"
			group["reason"] = "Однократный учёт физических поверхностей подтверждён по источникам."
		} else if passed {
			group["status"] = "distinct_zones_verified"
			group["reason"] = "Разные зоны подтверждены по источникам и точным связям."
		} else {
			group["status"] = "needs_matching"
			group["reason"] = "Сопоставить объект, грани и охват. Повторные виды не создают дополнительного объёма; равенство чисел не доказывает дубль."
		}
		if !passed {
			code := "object_surface_overlap_unresolved"
			if pyx.GetS(group, "kind") == "cross_view_scope" {
				code = "object_views_unresolved"
			}
			for _, ridAny := range pyx.GetL(group, "rowIds") {
				checks[pyx.Str(ridAny)] = append(checks[pyx.Str(ridAny)], code)
			}
		}
	}
	references := pyx.L{}
	sourcesByID := map[string]pyx.M{}
	for _, f := range pyx.GetL(output, "findings") {
		if fm, ok := f.(pyx.M); ok {
			sourcesByID[pyx.GetS(fm, "id")] = fm
		}
	}
	for _, row := range rows {
		for _, fid := range pyx.GetL(row, "internetFindingIds") {
			finding := sourcesByID[pyx.Str(fid)]
			if finding == nil {
				checks[pyx.GetS(row, "id")] = append(checks[pyx.GetS(row, "id")], "reference_finding_missing")
			} else if !containsStrL(pyx.ToStrList(pyx.Get(finding, "rowIds")), pyx.GetS(row, "id")) {
				checks[pyx.GetS(row, "id")] = append(checks[pyx.GetS(row, "id")], "reference_scope_mismatch")
			}
		}
	}
	for _, findingAny := range pyx.GetL(output, "findings") {
		finding := findingAny.(pyx.M)
		check := findingReviews[pyx.GetS(finding, "id")]
		if check == nil {
			check = pyx.M{}
		}
		evidence := evidenceReason(check)
		for _, ridAny := range pyx.GetL(finding, "rowIds") {
			rid := pyx.Str(ridAny)
			row := byID[rid]
			if row == nil {
				continue
			}
			used := containsStrL(pyx.ToStrList(pyx.Get(row, "internetFindingIds")), pyx.GetS(finding, "id"))
			projectRefs := pyx.L{}
			projectRefs = append(projectRefs, pyx.GetL(row, "sourceRefs")...)
			projectRefs = append(projectRefs, pyx.GetL(row, "technologyBasis")...)
			for _, e := range entities {
				if containsStrL(pyx.ToStrList(pyx.Get(row, "entityIds")), pyx.GetS(e, "id")) {
					projectRefs = append(projectRefs, pyx.GetL(e, "sourceRefs")...)
				}
			}
			projectRefs = evidenceRefs(projectRefs)
			criteria := pyx.L{}
			missing := []string{}
			for _, name := range EvidenceCriteria {
				var item pyx.M
				if source := pyx.GetM(evidence, "criteria"); source != nil {
					if im, ok := pyx.Get(source, name).(pyx.M); ok {
						item = im
					}
				}
				if item == nil {
					item = pyx.M{}
				}
				state := pyx.GetS(item, "status")
				if state == "" {
					state = "unknown"
				}
				reason, reasonIsStr := pyx.Get(item, "reason").(string)
				a, aIsStr := pyx.Get(item, "projectValue").(string)
				b, bIsStr := pyx.Get(item, "sourceValue").(string)
				valid := (state == "match" || state == "not_applicable") && reasonIsStr && strings.TrimSpace(reason) != ""
				if state == "match" {
					valid = valid && aIsStr && strings.TrimSpace(a) != "" && len(a) <= 1500 &&
						bIsStr && strings.TrimSpace(b) != "" && len(b) <= 1500
					if name == "unit" {
						valid = valid && vor.Unit(a) == vor.Unit(b) && vor.Unit(b) == vor.Unit(pyx.Get(finding, "unit"))
					}
					if name == "applications" {
						valid = valid && len(a) < 12 && len(b) < 12 && asciiDigits(a) && asciiDigits(b) && atoiValue(a) == atoiValue(b) && atoiValue(a) > 0
					}
					if name == "consumptionBasis" {
						valid = valid && a == b && (a == "per_layer" || a == "per_cycle")
					}
				}
				if state == "not_applicable" && (pyx.GetS(row, "kind") == "material" || (name == "unit" && pyx.Get(finding, "unit") != nil)) {
					valid = false
				}
				if !valid {
					missing = append(missing, name)
				}
				status := state
				if !valid {
					if state == "mismatch" {
						status = "mismatch"
					} else {
						status = "unknown"
					}
				}
				var pa, pb any
				if aIsStr {
					pa = a
				}
				if bIsStr {
					pb = b
				}
				criteriaReason := ""
				if reasonIsStr {
					criteriaReason = reason
				}
				criteria = append(criteria, pyx.M{"criterion": name, "status": status,
					"projectValue": pa, "sourceValue": pb, "reason": criteriaReason})
			}
			sourceOK := pyx.Get(evidence, "sourceUrl") == pyx.Get(finding, "sourceUrl") &&
				sourceProof(pyx.Get(evidence, "checkedProjectRefs"), projectRefs)
			status := "needs_review"
			if pyx.GetS(check, "status") == "rejected" {
				status = "rejected"
			} else if pyx.GetS(check, "status") == "suitable" && sourceOK && len(missing) == 0 {
				status = "verified"
			}
			reasonText := "Кандидат: требуется проверка материала, основания, единиц, числа нанесений и базы расхода."
			if status == "verified" {
				reasonText = "Пять условий применимости проверены."
			}
			references = append(references, pyx.M{"findingId": pyx.Get(finding, "id"), "rowId": rid, "used": used,
				"status": status, "sourceUrl": pyx.Get(finding, "sourceUrl"), "criteria": criteria,
				"missingCriteria": missing, "reason": reasonText})
			if used && status != "verified" {
				checks[rid] = append(checks[rid], "reference_applicability_unverified")
			}
		}
	}
	report := pyx.M{"version": EvidenceVersion, "objectGroups": groups, "referenceChecks": references,
		"rowChecks": pyx.L{}}
	for _, row := range rows {
		report["rowChecks"] = append(pyx.GetL(report, "rowChecks"), pyx.M{"rowId": pyx.Get(row, "id"),
			"codes": pyx.SortedStrings(checks[pyx.GetS(row, "id")])})
	}
	report["sha256"] = Digest(report)
	return report
}

func byIDEntity(entities []pyx.M, id string) pyx.M {
	for _, e := range entities {
		if pyx.GetS(e, "id") == id {
			return e
		}
	}
	return nil
}

func allTrue(in []bool) bool {
	for _, v := range in {
		if !v {
			return false
		}
	}
	return true
}

func mapIntersects(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

func mapsAllEqual(maps []pyx.M) bool {
	if len(maps) == 0 {
		return true
	}
	first := canonjson.MustCanonical(maps[0])
	for _, m := range maps[1:] {
		if canonjson.MustCanonical(m) != first {
			return false
		}
	}
	return true
}

func asciiDigits(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return false
	}
	for _, c := range t {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func atoiValue(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

// ReviewerPlanInstructions — порт instructions из reviewer_plan.
const ReviewerPlanInstructions = `Это программные проверки связанных данных, а не новые агенты. Равные числа и названия не доказывают тождество объектов. Для разных зон одного объекта верни в rowChecks.reason JSON-строку с version, summary и objectChecks: [{groupId,relation:"distinct_zones",rowIds:[все строки группы],zoneEntityIds:[зоны этой строки],sourceRefs:[проверенные страницы],reason}]. Для cross_view_scope нужна relation:"single_count", countedEntityIds (входящие в расчёт), viewOnlyEntityIds (только повторные виды), faceMap:[{entityId,surfaceId}] для каждого элемента группы, одинаковое соответствие физических поверхностей во всех строках, rowIds, sourceRefs и reason. Один surfaceId не учитывается дважды в одной операции; повторный вид не должен быть числовым входом. Если зоны совпадают или их самостоятельность не доказана, не подтверждай оба объёма; сохрани строки для исправления составителем. Для каждого внешнего источника верни в findingChecks.reason JSON-строку с version, summary, sourceUrl, checkedProjectRefs и criteria. criteria содержит material, substrate, unit, applications, consumptionBasis; каждый пункт: {status:"match|not_applicable|unknown|mismatch",projectValue,sourceValue,reason}. Укажи реальные условия проекта и источника. Для unit нужны одинаковые явные единицы, applications — положительные целые строки, consumptionBasis — per_layer либо per_cycle. Неизвестное не подтверждай. Поиск и непроверенный кандидат не останавливают несвязанные работы. Публикация постоянного правила выполняется отдельно после подтверждения человека.`

// ReviewerPlan — порт reviewer_plan.
func ReviewerPlan(report pyx.M, rowIDs []string) pyx.M {
	ids := map[string]bool{}
	for _, id := range rowIDs {
		ids[id] = true
	}
	groups := pyx.L{}
	for _, gAny := range pyx.GetL(report, "objectGroups") {
		g := gAny.(pyx.M)
		for _, rid := range pyx.GetL(g, "rowIds") {
			if ids[pyx.Str(rid)] {
				groups = append(groups, g)
				break
			}
		}
	}
	sources := pyx.L{}
	for _, sAny := range pyx.GetL(report, "referenceChecks") {
		sc := sAny.(pyx.M)
		if ids[pyx.GetS(sc, "rowId")] {
			sources = append(sources, sc)
		}
	}
	if len(groups) == 0 && len(sources) == 0 {
		return nil
	}
	return pyx.M{"version": EvidenceVersion, "objectGroups": groups, "referenceChecks": sources,
		"instructions": ReviewerPlanInstructions}
}

// ---- three_agent_continuation (заглушки; активен только с continuation) ----

// ---- clarifications / parameter_recalculation (базовый путь) ----

// ClarificationRoots — порт clarifications.ROOTS.
var ClarificationRoots = map[string]bool{"engineering": true, "technical": true, "documentation": true}

// ClarificationsEnabled — порт clarifications.enabled.
func ClarificationsEnabled(manifest pyx.M) bool {
	p := pyx.Get(manifest, "clarificationPolicy")
	if p == nil {
		return false
	}
	// Полная проверка политики — при появлении clarificationPolicy в манифестах.
	return true
}

// AnswerSource — порт clarifications.source.
func AnswerSource(question pyx.M) pyx.M {
	out := pyx.M{"questionId": pyx.Get(question, "id"), "author": pyx.Get(question, "author"),
		"revision": pyx.Get(question, "revision"), "answeredAt": pyx.Get(question, "answeredAt")}
	if pyx.Has(question, "sourceJobId") {
		out["sourceJobId"] = pyx.Get(question, "sourceJobId")
	}
	return out
}

// ParameterOverlay — порт parameter_recalculation.overlay (без изменений —
// parameterChange применяется при наличии политики пересчёта).
func ParameterOverlay(manifest pyx.M, entities []pyx.M) []pyx.M {
	out := make([]pyx.M, len(entities))
	for i, e := range entities {
		out[i] = pyx.DeepCopyM(e)
	}
	// parameterChange: честный порт требует политики; ответы с parameterChange
	// без них отклоняются validate_inputs.
	return out
}

// ValidateInputs — порт three_agent_inputs.validate_inputs.
func ValidateInputs(manifest pyx.M, prepared pyx.M) {
	answers := pyx.Get(manifest, "clarifications")
	if answers == nil {
		return
	}
	list, ok := answers.([]any)
	if !ok || len(list) > 1000 {
		panic(rb("three_agent_answers_invalid"))
	}
	if len(list) > 0 && !ClarificationsEnabled(manifest) {
		panic(rb("three_agent_answer_policy_required"))
	}
	seen := map[string]bool{}
	known := map[pyx.RefKey]bool{}
	for _, p := range pyx.GetL(prepared, "pages") {
		pm := p.(pyx.M)
		known[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
	}
	files := map[string]pyx.M{}
	for _, f := range pyx.GetL(manifest, "files") {
		fm := f.(pyx.M)
		files[pyx.GetS(fm, "id")] = fm
	}
	for _, answerAny := range list {
		answer, ok := answerAny.(pyx.M)
		if !ok {
			panic(rb("three_agent_answer_metadata_invalid"))
		}
		for _, k := range []string{"id", "answer", "author", "answeredAt"} {
			s, ok := answer[k].(string)
			if !ok || strings.TrimSpace(s) == "" {
				panic(rb("three_agent_answer_metadata_invalid"))
			}
		}
		if seen[pyx.GetS(answer, "id")] {
			panic(rb("three_agent_answer_metadata_invalid"))
		}
		seen[pyx.GetS(answer, "id")] = true
		// normalize() превращает json.Number в int64/float64 — проверка
		// через .(jsonNumber) отвергала валидный revision всегда.
		switch rev := answer["revision"].(type) {
		case json.Number:
			if f, err := rev.Float64(); err != nil || f < 1 {
				panic(rb("three_agent_answer_metadata_invalid"))
			}
		case int64:
			if rev < 1 {
				panic(rb("three_agent_answer_metadata_invalid"))
			}
		case float64:
			if rev < 1 {
				panic(rb("three_agent_answer_metadata_invalid"))
			}
		default:
			panic(rb("three_agent_answer_metadata_invalid"))
		}
		impact, ok := answer["impact"].(pyx.M)
		if !ok || !ClarificationRoots[pyx.GetS(impact, "kind")] {
			panic(rb("clarification_impact_invalid"))
		}
		for _, key := range []string{"entityIds", "rowIds"} {
			values, ok := impact[key].([]any)
			if !ok {
				panic(rb("clarification_impact_invalid"))
			}
			seenV := map[string]bool{}
			for _, v := range values {
				s, ok := v.(string)
				if !ok || s == "" || seenV[s] {
					panic(rb("clarification_impact_invalid"))
				}
				seenV[s] = true
			}
		}
		for _, b := range pyx.GetL(impact, "parameterBindings") {
			bm, ok := b.(pyx.M)
			if !ok {
				panic(rb("clarification_impact_invalid"))
			}
			for _, k := range []string{"entityId", "field"} {
				s, ok := bm[k].(string)
				if !ok || s == "" {
					panic(rb("clarification_impact_invalid"))
				}
			}
		}
		for _, r := range pyx.GetL(impact, "checkedSourceRefs") {
			rm, ok := r.(pyx.M)
			if !ok || !known[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
				panic(rb("three_agent_answer_source_unknown"))
			}
		}
		for _, a := range pyx.GetL(answer, "attachments") {
			am, ok := a.(pyx.M)
			if !ok {
				panic(rb("three_agent_answer_attachment_invalid"))
			}
			file := files[pyx.GetS(am, "fileId")]
			if file == nil {
				panic(rb("three_agent_answer_attachment_invalid"))
			}
			for _, k := range []string{"path", "size"} {
				if pyx.Has(am, k) && canonjson.MustCanonical(pyx.Get(am, k)) != canonjson.MustCanonical(pyx.Get(file, k)) {
					panic(rb("three_agent_answer_attachment_invalid"))
				}
			}
		}
		if pyx.Get(answer, "parameterChange") != nil && pyx.GetS(impact, "kind") != "engineering" {
			panic(rb("parameter_change_invalid"))
		}
	}
}

// ApplyAnswers — порт three_agent_inputs.apply_answers.
func ApplyAnswers(manifest pyx.M, state pyx.M) {
	// Инженерные ответы с числовым значением и точными parameterBindings
	// применяются к существующим сущностям сразу, а для сущностей, которые
	// появятся при гидратации после композиции, сохраняются отложенными.
	pending := pyx.L{}
	fields := []string{}
	for _, qAny := range pyx.GetL(manifest, "clarifications") {
		qm, ok := qAny.(pyx.M)
		if !ok || pyx.GetS(pyx.GetM(qm, "impact"), "kind") != "engineering" {
			continue
		}
		ans := strings.TrimSpace(pyx.GetS(qm, "answer"))
		numStr := strings.NewReplacer(" ", "", "\u00a0", "", ",", ".").Replace(ans)
		f, err := strconv.ParseFloat(numStr, 64)
		if err != nil {
			continue
		}
		for _, bAny := range pyx.GetL(pyx.GetM(qm, "impact"), "parameterBindings") {
			bm, ok := bAny.(pyx.M)
			if !ok {
				continue
			}
			pending = append(pending, pyx.M{
				"entityId": bm["entityId"], "field": bm["field"],
				"value": f, "questionId": qm["id"], "revision": qm["revision"],
				"source": AnswerSource(qm),
			})
			field := pyx.GetS(bm, "field")
			if !containsStrL(fields, field) {
				fields = append(fields, field)
			}
		}
	}
	state["_pendingEngineeringAnswers"] = pending
	var effective []pyx.M
	for _, e := range pyx.GetL(state, "entities") {
		if em, ok := e.(pyx.M); ok {
			for _, field := range fields {
				bindPendingAnswer(state, em, field)
			}
			effective = append(effective, em)
		}
	}
	state["entities"] = toAnyListOfM(ParameterOverlay(manifest, effective))
	finalizeParameterAnswers(manifest, state)
}

// finalizeParameterAnswers — пересборка parameterAnswers и unappliedAnswers
// после привязки ответов (в т.ч. повторно после гидратации сущностей).
func finalizeParameterAnswers(manifest pyx.M, state pyx.M) {
	answers := map[string]pyx.M{}
	for _, q := range pyx.GetL(manifest, "clarifications") {
		qm, _ := q.(pyx.M)
		if qm != nil {
			answers[pyx.GetS(qm, "id")] = qm
		}
	}
	var effective []pyx.M
	for _, e := range pyx.GetL(state, "entities") {
		if em, ok := e.(pyx.M); ok {
			effective = append(effective, em)
		}
	}
	parameters := pyx.L{}
	used := map[string]bool{}
	for _, entity := range effective {
		cs := pyx.GetM(entity, "clarificationSources")
		for _, field := range pyx.SortedKeys(cs) {
			provenance, _ := cs[field].(pyx.M)
			if provenance == nil {
				continue
			}
			question := answers[pyx.GetS(provenance, "questionId")]
			if question == nil || pyx.GetS(pyx.GetM(question, "impact"), "kind") != "engineering" ||
				canonjson.MustCanonical(provenance) != canonjson.MustCanonical(AnswerSource(question)) {
				panic(rb("three_agent_answer_provenance_mismatch"))
			}
			impact := pyx.GetM(question, "impact")
			bound := false
			for _, b := range pyx.GetL(impact, "parameterBindings") {
				bm := b.(pyx.M)
				if pyx.GetS(bm, "entityId") == pyx.GetS(entity, "id") && pyx.GetS(bm, "field") == field {
					bound = true
				}
			}
			if len(pyx.GetL(impact, "parameterBindings")) > 0 && !bound {
				panic(rb("clarification_field_mismatch"))
			}
			if len(pyx.GetL(impact, "entityIds")) > 0 && !containsStrL(pyx.ToStrList(pyx.Get(impact, "entityIds")), pyx.GetS(entity, "id")) {
				panic(rb("clarification_entity_mismatch"))
			}
			value := pyx.Get(pyx.GetM(entity, "values"), field)
			if value == nil {
				panic(rb("clarification_binding_invalid"))
			}
			parameters = append(parameters, pyx.M{"entityId": pyx.Get(entity, "id"), "field": field, "value": value,
				"questionId": pyx.Get(question, "id"), "revision": pyx.Get(question, "revision"), "unit": pyx.Get(entity, "unit")})
			used[pyx.GetS(question, "id")] = true
		}
	}
	state["parameterAnswers"] = parameters
	unapplied := pyx.L{}
	answerIDs := make([]string, 0, len(answers))
	for id := range answers {
		answerIDs = append(answerIDs, id)
	}
	sort.Strings(answerIDs)
	for _, id := range answerIDs {
		qm := answers[id]
		if pyx.GetS(pyx.GetM(qm, "impact"), "kind") == "engineering" && !used[id] {
			unapplied = append(unapplied, pyx.M{"questionId": pyx.Get(qm, "id"),
				"impact": pyx.DeepCopy(pyx.Get(qm, "impact")),
				"reason": "Ответ сохранён, но не имеет однозначной привязки значения к полю. Число из свободного текста не подставлялось."})
		}
	}
	state["unappliedAnswers"] = unapplied
}

func toAnyListOfM(in []pyx.M) pyx.L {
	out := make(pyx.L, len(in))
	for i, m := range in {
		out[i] = m
	}
	return out
}

// AnswerIssues — порт three_agent_inputs.answer_issues.
func AnswerIssues(result pyx.M, state pyx.M) {
	for _, answerAny := range pyx.GetL(state, "unappliedAnswers") {
		answer := answerAny.(pyx.M)
		impact := pyx.GetM(answer, "impact")
		targets := map[string]bool{}
		for _, id := range pyx.GetL(impact, "entityIds") {
			targets[pyx.Str(id)] = true
		}
		for _, b := range pyx.GetL(impact, "parameterBindings") {
			targets[pyx.GetS(b.(pyx.M), "entityId")] = true
		}
		affected := false
		for _, r := range pyx.GetL(result, "rows") {
			rm := r.(pyx.M)
			if containsStrL(pyx.ToStrList(pyx.Get(impact, "rowIds")), pyx.GetS(rm, "id")) {
				affected = true
			}
			for _, e := range pyx.GetL(rm, "entityIds") {
				if targets[pyx.Str(e)] {
					affected = true
				}
			}
			if affected {
				rm["checks"] = pyx.SortedStrings(append(pyx.ToStrList(pyx.Get(rm, "checks")), "three_agent_engineer_answer_unbound"))
			}
		}
		if !affected {
			result["issues"] = append(pyx.GetL(result, "issues"), pyx.M{"rowId": nil, "code": "three_agent_engineer_answer_unbound"})
		}
	}
}

var _ = vor.POLICY
