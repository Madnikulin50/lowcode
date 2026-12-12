package three

import (
	"fmt"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Иерархический composer (этап «большие документы», 2): когда сущности всех
// reader-частей не помещаются в окно модели, композиция идёт группами —
// composer.three.gNN с ограниченным набором сущностей, результаты сливаются
// программно. Каждая группа фиксируется в журнале и stage-артефактах,
// слияние детерминировано: точные дубликаты строк схлопываются, конфликты
// остаются отдельными строками для сверки ревьюером (существующая механика
// composition-вопросов).

// composerDataBudget — бюджет canonical-размера data одного вызова composer.
// Окно 32k токенов ≈ 55–70 КБ requestText; инструкции+правила+шаблоны ≈ 31 КБ.
const composerDataBudget = 36 * 1024

// composerGroupMinEntities — минимальный бюджет сущностей на группу.
const composerGroupMinEntities = 8 * 1024

// composerGroupMaxFacts — дробление по числу фактов читателя: вывод ВОР
// растёт со строками (~0.5k токенов на строку × 34 обязательных поля), и
// при 30+ фактах одна группа не умещается в вывод (~16k) даже с ужатым
// evidence. Чанки по 14 фактов → ~7–10k токенов на группу.
const composerGroupMaxFacts = 8
const composerGroupFactChunk = 6

// composerGroups — разбиение data composer'а на группы. Приоритет: по
// числу фактов (выходное окно), затем по байтам сущностей (входное окно).
// Возвращает список (partID, data): один элемент ("global") — прежнее
// поведение байт-в-байт.
func composerGroups(data pyx.M) []pyx.M {
	if relevant := composerRelevantFacts(pyx.GetL(data, "assignmentFacts")); len(relevant) > 0 {
		if len(relevant) != len(pyx.GetL(data, "assignmentFacts")) {
			data = pyx.DeepCopyM(data)
			data["assignmentFacts"] = relevant
		}
	}
	if facts := pyx.GetL(data, "assignmentFacts"); len(facts) > composerGroupMaxFacts {
		chunks := []pyx.L{}
		for i := 0; i < len(facts); i += composerGroupFactChunk {
			end := i + composerGroupFactChunk
			if end > len(facts) {
				end = len(facts)
			}
			chunks = append(chunks, facts[i:end])
		}
		chunkEntities := partitionEntitiesForFactChunks(pyx.GetL(data, "entities"), chunks)
		out := make([]pyx.M, 0, len(chunks))
		for ci, chunk := range chunks {
			gd := pyx.DeepCopyM(data)
			gd["assignmentFacts"] = chunk
			gd["entities"] = chunkEntities[ci]
			scopeComposerGroupContext(gd, chunk, chunkEntities[ci])
			n := int64(ci + 1)
			gd["compositionGroup"] = pyx.M{"index": n,
				"count": int64(len(chunks)),
				"note":  "Композиция по группам фактов читателя (выходное окно модели); создавай строки только по фактам текущей группы, строки других групп сольёт программа. Не выдумывай работы по штампам, фотоотчётам, историческим справкам и замечаниям без конкретной работы; если подходящих работ нет — верни rows: []."}
			out = append(out, pyx.M{"partId": fmt.Sprintf("g%03d", n), "data": gd})
		}
		return out
	}
	entities := pyx.GetL(data, "entities")
	if len(entities) == 0 || canonicalLen(data) <= composerDataBudget {
		return []pyx.M{{"partId": "global", "data": data}}
	}
	base := pyx.DeepCopyM(data)
	base["entities"] = pyx.L{}
	entityBudget := composerDataBudget - canonicalLen(base)
	if entityBudget < composerGroupMinEntities {
		entityBudget = composerGroupMinEntities
	}
	groups := []pyx.L{}
	current := pyx.L{}
	currentSize := 0
	for _, e := range entities {
		size := canonicalLen(e)
		if len(current) > 0 && currentSize+size > entityBudget {
			groups = append(groups, current)
			current = pyx.L{}
			currentSize = 0
		}
		current = append(current, e)
		currentSize += size
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}
	if len(groups) <= 1 {
		return []pyx.M{{"partId": "global", "data": data}}
	}
	out := make([]pyx.M, 0, len(groups))
	for i, g := range groups {
		gd := pyx.DeepCopyM(base)
		gd["entities"] = g
		gd["compositionGroup"] = pyx.M{"index": int64(i + 1), "count": int64(len(groups)),
			"note": "Композиция выполняется по группам сущностей; строки других групп сольёт программа."}
		out = append(out, pyx.M{"partId": fmt.Sprintf("g%03d", i+1), "data": gd})
	}
	return out
}

func canonicalLen(v any) int {
	return len(canonjson.MustCanonical(v))
}

// partitionEntitiesForFactChunks — закрепляет сущность за чанком фактов,
// которому она соответствует, чтобы группы не строили строки по чужим фактам.
// Несопоставленные сущности (геометрия с чертежей и т.п.) остаются в первом
// чанке; если не совпала ни одна — сохраняется прежний общий список.
func partitionEntitiesForFactChunks(entities pyx.L, chunks []pyx.L) []pyx.L {
	out := make([]pyx.L, len(chunks))
	for ci := range out {
		out[ci] = pyx.L{}
	}
	if len(chunks) <= 1 || len(entities) == 0 {
		for ci := range out {
			out[ci] = entities
		}
		return out
	}
	matchedAny := false
	for _, eAny := range entities {
		em, ok := eAny.(pyx.M)
		if !ok {
			continue
		}
		ename := normalizeFactName(pyx.GetS(em, "name"))
		eid := pyx.GetS(em, "id")
		hits := []int{}
		for ci, facts := range chunks {
			if entityMatchesFacts(em, ename, eid, facts) {
				hits = append(hits, ci)
			}
		}
		if len(hits) == 0 {
			continue
		}
		matchedAny = true
		for _, ci := range hits {
			out[ci] = append(out[ci], em)
		}
	}
	if !matchedAny {
		for ci := range out {
			out[ci] = entities
		}
		return out
	}
	for _, eAny := range entities {
		em, ok := eAny.(pyx.M)
		if !ok {
			continue
		}
		ename := normalizeFactName(pyx.GetS(em, "name"))
		eid := pyx.GetS(em, "id")
		found := false
		for _, facts := range chunks {
			if entityMatchesFacts(em, ename, eid, facts) {
				found = true
				break
			}
		}
		if !found {
			switch pyx.GetS(em, "kind") {
			case "technology", "material", "project_quantity", "control_estimate", "quotation":
				continue
			}
			out[0] = append(out[0], em)
		}
	}
	return out
}

func entityMatchesFacts(em pyx.M, ename, eid string, facts pyx.L) bool {
	for _, fAny := range facts {
		fm, ok := fAny.(pyx.M)
		if !ok {
			continue
		}
		if obj := pyx.GetS(fm, "object"); obj == eid {
			return true
		}
		candidates := []string{pyx.GetS(fm, "work"), pyx.GetS(fm, "object")}
		stmt := pyx.GetS(fm, "statement")
		if _, _, sepIdx, ok := parseFactQuantity(stmt); ok {
			prefix := strings.TrimSpace(stmt[:sepIdx])
			candidates = append(candidates, sectionPrefixRe.ReplaceAllString(prefix, ""), prefix)
		}
		for _, c := range candidates {
			fn := normalizeFactName(c)
			if fn == "" {
				continue
			}
			if fn == ename || (len([]rune(fn)) >= 12 && strings.HasPrefix(ename, fn)) ||
				(len([]rune(ename)) >= 12 && strings.HasPrefix(fn, ename)) {
				return true
			}
		}
	}
	return false
}

// normalizeMergedRow — устраняет типовые ошибки эха модели в строках групп:
// денежные суммы не являются физическими работами, а compositionScope обязан
// совпадать с единственными objectId/operationKey строки.
func normalizeMergedRow(row pyx.M) bool {
	if isMoneyUnit(pyx.GetS(row, "unit")) {
		return false
	}
	if oid := pyx.GetS(row, "objectId"); oid != "" {
		scope := pyx.GetM(row, "compositionScope")
		if scope == nil {
			scope = pyx.M{}
			row["compositionScope"] = scope
		}
		scope["objectIds"] = pyx.L{oid}
		if op := pyx.GetS(row, "operationKey"); op != "" {
			scope["operationKeys"] = pyx.L{op}
		}
	}
	return true
}

// mergeComposerOutputs — слияние выходов групп composer'а. Идентификаторы
// строк/материалов/находок префиксуются группой (модель нумерует с r1 в
// каждой группе); дубликаты схлопываются — первое вхождение побеждает,
// остальные в журнал.
func mergeComposerOutputs(groups []pyx.M) (pyx.M, pyx.M) {
	if len(groups) == 1 {
		return groups[0], nil
	}
	merged := pyx.M{}
	journal := pyx.M{"groups": int64(len(groups))}
	lists := []string{"rows", "materials", "formulaResearch", "findings", "referencePlan",
		"workSuggestions", "unknowns", "ruleChecks", "sectionLinks", "ancillaryChecks",
		"projectQuantityDecisions"}
	seenRow := map[string]string{}
	deduped := []string{}
	for _, key := range lists {
		out := pyx.L{}
		for gi, g := range groups {
			prefix := fmt.Sprintf("g%03d:", gi+1)
			for _, itAny := range pyx.GetL(g, key) {
				im, ok := itAny.(pyx.M)
				if !ok {
					out = append(out, itAny)
					continue
				}
				cp := pyx.DeepCopyM(im)
				if id := pyx.GetS(cp, "id"); id != "" {
					cp["id"] = prefix + id
				}
				if rowID := pyx.GetS(cp, "rowId"); rowID != "" {
					cp["rowId"] = prefix + rowID
				}
				if key == "rows" || key == "materials" {
					if key == "rows" && !normalizeMergedRow(cp) {
						deduped = append(deduped, pyx.GetS(cp, "id")+" (денежная сумма)")
						continue
					}
					sig := pyx.GetS(cp, "operationKey") + "|" + pyx.GetS(cp, "workZone") + "|" +
						pyx.GetS(cp, "unit") + "|" + pyx.GetS(cp, "name") + "|" + pyx.GetS(cp, "objectId")
					looseSig := key + "|" + pyx.GetS(cp, "objectId") + "|" + normalizeFactName(pyx.GetS(cp, "name")) + "|" + normalizeUnit(pyx.GetS(cp, "unit"))
					if first, dup := seenRow[sig]; dup {
						deduped = append(deduped, pyx.GetS(cp, "id")+"≈"+first)
						continue
					}
					if first, dup := seenRow[looseSig]; dup && normalizeFactName(pyx.GetS(cp, "name")) != "" {
						deduped = append(deduped, pyx.GetS(cp, "id")+"≈"+first)
						continue
					}
					seenRow[sig] = pyx.GetS(cp, "id")
					seenRow[looseSig] = pyx.GetS(cp, "id")
				}
				out = append(out, cp)
			}
		}
		merged[key] = out
	}
	// Покрытие правил дублируется каждой группой: схлопывание по ruleId,
	// needs_review важнее pass/not_applicable.
	if checks, ok := merged["ruleChecks"].(pyx.L); ok && len(checks) > 0 {
		order := []string{}
		byID := map[string]pyx.M{}
		for _, cAny := range checks {
			cm, ok := cAny.(pyx.M)
			if !ok {
				continue
			}
			id := pyx.GetS(cm, "ruleId")
			if prev, seen := byID[id]; seen {
				if pyx.GetS(prev, "status") != "needs_review" && pyx.GetS(cm, "status") == "needs_review" {
					byID[id] = cm
				}
				continue
			}
			order = append(order, id)
			byID[id] = cm
		}
		dedup := make(pyx.L, 0, len(order))
		for _, id := range order {
			dedup = append(dedup, byID[id])
		}
		merged["ruleChecks"] = dedup
	}
	if len(deduped) > 0 {
		journal["deduplicatedRows"] = deduped
	}
	return merged, journal
}

// scopeComposerGroupContext — оставляет в контексте группы только покрытие,
// документы, замечания ПД, вопросы и ограничения, относящиеся к страницам,
// объектам и сущностям её фактов. Иначе каждая из десятков групп получает
// сотни КБ чужих unknowns/pdComments/conflictingReadings со всего комплекта.
func scopeComposerGroupContext(gd pyx.M, chunk pyx.L, entities pyx.L) {
	groupPages := map[pyx.RefKey]bool{}
	groupObjects := map[string]bool{}
	groupEntityIDs := map[string]bool{}
	for _, fAny := range chunk {
		fm, _ := fAny.(pyx.M)
		if fm == nil {
			continue
		}
		for r := range pagesOf(pyx.GetL(fm, "sourceRefs")) {
			groupPages[r] = true
		}
		if obj := pyx.GetS(fm, "object"); obj != "" {
			groupObjects[obj] = true
		}
		if obj := pyx.GetS(fm, "objectId"); obj != "" {
			groupObjects[obj] = true
		}
	}
	for _, eAny := range entities {
		em, _ := eAny.(pyx.M)
		if em == nil {
			continue
		}
		for r := range pagesOf(pyx.GetL(em, "sourceRefs")) {
			groupPages[r] = true
		}
		if id := pyx.GetS(em, "id"); id != "" {
			groupEntityIDs[id] = true
		}
		if obj := pyx.GetS(em, "objectId"); obj != "" {
			groupObjects[obj] = true
		}
	}
	touchesPages := func(v any) bool {
		for _, r := range references(v) {
			if groupPages[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}] {
				return true
			}
		}
		return false
	}
	if cov := pyx.GetL(gd, "coverage"); len(cov) > 0 {
		kept := pyx.L{}
		for _, cAny := range cov {
			cm, _ := cAny.(pyx.M)
			if cm != nil && groupPages[pyx.RefKey{FileID: pyx.GetS(cm, "fileId"), Page: pyx.Num(pyx.Get(cm, "page"))}] {
				kept = append(kept, cm)
			}
		}
		gd["coverage"] = kept
	}
	if docs := pyx.GetL(gd, "documents"); len(docs) > 0 {
		kept := pyx.L{}
		for _, dAny := range docs {
			dm, _ := dAny.(pyx.M)
			if dm == nil {
				continue
			}
			cp := pyx.DeepCopyM(dm)
			delete(cp, "conflictingReadings")
			refs := pyx.L{}
			for _, rAny := range pyx.GetL(cp, "sourceRefs") {
				rm, _ := rAny.(pyx.M)
				if rm != nil && groupPages[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
					refs = append(refs, rm)
				}
			}
			if len(refs) > 0 {
				cp["sourceRefs"] = refs
				kept = append(kept, cp)
			}
		}
		gd["documents"] = kept
	}
	if comments := pyx.GetL(gd, "pdComments"); len(comments) > 0 {
		kept := pyx.L{}
		for _, cAny := range comments {
			if touchesPages(cAny) {
				kept = append(kept, cAny)
			}
		}
		gd["pdComments"] = kept
	}
	if unknowns := pyx.GetL(gd, "unknowns"); len(unknowns) > 0 {
		kept := pyx.L{}
		for _, uAny := range unknowns {
			um, _ := uAny.(pyx.M)
			if um == nil {
				continue
			}
			if touchesPages(um) || groupObjects[pyx.GetS(um, "objectId")] {
				kept = append(kept, um)
				continue
			}
			bound := false
			for _, bAny := range pyx.GetL(um, "parameterBindings") {
				bm, _ := bAny.(pyx.M)
				if bm != nil && groupEntityIDs[pyx.GetS(bm, "entityId")] {
					bound = true
					break
				}
			}
			if !bound {
				for _, idAny := range pyx.GetL(um, "entityIds") {
					if groupEntityIDs[pyx.Str(idAny)] {
						bound = true
						break
					}
				}
			}
			if bound {
				kept = append(kept, um)
			}
		}
		gd["unknowns"] = kept
	}
	if constraints := pyx.GetL(gd, "constraints"); len(constraints) > 0 {
		kept := pyx.L{}
		for _, cAny := range constraints {
			cm, _ := cAny.(pyx.M)
			if cm == nil {
				continue
			}
			affected := pyx.GetL(cm, "affectedObjectIds")
			if len(affected) == 0 || touchesPages(cm) {
				kept = append(kept, cm)
				continue
			}
			for _, a := range affected {
				if groupObjects[pyx.Str(a)] {
					kept = append(kept, cm)
					break
				}
			}
		}
		gd["constraints"] = kept
	}
}
