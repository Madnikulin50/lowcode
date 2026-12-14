// Порт reviewer_context.py: scoped-пакеты проверяющего и детерминированное
// разбиение до резервирования. Снимки проекта и оплаченные ответы неизменны.
package three

import (
	"math"
	"sort"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Версии портированного контракта упаковки.
const (
	ReviewerContextVersionV1 = "INZH-REVIEWER-CONTEXT-2026.11-06.1"
	ReviewerContextVersionV2 = "INZH-REVIEWER-CONTEXT-2026.11-06.2"
	ReviewerContextVersionV3 = "INZH-REVIEWER-CONTEXT-2026.11-06.3"
	ReviewerContextVersion   = "INZH-REVIEWER-CONTEXT-2026.11-06.4"
)

// ReviewerLocalLimits — порт LOCAL_LIMITS.
var ReviewerLocalLimits = map[string]bool{
	"executor_context_size_limit": true, "executor_pilot_page_limit": true,
	"executor_pilot_pdf_limit": true, "executor_pilot_image_limit": true,
}

// RequestPrepared — порт RequestPrepared (preflight без резервирования).
type RequestPrepared struct{ Packet pyx.M }

func (e *RequestPrepared) Error() string { return "request_prepared" }

// PreviewComplete — порт PreviewComplete.
type PreviewComplete struct{}

func (e *PreviewComplete) Error() string { return "preview_complete" }

// ImagesOnlyBudget — порт images_only_budget.
func ImagesOnlyBudget(role string, data pyx.M) bool {
	return role == "reviewer" && pyx.GetS(pyx.GetM(data, "contextPacking"), "version") == ReviewerContextVersion
}

// PackingVersion — порт packing_version.
func PackingVersion(existing pyx.M) string {
	metrics := pyx.GetM(existing, "response_json")
	marker := pyx.Get(metrics, "reviewerContextPacking")
	if marker == nil {
		marker = pyx.Get(pyx.GetM(pyx.GetM(pyx.GetM(metrics, "contextAudit"), "context"), "data"), "contextPacking")
	}
	if m, ok := marker.(pyx.M); ok {
		return pyx.GetS(m, "version")
	}
	return ReviewerContextVersion
}

// ShouldPack — порт should_pack.
func ShouldPack(existing pyx.M) bool {
	if existing == nil {
		return true
	}
	v := PackingVersion(existing)
	known := v == ReviewerContextVersionV1 || v == ReviewerContextVersionV2 ||
		v == ReviewerContextVersionV3 || v == ReviewerContextVersion
	metrics := pyx.GetM(existing, "response_json")
	return known && (pyx.Get(metrics, "reviewerContextPacking") != nil ||
		pyx.Get(pyx.GetM(pyx.GetM(pyx.GetM(metrics, "contextAudit"), "context"), "data"), "contextPacking") != nil)
}

// reviewerPages — порт pages(): строгие int-страницы.
func reviewerPages(values pyx.L) map[pyx.RefKey]bool {
	out := map[pyx.RefKey]bool{}
	for _, p := range values {
		pm, ok := p.(pyx.M)
		if !ok {
			continue
		}
		if _, ok := pm["fileId"].(string); !ok || !strictPosInt(pm["page"]) {
			continue
		}
		out[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
	}
	return out
}

// EntitiesIn — порт entities_in(): только явные привязки.
func EntitiesIn(value any) map[string]bool {
	result := map[string]bool{}
	switch node := value.(type) {
	case pyx.M:
		for key, item := range node {
			if key == "entityId" || key == "objectId" {
				if s, ok := item.(string); ok && s != "" {
					result[s] = true
				}
			} else if key == "entityIds" || key == "objectIds" || key == "affectedObjectIds" ||
				key == "zoneEntityIds" || key == "technologyEntityIds" {
				if l, ok := item.(pyx.L); ok {
					for _, v := range l {
						if s, ok := v.(string); ok && s != "" {
							result[s] = true
						}
					}
				}
			} else if _, ok := item.(pyx.M); ok {
				for id := range EntitiesIn(item) {
					result[id] = true
				}
			} else if _, ok := item.(pyx.L); ok {
				for id := range EntitiesIn(item) {
					result[id] = true
				}
			}
		}
	case pyx.L:
		for _, item := range node {
			for id := range EntitiesIn(item) {
				result[id] = true
			}
		}
	case []pyx.M:
		for _, item := range node {
			for id := range EntitiesIn(item) {
				result[id] = true
			}
		}
	}
	return result
}

// scopeClarifications — оставляет в пакете ревьюера только ответы, относящиеся
// к его сущностям/строкам, и сужает parameterBindings до сущностей пакета.
func scopeClarifications(clarifications pyx.L, ids, rowIDs map[string]bool) pyx.L {
	out := pyx.L{}
	for _, cAny := range clarifications {
		cm, ok := cAny.(pyx.M)
		if !ok {
			continue
		}
		impact := pyx.GetM(cm, "impact")
		if impact == nil {
			out = append(out, cm)
			continue
		}
		bindings := pyx.GetL(impact, "parameterBindings")
		entIDs := pyx.ToStrList(pyx.Get(impact, "entityIds"))
		qRowIDs := pyx.ToStrList(pyx.Get(impact, "rowIds"))
		if len(bindings) == 0 && len(entIDs) == 0 && len(qRowIDs) == 0 {
			out = append(out, cm)
			continue
		}
		keep := false
		for _, id := range entIDs {
			if ids[id] {
				keep = true
				break
			}
		}
		for _, id := range qRowIDs {
			if rowIDs[id] {
				keep = true
				break
			}
		}
		narrowed := pyx.L{}
		for _, bAny := range bindings {
			bm, ok := bAny.(pyx.M)
			if !ok {
				continue
			}
			if ids[pyx.GetS(bm, "entityId")] {
				narrowed = append(narrowed, bm)
				keep = true
			}
		}
		if !keep {
			continue
		}
		if len(narrowed) > 0 && len(narrowed) < len(bindings) {
			cp := pyx.DeepCopyM(cm)
			imp := pyx.DeepCopyM(impact)
			imp["parameterBindings"] = narrowed
			cp["impact"] = imp
			out = append(out, cp)
		} else {
			out = append(out, cm)
		}
	}
	return out
}

// dependencies — порт dependencies(): числовые привязки без applicability-списков.
func dependencies(value any) map[string]bool {
	result := map[string]bool{}
	switch node := value.(type) {
	case pyx.M:
		for key, item := range node {
			if key == "affectedObjectIds" || key == "objectIds" || key == "objectId" {
				continue
			}
			if key == "entityId" {
				if s, ok := item.(string); ok && s != "" {
					result[s] = true
				}
			} else if key == "entityIds" || key == "zoneEntityIds" || key == "technologyEntityIds" {
				if l, ok := item.(pyx.L); ok {
					for _, v := range l {
						if s, ok := v.(string); ok && s != "" {
							result[s] = true
						}
					}
				}
			} else if _, ok := item.(pyx.M); ok {
				for id := range dependencies(item) {
					result[id] = true
				}
			} else if _, ok := item.(pyx.L); ok {
				for id := range dependencies(item) {
					result[id] = true
				}
			}
		}
	case pyx.L:
		for _, item := range node {
			for id := range dependencies(item) {
				result[id] = true
			}
		}
	case []pyx.M:
		for _, item := range node {
			for id := range dependencies(item) {
				result[id] = true
			}
		}
	}
	return result
}

// dependenciesV2 — порт dependencies_v2.
func dependenciesV2(value any) map[string]bool {
	switch node := value.(type) {
	case pyx.M:
		filtered := pyx.M{}
		for key, item := range node {
			if key == "affectedObjectIds" || key == "objectIds" || key == "objectId" {
				continue
			}
			filtered[key] = item
		}
		return EntitiesIn(filtered)
	case pyx.L:
		result := map[string]bool{}
		for _, item := range node {
			for id := range dependenciesV2(item) {
				result[id] = true
			}
		}
		return result
	case []pyx.M:
		result := map[string]bool{}
		for _, item := range node {
			for id := range dependenciesV2(item) {
				result[id] = true
			}
		}
		return result
	}
	return map[string]bool{}
}

// PackedData — порт packed_data (v1–v4).
func PackedData(data pyx.M, scope, originals pyx.L, version string) pyx.M {
	if version == ReviewerContextVersionV1 {
		return trimPackedDataToBudget(packedDataV1(data, scope, originals), packedDataByteBudget)
	}
	if version != ReviewerContextVersionV2 && version != ReviewerContextVersionV3 && version != ReviewerContextVersion {
		panic(rb("reviewer_context_version_unknown"))
	}
	selectDependencies := dependencies
	if version == ReviewerContextVersionV2 {
		selectDependencies = dependenciesV2
	}
	result := pyx.DeepCopyM(data)
	rows := packedRows(data)
	rowIDs := map[string]bool{}
	for _, r := range rows {
		rowIDs[pyx.GetS(r, "id")] = true
	}
	ids := EntitiesIn(rows)
	for id := range selectDependencies(pyx.Get(data, "coordinationAuxiliary")) {
		ids[id] = true
	}
	for id := range selectDependencies(pyx.Get(data, "quantityAccountingContext")) {
		ids[id] = true
	}
	for id := range selectDependencies(pyx.Get(data, "projectQuantityDecisionContext")) {
		ids[id] = true
	}
	covered := reviewerPages(scope)
	originalPages := reviewerPages(originals)
	var questions, constraints []pyx.M
	for {
		previous := len(ids)
		questions = nil
		for _, qAny := range pyx.GetL(data, "unknowns") {
			question, ok := qAny.(pyx.M)
			if !ok {
				continue
			}
			targets := map[string]bool{}
			for _, id := range pyx.GetL(question, "rowIds") {
				targets[pyx.Str(id)] = true
			}
			bindings := EntitiesIn(pyx.Get(question, "parameterBindings"))
			keep := (len(targets) == 0 && len(bindings) == 0) || mapIntersects(targets, rowIDs) ||
				mapIntersects(bindings, ids) || refKeyIntersects(reviewerPages(pyx.GetL(question, "checkedSourceRefs")), covered)
			if keep && len(targets) == 0 && len(bindings) == 0 {
				refs := pyx.GetL(question, "checkedSourceRefs")
				if pyx.GetS(question, "effect") == "information" {
					keep = false
				} else {
					keep = len(refs) == 0 || refKeyIntersects(reviewerPages(refs), covered)
				}
			}
			if keep {
				questions = append(questions, question)
			}
		}
		for id := range selectDependencies(questions) {
			ids[id] = true
		}
		for id := range selectDependencies(pyx.Get(data, "questionsForResolution")) {
			ids[id] = true
		}
		constraints = nil
		for _, cAny := range pyx.GetL(data, "constraints") {
			c, ok := cAny.(pyx.M)
			if !ok {
				continue
			}
			affected := pyx.GetL(c, "affectedObjectIds")
			keep := len(affected) == 0
			if !keep {
				affectedSet := map[string]bool{}
				for _, a := range affected {
					affectedSet[pyx.Str(a)] = true
				}
				keep = mapIntersects(affectedSet, ids)
			}
			if !keep {
				for _, r := range rows {
					if containsStrL(pyx.ToStrList(pyx.Get(r, "constraintRefs")), pyx.GetS(c, "id")) {
						keep = true
						break
					}
				}
			}
			if keep {
				constraints = append(constraints, c)
			}
		}
		for id := range selectDependencies(constraints) {
			ids[id] = true
		}
		if len(ids) == previous {
			break
		}
	}
	keptEntities := pyx.L{}
	for _, e := range pyx.GetL(result, "entities") {
		if em, ok := e.(pyx.M); ok && ids[pyx.GetS(em, "id")] {
			keptEntities = append(keptEntities, em)
		}
	}
	result["entities"] = keptEntities
	ids = map[string]bool{}
	for _, e := range keptEntities {
		ids[pyx.GetS(e.(pyx.M), "id")] = true
	}
	result["constraints"] = deepCopyMList(constraints)
	result["unknowns"] = deepCopyMList(questions)
	remarks := map[string]bool{}
	for _, r := range rows {
		for _, v := range pyx.GetL(r, "remarkIds") {
			remarks[pyx.Str(v)] = true
		}
	}
	keptComments := pyx.L{}
	for _, cAny := range pyx.GetL(result, "pdComments") {
		c, ok := cAny.(pyx.M)
		if !ok {
			continue
		}
		affected := pyx.GetL(c, "affectedObjectIds")
		keep := len(affected) == 0 || remarks[pyx.GetS(c, "id")]
		if len(affected) == 0 && !remarks[pyx.GetS(c, "id")] {
			refs := pyx.GetL(c, "sourceRefs")
			keep = len(refs) == 0 || refKeyIntersects(reviewerPages(refs), covered)
		}
		if !keep {
			affectedSet := map[string]bool{}
			for _, a := range affected {
				affectedSet[pyx.Str(a)] = true
			}
			keep = mapIntersects(affectedSet, ids)
		}
		if keep {
			keptComments = append(keptComments, c)
		}
	}
	result["pdComments"] = keptComments
	if facts := pyx.GetL(result, "assignmentFacts"); len(facts) > 0 {
		keptFacts := pyx.L{}
		for _, fAny := range facts {
			fm, _ := fAny.(pyx.M)
			if fm == nil {
				continue
			}
			refs := pyx.GetL(fm, "sourceRefs")
			keep := len(refs) == 0 || refKeyIntersects(reviewerPages(refs), covered)
			if !keep {
				w, sn := pyx.GetS(fm, "work"), pyx.GetS(fm, "statement")
				for _, r := range rows {
					rn := pyx.GetS(r, "name")
					if factMatchesRowName(w, rn) || factMatchesRowName(sn, rn) {
						keep = true
						break
					}
				}
			}
			if keep {
				keptFacts = append(keptFacts, fm)
			}
		}
		result["assignmentFacts"] = keptFacts
	}
	keptAnswers := pyx.L{}
	for _, aAny := range pyx.GetL(result, "parameterAnswers") {
		if am, ok := aAny.(pyx.M); ok && ids[pyx.GetS(am, "entityId")] {
			keptAnswers = append(keptAnswers, am)
		}
	}
	result["parameterAnswers"] = keptAnswers
	if cl := pyx.GetL(result, "clarifications"); len(cl) > 0 {
		result["clarifications"] = scopeClarifications(cl, ids, rowIDs)
	}
	keptResearch := pyx.L{}
	for _, rAny := range pyx.GetL(result, "formulaResearch") {
		if rm, ok := rAny.(pyx.M); ok && rowIDs[pyx.GetS(rm, "rowId")] {
			keptResearch = append(keptResearch, rm)
		}
	}
	result["formulaResearch"] = keptResearch
	keptCoverage := pyx.L{}
	for _, rAny := range pyx.GetL(result, "coverage") {
		rm, ok := rAny.(pyx.M)
		if !ok {
			continue
		}
		if covered[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
			keptCoverage = append(keptCoverage, rm)
		}
	}
	result["coverage"] = keptCoverage
	if pyx.Has(result, "sheetInventory") {
		keptSheets := pyx.L{}
		for _, sAny := range pyx.GetL(result, "sheetInventory") {
			sm, ok := sAny.(pyx.M)
			if !ok {
				continue
			}
			if originalPages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] {
				keptSheets = append(keptSheets, sm)
			}
		}
		result["sheetInventory"] = keptSheets
	}
	for _, key := range []string{"numericSourceReview", "sourceNameReview"} {
		if report, ok := pyx.Get(result, key).(pyx.M); ok {
			sourceHash := pyx.Get(report, "sha256")
			delete(report, "sha256")
			for _, field := range []string{"checks", "proposedCorrections"} {
				if pyx.Has(report, field) {
					kept := pyx.L{}
					for _, cAny := range pyx.GetL(report, field) {
						if cm, ok := cAny.(pyx.M); ok && ids[pyx.GetS(cm, "entityId")] {
							kept = append(kept, cm)
						}
					}
					report[field] = kept
				}
			}
			report["sourceReportSha256"] = sourceHash
			report["scope"] = "reviewer_packet"
			report["sha256"] = Digest(report)
		}
	}
	delete(result, "readingEvidence")
	result["contextPacking"] = pyx.M{
		"version":                      version,
		"scopeRowIds":                  rowIDsOf(toMList(pyx.GetL(data, "rows"))),
		"relatedRowIds":                sortedStrings(mapKeysExcept(rowIDs, rowIDsOf(toMList(pyx.GetL(data, "rows"))))),
		"entityIds":                    sortedStrings(mapKeys(ids)),
		"scopePages":                   sortedPagePairs(covered),
		"originalPages":                sortedPagePairs(originalPages),
		"sourceDataSha256":             Digest(data),
		"sourceEntityCount":            int64(len(pyx.GetL(data, "entities"))),
		"projectRequirementsPreserved": true,
		"sourceFactsChanged":           false,
	}
	return trimPackedDataToBudget(result, packedDataByteBudget)
}

// packedDataByteBudget — потолок data пакета ревьюера: сверху ещё rules (~43 КБ),
// Instructions и резерв под вывод внутри ReaderReviewerPromptBytesBudget (104 КБ).
var packedDataByteBudget = 44 * 1024

// trimPackedDataToBudget — на больших ПД (200+ страниц) глобальные вопросы без
// привязок, ограничения и relatedObjectRows одного объекта могут превысить 100 КБ
// ещё до добавления страниц. Сами вопросы и ограничения остаются в итоговом
// результате; из промпта ревьюера убираем только избыточный контекст по приоритету.
func trimPackedDataToBudget(result pyx.M, budget int) pyx.M {
	size := func() int { return len(canonjson.MustCanonical(result)) }
	if size() <= budget {
		return result
	}
	note := func(k string, n int) {
		if n == 0 {
			return
		}
		if cp, ok := result["contextPacking"].(pyx.M); ok {
			cp[k] = int64(n)
			cp["trimmedToBudget"] = true
		}
	}
	dropFromList := func(key string, pred func(pyx.M) bool) int {
		list := pyx.GetL(result, key)
		if len(list) == 0 {
			return 0
		}
		type item struct {
			m pyx.M
			n int
		}
		items := make([]item, 0, len(list))
		for _, v := range list {
			if m, ok := v.(pyx.M); ok {
				items = append(items, item{m, len(canonjson.MustCanonical(m))})
			}
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].n > items[j].n })
		drop := map[string]bool{}
		dropped := 0
		for _, it := range items {
			if size() <= budget {
				break
			}
			id := pyx.GetS(it.m, "id")
			if id != "" && drop[id] {
				continue
			}
			if pred(it.m) {
				if id != "" {
					drop[id] = true
				} else {
					drop["\x00"+canonjson.MustCanonical(it.m)] = true
				}
				dropped++
			}
		}
		if dropped == 0 {
			return 0
		}
		kept := pyx.L{}
		for _, v := range list {
			m, _ := v.(pyx.M)
			id := pyx.GetS(m, "id")
			if id != "" && drop[id] {
				continue
			}
			if id == "" && drop["\x00"+canonjson.MustCanonical(m)] {
				continue
			}
			kept = append(kept, v)
		}
		result[key] = kept
		return dropped
	}

	// 1. Глобальные вопросы без страниц, строк и параметров — не несут доказательств
	// для конкретного пакета (остаются в итоговых вопросах комплекта).
	n := dropFromList("unknowns", func(q pyx.M) bool {
		return len(pyx.GetL(q, "rowIds")) == 0 && len(pyx.GetL(q, "parameterBindings")) == 0 &&
			len(pyx.GetL(q, "checkedSourceRefs")) == 0 && len(pyx.GetL(q, "affectedRowsOrOperations")) == 0
	})
	note("trimmedGlobalUnknowns", n)

	// 2. Вторичные строки соседних работ того же объекта.
	if size() > budget {
		related := len(pyx.GetL(result, "relatedObjectRows")) + len(pyx.GetL(result, "coordinationRows"))
		result["relatedObjectRows"] = pyx.L{}
		result["coordinationRows"] = pyx.L{}
		note("trimmedRelatedRows", related)
		scopeIDs := map[string]bool{}
		entityIDs := map[string]bool{}
		for _, r := range pyx.GetL(result, "rows") {
			if rm, ok := r.(pyx.M); ok {
				scopeIDs[pyx.GetS(rm, "id")] = true
				for _, id := range pyx.GetL(rm, "entityIds") {
					entityIDs[pyx.Str(id)] = true
				}
			}
		}
		keptU := pyx.L{}
		for _, qAny := range pyx.GetL(result, "unknowns") {
			if q, ok := qAny.(pyx.M); ok {
				for _, rid := range pyx.GetL(q, "rowIds") {
					if scopeIDs[pyx.Str(rid)] {
						keptU = append(keptU, q)
						break
					}
				}
			}
		}
		note("trimmedRelatedUnknowns", len(pyx.GetL(result, "unknowns"))-len(keptU))
		result["unknowns"] = keptU
		keptFR := pyx.L{}
		for _, fAny := range pyx.GetL(result, "formulaResearch") {
			if f, ok := fAny.(pyx.M); ok && scopeIDs[pyx.GetS(f, "rowId")] {
				keptFR = append(keptFR, f)
			}
		}
		result["formulaResearch"] = keptFR
		keptE := pyx.L{}
		for _, eAny := range pyx.GetL(result, "entities") {
			if e, ok := eAny.(pyx.M); ok && entityIDs[pyx.GetS(e, "id")] {
				keptE = append(keptE, e)
			}
		}
		note("trimmedRelatedEntities", len(pyx.GetL(result, "entities"))-len(keptE))
		result["entities"] = keptE
		for _, key := range []string{"numericSourceReview", "sourceNameReview"} {
			if rep, ok := result[key].(pyx.M); ok {
				if checks, ok := rep["checks"].(pyx.L); ok {
					kc := pyx.L{}
					for _, cAny := range checks {
						if c, ok := cAny.(pyx.M); ok && entityIDs[pyx.GetS(c, "entityId")] {
							kc = append(kc, c)
						}
					}
					rep["checks"] = kc
				}
			}
		}
	}

	// 3. Общие комментарии без источника и не привязанные к remarkIds строк.
	remarks := map[string]bool{}
	constraintRefs := map[string]bool{}
	for _, rAny := range pyx.GetL(result, "rows") {
		if r, ok := rAny.(pyx.M); ok {
			for _, id := range pyx.GetL(r, "remarkIds") {
				remarks[pyx.Str(id)] = true
			}
			for _, id := range pyx.GetL(r, "constraintRefs") {
				constraintRefs[pyx.Str(id)] = true
			}
		}
	}
	if size() > budget {
		n = dropFromList("pdComments", func(c pyx.M) bool {
			return !remarks[pyx.GetS(c, "id")] && len(pyx.GetL(c, "sourceRefs")) == 0
		})
		note("trimmedGlobalComments", n)
	}

	// 4. Ограничения без источника, не указанные в constraintRefs строк пакета.
	if size() > budget {
		n = dropFromList("constraints", func(c pyx.M) bool {
			return !constraintRefs[pyx.GetS(c, "id")] && len(pyx.GetL(c, "sourceRefs")) == 0
		})
		note("trimmedGlobalConstraints", n)
	}

	// 5. Вспомогательные блоки планирования доказательств.
	if size() > budget {
		auxDropped := 0
		for _, key := range []string{"engineeringEvidencePlan", "coordinationAuxiliary", "quantityAccountingContext", "projectQuantityDecisionContext"} {
			if pyx.Has(result, key) {
				delete(result, key)
				auxDropped++
			}
		}
		note("trimmedAuxiliaryBlocks", auxDropped)
	}

	// 6. Факты читателя на тех же страницах: при переполнении ревьюер сверяет
	// строки напрямую с pageEvidence, без дублирующего списка фактов.
	if size() > budget {
		n = dropFromList("assignmentFacts", func(pyx.M) bool { return true })
		note("trimmedAssignmentFacts", n)
	}

	// 7. Ограничения со ссылками на страницы пакета, не привязанные к constraintRefs.
	if size() > budget {
		n = dropFromList("constraints", func(c pyx.M) bool {
			return !constraintRefs[pyx.GetS(c, "id")]
		})
		note("trimmedPageConstraints", n)
	}

	// 8. Реестр документов накапливает sourceRefs со всех прочитанных частей
	// (до 100 ссылок на документ); ревьюеру достаточно идентификатора и пары ссылок.
	if size() > budget {
		slimmed := 0
		for _, dAny := range pyx.GetL(result, "documents") {
			if size() <= budget {
				break
			}
			if d, ok := dAny.(pyx.M); ok {
				if refs := pyx.GetL(d, "sourceRefs"); len(refs) > 2 {
					d["sourceRefs"] = refs[:2]
					slimmed++
				}
			}
		}
		note("slimmedDocumentRefs", slimmed)
	}
	return result
}

// packedDataV1 — порт packed_data_v1.
func packedDataV1(data pyx.M, scope, originals pyx.L) pyx.M {
	result := pyx.DeepCopyM(data)
	rows := packedRows(data)
	rowIDs := map[string]bool{}
	for _, r := range rows {
		rowIDs[pyx.GetS(r, "id")] = true
	}
	ids := EntitiesIn(rows)
	for id := range EntitiesIn(pyx.Get(data, "coordinationAuxiliary")) {
		ids[id] = true
	}
	covered := reviewerPages(scope)
	originalPages := reviewerPages(originals)
	for _, e := range pyx.GetL(data, "entities") {
		if em, ok := e.(pyx.M); ok && refKeyIntersects(reviewerPages(pyx.GetL(em, "sourceRefs")), covered) {
			ids[pyx.GetS(em, "id")] = true
		}
	}
	var questions, constraints []pyx.M
	for {
		previous := len(ids)
		questions = nil
		for _, qAny := range pyx.GetL(data, "unknowns") {
			question, ok := qAny.(pyx.M)
			if !ok {
				continue
			}
			targets := map[string]bool{}
			for _, id := range pyx.GetL(question, "rowIds") {
				targets[pyx.Str(id)] = true
			}
			bindings := EntitiesIn(pyx.Get(question, "parameterBindings"))
			keep := (len(targets) == 0 && len(bindings) == 0) || mapIntersects(targets, rowIDs) ||
				mapIntersects(bindings, ids) || refKeyIntersects(reviewerPages(pyx.GetL(question, "checkedSourceRefs")), covered)
			if keep && len(targets) == 0 && len(bindings) == 0 {
				refs := pyx.GetL(question, "checkedSourceRefs")
				if pyx.GetS(question, "effect") == "information" {
					keep = false
				} else {
					keep = len(refs) == 0 || refKeyIntersects(reviewerPages(refs), covered)
				}
			}
			if keep {
				questions = append(questions, question)
			}
		}
		for id := range EntitiesIn(questions) {
			ids[id] = true
		}
		for id := range EntitiesIn(pyx.Get(data, "questionsForResolution")) {
			ids[id] = true
		}
		constraints = nil
		for _, cAny := range pyx.GetL(data, "constraints") {
			c, ok := cAny.(pyx.M)
			if !ok {
				continue
			}
			affected := pyx.GetL(c, "affectedObjectIds")
			keep := len(affected) == 0
			if !keep {
				affectedSet := map[string]bool{}
				for _, a := range affected {
					affectedSet[pyx.Str(a)] = true
				}
				keep = mapIntersects(affectedSet, ids)
			}
			if !keep {
				for _, r := range rows {
					if containsStrL(pyx.ToStrList(pyx.Get(r, "constraintRefs")), pyx.GetS(c, "id")) {
						keep = true
						break
					}
				}
			}
			if keep {
				constraints = append(constraints, c)
			}
		}
		for id := range EntitiesIn(constraints) {
			ids[id] = true
		}
		if len(ids) == previous {
			break
		}
	}
	keptEntities := pyx.L{}
	for _, e := range pyx.GetL(result, "entities") {
		if em, ok := e.(pyx.M); ok && ids[pyx.GetS(em, "id")] {
			keptEntities = append(keptEntities, em)
		}
	}
	result["entities"] = keptEntities
	ids = map[string]bool{}
	for _, e := range keptEntities {
		ids[pyx.GetS(e.(pyx.M), "id")] = true
	}
	result["constraints"] = deepCopyMList(constraints)
	result["unknowns"] = deepCopyMList(questions)
	remarks := map[string]bool{}
	for _, r := range rows {
		for _, v := range pyx.GetL(r, "remarkIds") {
			remarks[pyx.Str(v)] = true
		}
	}
	keptComments := pyx.L{}
	for _, cAny := range pyx.GetL(result, "pdComments") {
		c, ok := cAny.(pyx.M)
		if !ok {
			continue
		}
		affected := pyx.GetL(c, "affectedObjectIds")
		keep := len(affected) == 0 || remarks[pyx.GetS(c, "id")]
		if len(affected) == 0 && !remarks[pyx.GetS(c, "id")] {
			refs := pyx.GetL(c, "sourceRefs")
			keep = len(refs) == 0 || refKeyIntersects(reviewerPages(refs), covered)
		}
		if !keep {
			affectedSet := map[string]bool{}
			for _, a := range affected {
				affectedSet[pyx.Str(a)] = true
			}
			keep = mapIntersects(affectedSet, ids)
		}
		if keep {
			keptComments = append(keptComments, c)
		}
	}
	result["pdComments"] = keptComments
	if facts := pyx.GetL(result, "assignmentFacts"); len(facts) > 0 {
		keptFacts := pyx.L{}
		for _, fAny := range facts {
			fm, _ := fAny.(pyx.M)
			if fm == nil {
				continue
			}
			refs := pyx.GetL(fm, "sourceRefs")
			keep := len(refs) == 0 || refKeyIntersects(reviewerPages(refs), covered)
			if !keep {
				w, sn := pyx.GetS(fm, "work"), pyx.GetS(fm, "statement")
				for _, r := range rows {
					rn := pyx.GetS(r, "name")
					if factMatchesRowName(w, rn) || factMatchesRowName(sn, rn) {
						keep = true
						break
					}
				}
			}
			if keep {
				keptFacts = append(keptFacts, fm)
			}
		}
		result["assignmentFacts"] = keptFacts
	}
	keptAnswers := pyx.L{}
	for _, aAny := range pyx.GetL(result, "parameterAnswers") {
		if am, ok := aAny.(pyx.M); ok && ids[pyx.GetS(am, "entityId")] {
			keptAnswers = append(keptAnswers, am)
		}
	}
	result["parameterAnswers"] = keptAnswers
	if cl := pyx.GetL(result, "clarifications"); len(cl) > 0 {
		result["clarifications"] = scopeClarifications(cl, ids, rowIDs)
	}
	keptResearch := pyx.L{}
	for _, rAny := range pyx.GetL(result, "formulaResearch") {
		if rm, ok := rAny.(pyx.M); ok && rowIDs[pyx.GetS(rm, "rowId")] {
			keptResearch = append(keptResearch, rm)
		}
	}
	result["formulaResearch"] = keptResearch
	keptCoverage := pyx.L{}
	for _, rAny := range pyx.GetL(result, "coverage") {
		rm, ok := rAny.(pyx.M)
		if !ok {
			continue
		}
		if covered[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
			keptCoverage = append(keptCoverage, rm)
		}
	}
	result["coverage"] = keptCoverage
	if pyx.Has(result, "sheetInventory") {
		keptSheets := pyx.L{}
		for _, sAny := range pyx.GetL(result, "sheetInventory") {
			sm, ok := sAny.(pyx.M)
			if !ok {
				continue
			}
			if originalPages[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] {
				keptSheets = append(keptSheets, sm)
			}
		}
		result["sheetInventory"] = keptSheets
	}
	for _, key := range []string{"numericSourceReview", "sourceNameReview"} {
		if report, ok := pyx.Get(result, key).(pyx.M); ok {
			sourceHash := pyx.Get(report, "sha256")
			delete(report, "sha256")
			for _, field := range []string{"checks", "proposedCorrections"} {
				if pyx.Has(report, field) {
					kept := pyx.L{}
					for _, cAny := range pyx.GetL(report, field) {
						if cm, ok := cAny.(pyx.M); ok && ids[pyx.GetS(cm, "entityId")] {
							kept = append(kept, cm)
						}
					}
					report[field] = kept
				}
			}
			report["sourceReportSha256"] = sourceHash
			report["scope"] = "reviewer_packet"
			report["sha256"] = Digest(report)
		}
	}
	delete(result, "readingEvidence")
	result["contextPacking"] = pyx.M{
		"version":                      ReviewerContextVersionV1,
		"scopeRowIds":                  rowIDsOf(toMList(pyx.GetL(data, "rows"))),
		"relatedRowIds":                sortedStrings(mapKeysExcept(rowIDs, rowIDsOf(toMList(pyx.GetL(data, "rows"))))),
		"entityIds":                    sortedStrings(mapKeys(ids)),
		"scopePages":                   sortedPagePairs(covered),
		"originalPages":                sortedPagePairs(originalPages),
		"sourceDataSha256":             Digest(data),
		"sourceEntityCount":            int64(len(pyx.GetL(data, "entities"))),
		"projectRequirementsPreserved": true,
		"sourceFactsChanged":           false,
	}
	return result
}

func packedRows(data pyx.M) []pyx.M {
	rows := []pyx.M{}
	for _, key := range []string{"rows", "relatedObjectRows", "coordinationRows"} {
		for _, r := range pyx.GetL(data, key) {
			if rm, ok := r.(pyx.M); ok {
				rows = append(rows, rm)
			}
		}
	}
	return rows
}

func mapKeys(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}

func mapKeysExcept(m map[string]bool, exclude []string) []string {
	ex := map[string]bool{}
	for _, e := range exclude {
		ex[e] = true
	}
	out := []string{}
	for k := range m {
		if !ex[k] {
			out = append(out, k)
		}
	}
	return out
}

func sortedStrings(in []string) pyx.L {
	out := append([]string{}, in...)
	sort.Strings(out)
	return pyx.L(stringsToAnyIface(out))
}

func sortedPagePairs(pages map[pyx.RefKey]bool) pyx.L {
	keys := []pyx.RefKey{}
	for k := range pages {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].FileID != keys[j].FileID {
			return keys[i].FileID < keys[j].FileID
		}
		return keys[i].Page < keys[j].Page
	})
	out := pyx.L{}
	for _, k := range keys {
		out = append(out, pyx.L{k.FileID, k.Page})
	}
	return out
}

// ReviewerPacket — один пакет проверяющего (rows, scope, partId).
type ReviewerPacket struct {
	Rows   []pyx.M
	Scope  pyx.L
	PartID string
}

// maxReviewerOriginalPages — потолок страниц оригиналов в одном вызове ревьюера.
// Вспомогательные блоки (engineeringEvidencePlan, coordinationAuxiliary, сущности)
// на больших ПД добавляли 24–100 страниц, и даже 512 Б/страницу превышало остаток
// окна. Приоритет — страницы самого пакета (scope), затем ссылки строк.
var maxReviewerOriginalPages = 5

func capReviewerOriginals(originals, scope pyx.L, maxPages int) pyx.L {
	if len(scope) > maxPages {
		maxPages = len(scope)
	}
	if len(originals) <= maxPages {
		return originals
	}
	inScope := reviewerPages(scope)
	seen := map[pyx.RefKey]bool{}
	out := pyx.L{}
	add := func(wantScope bool) {
		for _, rAny := range originals {
			if len(out) >= maxPages {
				return
			}
			rm, ok := rAny.(pyx.M)
			if !ok {
				continue
			}
			k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(rm["page"])}
			if seen[k] || inScope[k] != wantScope {
				continue
			}
			seen[k] = true
			out = append(out, rAny)
		}
	}
	add(true)
	add(false)
	return out
}

// SplitPacket — порт split_packet: каждая строка/страница — ровно один владелец.
func SplitPacket(rows []pyx.M, scope pyx.L, partID string) []ReviewerPacket {
	if len(rows) > 1 {
		middle := len(rows) / 2
		pageMiddle := len(scope) / 2
		return []ReviewerPacket{
			{rows[:middle], scope[:pageMiddle], partID + ".c0"},
			{rows[middle:], scope[pageMiddle:], partID + ".c1"},
		}
	}
	if len(rows) > 0 && len(scope) > 0 {
		return []ReviewerPacket{
			{rows, pyx.L{}, partID + ".r"},
			{nil, scope, partID + ".p"},
		}
	}
	if len(scope) > 1 {
		middle := len(scope) / 2
		return []ReviewerPacket{
			{nil, scope[:middle], partID + ".c0"},
			{nil, scope[middle:], partID + ".c1"},
		}
	}
	return nil
}

// PendingPackets — порт pending_packets: переиспользование оплаченных пакетов.
func PendingPackets(rows []pyx.M, scope pyx.L, partID string, calls []pyx.M, phase string,
	savedRows map[string]bool, savedPages map[pyx.RefKey]bool) []ReviewerPacket {
	prefix := phase + ".three."
	exact := prefix + partID
	descendants := []pyx.M{}
	hasExact := false
	for _, c := range calls {
		phaseKey := pyx.GetS(c, "phase")
		if phaseKey == exact {
			hasExact = true
		}
		if strings.HasPrefix(phaseKey, exact+".") {
			descendants = append(descendants, c)
		}
	}
	if hasExact && len(descendants) == 0 {
		return []ReviewerPacket{{rows, scope, partID}}
	}
	if len(descendants) == 0 {
		return []ReviewerPacket{{rows, scope, partID}}
	}
	byID := map[string]pyx.M{}
	for _, r := range rows {
		byID[pyx.GetS(r, "id")] = r
	}
	wantedPages := reviewerPages(scope)
	ownedRows := map[string]bool{}
	ownedPages := map[pyx.RefKey]bool{}
	pending := []ReviewerPacket{}
	type indexedCall struct {
		idx  int
		call pyx.M
	}
	indexed := []indexedCall{}
	for i, c := range descendants {
		indexed = append(indexed, indexedCall{i, c})
	}
	sort.Slice(indexed, func(i, j int) bool {
		a := pyx.Str(pyx.Get(indexed[i].call, "created_at"))
		b := pyx.Str(pyx.Get(indexed[j].call, "created_at"))
		if a != b {
			return a < b
		}
		return indexed[i].idx < indexed[j].idx
	})
	for _, item := range indexed {
		call := item.call
		metrics := pyx.GetM(call, "response_json")
		marker := pyx.Get(metrics, "reviewerContextPacking")
		if marker == nil {
			marker = pyx.Get(pyx.GetM(pyx.GetM(pyx.GetM(metrics, "contextAudit"), "context"), "data"), "contextPacking")
		}
		markerM, ok := marker.(pyx.M)
		if !ok {
			panic(rb("three_agent_saved_reviewer_packet_unknown"))
		}
		version := pyx.GetS(markerM, "version")
		if version != ReviewerContextVersionV1 && version != ReviewerContextVersionV2 &&
			version != ReviewerContextVersionV3 && version != ReviewerContextVersion {
			panic(rb("three_agent_saved_reviewer_packet_unknown"))
		}
		ids := pyx.ToStrList(pyx.Get(markerM, "scopeRowIds"))
		pageSet := map[pyx.RefKey]bool{}
		for _, p := range pyx.GetL(markerM, "scopePages") {
			if pl, ok := p.(pyx.L); ok && len(pl) == 2 {
				pageSet[pyx.RefKey{FileID: pyx.Str(pl[0]), Page: pyx.Num(pl[1])}] = true
			}
		}
		retained := true
		for _, id := range ids {
			if !savedRows[id] {
				retained = false
			}
		}
		for k := range pageSet {
			if !savedPages[k] {
				retained = false
			}
		}
		if retained {
			continue
		}
		completed := pyx.GetS(call, "state") == "completed" && pyx.Get(call, "raw_output_json") != nil
		invalid := false
		keptIDs := []string{}
		for _, id := range ids {
			if byID[id] == nil {
				if completed {
					continue
				}
				invalid = true
			}
			if ownedRows[id] {
				invalid = true
			}
			keptIDs = append(keptIDs, id)
		}
		keptPages := map[pyx.RefKey]bool{}
		for k := range pageSet {
			if !wantedPages[k] {
				if completed {
					continue
				}
				invalid = true
			}
			if ownedPages[k] {
				invalid = true
			}
			keptPages[k] = true
		}
		if invalid {
			panic(rb("three_agent_saved_reviewer_scope_changed"))
		}
		key := strings.TrimPrefix(pyx.GetS(call, "phase"), prefix)
		packetRows := []pyx.M{}
		for _, id := range keptIDs {
			packetRows = append(packetRows, byID[id])
		}
		packetScope := pyx.L{}
		for _, p := range scope {
			pm := p.(pyx.M)
			if keptPages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] {
				packetScope = append(packetScope, pm)
			}
		}
		pending = append(pending, ReviewerPacket{packetRows, packetScope, key})
		for _, id := range keptIDs {
			ownedRows[id] = true
		}
		for k := range keptPages {
			ownedPages[k] = true
		}
	}
	remainingRows := []pyx.M{}
	for _, r := range rows {
		if !ownedRows[pyx.GetS(r, "id")] {
			remainingRows = append(remainingRows, r)
		}
	}
	remainingScope := pyx.L{}
	for _, p := range scope {
		pm := p.(pyx.M)
		if !ownedPages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] {
			remainingScope = append(remainingScope, pm)
		}
	}
	if len(remainingRows) > 0 || len(remainingScope) > 0 {
		key := partID + ".u" + Digest(pyx.L{stringsToAnyIface(rowIDsOf(remainingRows)), remainingScope})[:16]
		for _, c := range calls {
			if pyx.GetS(c, "phase") == prefix+key {
				panic(rb("three_agent_saved_reviewer_packet_collision"))
			}
		}
		pending = append(pending, ReviewerPacket{remainingRows, remainingScope, key})
	}
	return pending
}

// RestorePacket — порт restore_packet: неизменный оплаченный пакет использует
// точный сохранённый контекст и порядок страниц.
func RestorePacket(existing pyx.M, data pyx.M, scope, originals pyx.L) (pyx.M, pyx.L, pyx.L) {
	if existing == nil {
		return nil, nil, nil
	}
	audit := pyx.GetM(pyx.GetM(existing, "response_json"), "contextAudit")
	context := pyx.GetM(audit, "context")
	if context == nil {
		return nil, nil, nil
	}
	old := pyx.GetM(context, "data")
	// Завершённый оплаченный ответ при изменении контекста (детерминированный
	// карантин галлюцинаций, исправление objectId/coveredByNorm/sourceTokens)
	// пересобирается через PackedData и повторно валидируется NormalizeWire +
	// ValidateContract в runner.Call без нового вызова модели.
	completed := pyx.GetS(existing, "state") == "completed" && pyx.Get(existing, "raw_output_json") != nil
	if pyx.GetS(pyx.GetM(audit, "input"), "requestHash") != pyx.GetS(existing, "request_sha256") ||
		pyx.GetS(context, "role") != "reviewer" || pyx.GetM(old, "contextPacking") == nil ||
		canonjson.MustCanonical(pyx.Get(old, "rowContextHashes")) != canonjson.MustCanonical(pyx.Get(data, "rowContextHashes")) {
		if completed {
			return nil, nil, nil
		}
		panic(rb("three_agent_saved_reviewer_receipt_invalid"))
	}
	facts := map[string]pyx.M{}
	for _, e := range pyx.GetL(data, "entities") {
		if em, ok := e.(pyx.M); ok {
			facts[pyx.GetS(em, "id")] = em
		}
	}
	for _, e := range pyx.GetL(old, "entities") {
		em, ok := e.(pyx.M)
		if !ok {
			continue
		}
		fact := facts[pyx.GetS(em, "id")]
		if fact == nil || !sameCanonicalNumbers(fact, em) {
			if completed {
				return nil, nil, nil
			}
			panic(rb("three_agent_saved_reviewer_facts_changed"))
		}
	}
	if !sameRefKeys(reviewerPages(pyx.GetL(context, "scopePages")), reviewerPages(scope)) ||
		!sameIDList(pyx.GetL(old, "rows"), pyx.GetL(data, "rows")) {
		if completed {
			return nil, nil, nil
		}
		panic(rb("three_agent_saved_reviewer_scope_changed"))
	}
	return pyx.DeepCopyM(old), pyx.DeepCopyL(pyx.GetL(context, "scopePages")), pyx.DeepCopyL(pyx.GetL(context, "originalPages"))
}

// sameCanonicalNumbers — сравнение канонических форм с приведением целых
// float64 (1.0 из JSONB-раундтрипа) к int64 (1).
func sameCanonicalNumbers(a, b any) bool {
	return Digest(normalizeWholeNumbers(a)) == Digest(normalizeWholeNumbers(b))
}

func normalizeWholeNumbers(v any) any {
	switch t := v.(type) {
	case pyx.M:
		out := pyx.M{}
		for k, x := range t {
			out[k] = normalizeWholeNumbers(x)
		}
		return out
	case pyx.L:
		out := make(pyx.L, len(t))
		for i, x := range t {
			out[i] = normalizeWholeNumbers(x)
		}
		return out
	case float64:
		if t == math.Trunc(t) && !math.IsInf(t, 0) && math.Abs(t) < 1<<53 {
			return int64(t)
		}
		return t
	default:
		return v
	}
}

func sameRefKeys(a, b map[pyx.RefKey]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func sameIDList(a, b pyx.L) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		am, _ := a[i].(pyx.M)
		bm, _ := b[i].(pyx.M)
		if pyx.GetS(am, "id") != pyx.GetS(bm, "id") {
			return false
		}
	}
	return true
}

func refKeyIntersects(a, b map[pyx.RefKey]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

func deepCopyMList(in []pyx.M) pyx.L {
	out := pyx.L{}
	for _, m := range in {
		out = append(out, pyx.DeepCopy(m))
	}
	return out
}
