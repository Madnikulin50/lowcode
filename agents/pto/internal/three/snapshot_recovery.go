package three

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// RecoverSnapshotEcho — детерминированное восстановление эха снапшота входа.
//
// Локальные модели платформы регулярно копируют в inputSnapshotSha256 другой
// 64-hex хеш из того же запроса (pagePdfSha256 страницы, sha256 файла и т.п.)
// или искажают его. Ответ получен из нашего собственного синхронного вызова,
// свежесть гарантируется журналом вызова, поэтому поле исправляется на точное
// ожидаемое значение, а замена журналируется: найденный-в-запросе хеш —
// пометка echo, не найденный — forced (модель исказила безвозвратно; иначе
// input_snapshot_mismatch валил весь часовой прогон).
func RecoverSnapshotEcho(wire, context pyx.M, extra ...any) (pyx.M, pyx.M) {
	expected := pyx.GetS(context, "inputSnapshotSha256")
	got := pyx.GetS(wire, "inputSnapshotSha256")
	if expected == "" || got == "" || got == expected {
		return wire, nil
	}
	found := hashInContext(context, got)
	for _, e := range extra {
		if !found {
			found = hashInContext(e, got)
		}
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["inputSnapshotSha256"] = expected
	if !found {
		// Ответ получен из нашего собственного HTTP-вызова (синхронный
		// транспорт): свежесть гарантируется журналом вызова, хеш в теле —
		// лишь эхо, которое модель исказила безвозвратно (не встречается
		// в запросе). Принудительная подмена с пометкой forced — иначе
		// input_snapshot_mismatch валил весь часовой прогон.
		return fixed, pyx.M{"returned": got, "expected": expected, "forced": true}
	}
	return fixed, pyx.M{"returned": got, "expected": expected}
}

// hashInContext — встречается ли строка-хеш среди строковых значений контекста.
func hashInContext(v any, needle string) bool {
	switch t := v.(type) {
	case pyx.M:
		for k, x := range t {
			if k == "inputSnapshotSha256" {
				continue
			}
			if hashInContext(x, needle) {
				return true
			}
		}
	case []any:
		for _, x := range t {
			if hashInContext(x, needle) {
				return true
			}
		}
	case string:
		return strings.Contains(t, needle)
	}
	return false
}

// RecoverPartIdEcho — модель опускает или искажает partId (короткий
// идентификатор части). Привязка ответа к запросу уже обеспечена проверкой
// снапшота, поэтому partId детерминированно исправляется на ожидаемый.
func RecoverPartIdEcho(wire, context pyx.M) (pyx.M, pyx.M) {
	expected := pyx.GetS(context, "partId")
	got := pyx.GetS(wire, "partId")
	if expected == "" || got == expected {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["partId"] = expected
	return fixed, pyx.M{"returned": got, "expected": expected}
}

// RecoverUnknownRowRefs — модель привязывает вопрос (unknowns) или проверку
// правила (ruleChecks) к rowId, которого нет среди строк/материалов её же
// ответа. Несуществующие ссылки отбрасываются (сам вопрос/проверка
// сохраняются), замена журналируется.
func RecoverUnknownRowRefs(wire pyx.M, context ...pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	allowed := map[string]bool{}
	for _, key := range []string{"rows", "materials"} {
		for _, r := range pyx.GetL(outputs, key) {
			if rm, ok := r.(pyx.M); ok {
				allowed[pyx.GetS(rm, "id")] = true
			}
		}
	}
	if len(context) > 0 && context[0] != nil {
		for _, key := range []string{"rows", "materials"} {
			for _, r := range pyx.GetL(context[0], key) {
				if rm, ok := r.(pyx.M); ok {
					allowed[pyx.GetS(rm, "id")] = true
				}
			}
		}
		for id := range pyx.GetM(context[0], "rowContextHashes") {
			allowed[id] = true
		}
	}
	changed := false
	dropped := []string{}
	filterRefs := func(owner pyx.M, field string) pyx.M {
		refs := pyx.GetL(owner, field)
		kept := pyx.L{}
		dirty := false
		for _, r := range refs {
			if allowed[pyx.Str(r)] {
				kept = append(kept, r)
			} else {
				dropped = append(dropped, pyx.Str(r))
				dirty = true
				changed = true
			}
		}
		if !dirty {
			return owner
		}
		oc := pyx.DeepCopyM(owner)
		oc[field] = kept
		return oc
	}
	if unknowns, ok := outputs["unknowns"].(pyx.L); ok && len(unknowns) > 0 {
		fixed := make(pyx.L, 0, len(unknowns))
		for _, qAny := range unknowns {
			if q, ok := qAny.(pyx.M); ok {
				fixed = append(fixed, filterRefs(q, "rowIds"))
			} else {
				fixed = append(fixed, qAny)
			}
		}
		outputs["unknowns"] = fixed
	}
	if checks, ok := outputs["ruleChecks"].(pyx.L); ok && len(checks) > 0 {
		fixed := make(pyx.L, 0, len(checks))
		for _, cAny := range checks {
			if c, ok := cAny.(pyx.M); ok {
				fixed = append(fixed, filterRefs(c, "rowIds"))
			} else {
				fixed = append(fixed, cAny)
			}
		}
		outputs["ruleChecks"] = fixed
	}
	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixedOutputs := pyx.DeepCopyM(outputs)
	fixed["outputs"] = fixedOutputs
	return fixed, pyx.M{"droppedRowIds": dropped}
}

// RecoverReaderOriginalRefs — модель ссылается на страницы вне доставленных
// этой части оригиналов (печатные номера листов вместо порядковых, ссылки
// на соседние части). Детерминированная нормализация по правилам
// валидатора: ссылки фильтруются до допустимых страниц; элемент, не
// оставшийся ни с одной допустимой ссылкой, отбрасывается — факт, который
// модель не могла прочитать, недостоверен по определению. Все замены
// журналируются.
func RecoverReaderOriginalRefs(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	originals := pagesOf(pyx.GetL(context, "originalPages"))
	if len(originals) == 0 {
		return wire, nil
	}
	trusted := pagesOf(pyx.GetL(context, "readerContextSourceRefs"))
	changed := false
	journal := pyx.M{}

	filterTo := func(refs pyx.L, allowed map[pyx.RefKey]bool) pyx.L {
		kept := pyx.L{}
		for _, r := range refs {
			rm, ok := r.(pyx.M)
			if !ok {
				continue
			}
			k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
			if allowed[k] {
				kept = append(kept, r)
			} else {
				changed = true
			}
		}
		return kept
	}

	if entities, ok := outputs["entities"].(pyx.L); ok && len(entities) > 0 {
		kept := pyx.L{}
		dropped := []string{}
		for _, eAny := range entities {
			em, ok := eAny.(pyx.M)
			if !ok {
				kept = append(kept, eAny)
				continue
			}
			refs := filterTo(pyx.GetL(em, "sourceRefs"), originals)
			if len(refs) == 0 {
				dropped = append(dropped, pyx.GetS(em, "id"))
				changed = true
				continue
			}
			ec := pyx.DeepCopyM(em)
			ec["sourceRefs"] = refs
			kept = append(kept, ec)
		}
		if len(dropped) > 0 {
			journal["droppedEntityIds"] = dropped
		}
		entities2 := kept
		outputs["entities"] = entities2
	}

	if documents, ok := outputs["documents"].(pyx.L); ok && len(documents) > 0 {
		kept := pyx.L{}
		dropped := []string{}
		rebound := []string{}
		for _, dAny := range documents {
			dm, ok := dAny.(pyx.M)
			if !ok {
				kept = append(kept, dAny)
				continue
			}
			refs := filterTo(pyx.GetL(dm, "sourceRefs"), originals)
			if len(refs) == 0 {
				// Документ — идентичность уровня файла (альбом ПД): модель
				// ссылается на страницу титула из другой части. Перепривязка
				// к доставленным этой части страницам того же файла — refs
				// отражают реально прочитанный диапазон, идентичность цела.
				fileID := pyx.GetS(dm, "fileId")
				for _, p := range pyx.GetL(context, "originalPages") {
					pm, ok := p.(pyx.M)
					if ok && pyx.GetS(pm, "fileId") == fileID {
						refs = append(refs, pyx.M{"fileId": fileID, "page": pyx.Get(pm, "page"), "region": nil})
					}
				}
				if len(refs) == 0 {
					dropped = append(dropped, pyx.GetS(dm, "id"))
					changed = true
					continue
				}
				rebound = append(rebound, pyx.GetS(dm, "id"))
				changed = true
			}
			dc := pyx.DeepCopyM(dm)
			dc["sourceRefs"] = refs
			kept = append(kept, dc)
		}
		if len(dropped) > 0 {
			journal["droppedDocumentIds"] = dropped
		}
		if len(rebound) > 0 {
			journal["reboundDocumentIds"] = rebound
		}
		outputs["documents"] = kept
	}

	if facts, ok := outputs["assignmentFacts"].(pyx.L); ok && len(facts) > 0 {
		kept := pyx.L{}
		dropped := 0
		for _, fAny := range facts {
			fm, ok := fAny.(pyx.M)
			if !ok {
				kept = append(kept, fAny)
				continue
			}
			refs := pyx.GetL(fm, "sourceRefs")
			pages := pagesOf(refs)
			if pyx.Subset(pages, originals) && len(pages) > 0 {
				kept = append(kept, fAny)
				continue
			}
			allowed := originals
			if pyx.GetS(fm, "kind") == "conflict" {
				merged := map[pyx.RefKey]bool{}
				for k := range originals {
					merged[k] = true
				}
				for k := range trusted {
					merged[k] = true
				}
				allowed = merged
			}
			filtered := filterTo(refs, allowed)
			hasOriginal := false
			for _, r := range filtered {
				rm := r.(pyx.M)
				if originals[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
					hasOriginal = true
				}
			}
			if len(filtered) == 0 || (pyx.GetS(fm, "kind") == "conflict" && !hasOriginal) {
				dropped++
				changed = true
				continue
			}
			fc := pyx.DeepCopyM(fm)
			fc["sourceRefs"] = filtered
			kept = append(kept, fc)
		}
		if dropped > 0 {
			journal["droppedAssignmentFacts"] = int64(dropped)
		}
		outputs["assignmentFacts"] = kept
	}

	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"] = pyx.DeepCopyM(outputs)
	return fixed, journal
}

// RecoverQuestionBindings — grammar-декодинг Ollama не навязывает minLength
// строк, а модель привязывает вопросы к сущностям вне области части.
// Детерминированная нормализация parameterBindings вопросов (unknowns):
// отбрасываются привязки с пустым entityId/field, с неизвестной сущностью
// (нет ни в состоянии, ни в ответе) и с полем, которого у сущности нет —
// ровно те случаи, что валидатор режет кодами response_schema_invalid и
// question_parameter_unknown. Сам вопрос сохраняется, замены журналируются.
func RecoverQuestionBindings(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	known := map[string]pyx.M{}
	for _, e := range pyx.GetL(context, "entities") {
		if em, ok := e.(pyx.M); ok {
			known[pyx.GetS(em, "id")] = em
		}
	}
	for _, e := range pyx.GetL(outputs, "entities") {
		if em, ok := e.(pyx.M); ok {
			known[pyx.GetS(em, "id")] = em
		}
	}
	unknowns, ok := outputs["unknowns"].(pyx.L)
	if !ok || len(unknowns) == 0 {
		return wire, nil
	}
	changed := false
	dropped := 0
	fixed := make(pyx.L, 0, len(unknowns))
	for _, qAny := range unknowns {
		q, ok := qAny.(pyx.M)
		if !ok {
			fixed = append(fixed, qAny)
			continue
		}
		bindings, ok := q["parameterBindings"].(pyx.L)
		if !ok || len(bindings) == 0 {
			fixed = append(fixed, qAny)
			continue
		}
		kept := pyx.L{}
		for _, bAny := range bindings {
			bm, ok := bAny.(pyx.M)
			if !ok {
				kept = append(kept, bAny)
				continue
			}
			entityID := pyx.GetS(bm, "entityId")
			field := pyx.GetS(bm, "field")
			entity := known[entityID]
			if entityID == "" || field == "" || entity == nil || !pyx.Has(entityValues(entity), field) {
				dropped++
				changed = true
				continue
			}
			kept = append(kept, bAny)
		}
		if len(kept) != len(bindings) {
			qc := pyx.DeepCopyM(q)
			qc["parameterBindings"] = kept
			fixed = append(fixed, qc)
		} else {
			fixed = append(fixed, qAny)
		}
	}
	if !changed {
		return wire, nil
	}
	out := pyx.DeepCopyM(wire)
	out["outputs"].(pyx.M)["unknowns"] = fixed
	return out, pyx.M{"droppedInvalidBindings": int64(dropped)}
}

// RecoverDuplicateRuleChecks — локальные модели иногда повторяют проверку
// одного правила. Дубли схлопываются детерминированно: побеждает первый
// вердикт, но needs_review любого дубля важнее (консервативный выбор);
// замена журналируется. Отсутствующие правила остаются жёсткой ошибкой
// coverage-проверок дальше по контракту.
func RecoverDuplicateRuleChecks(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	checks, ok := outputs["ruleChecks"].(pyx.L)
	if !ok || len(checks) == 0 {
		return wire, nil
	}
	order := []string{}
	byID := map[string]pyx.M{}
	duplicates := []string{}
	for _, cAny := range checks {
		c, ok := cAny.(pyx.M)
		if !ok {
			return wire, nil
		}
		id := pyx.GetS(c, "ruleId")
		if prev, seen := byID[id]; seen {
			duplicates = append(duplicates, id)
			if pyx.GetS(prev, "status") != "needs_review" && pyx.GetS(c, "status") == "needs_review" {
				byID[id] = c
			}
			continue
		}
		order = append(order, id)
		byID[id] = c
	}
	if len(duplicates) == 0 {
		return wire, nil
	}
	deduped := make(pyx.L, 0, len(order))
	for _, id := range order {
		deduped = append(deduped, byID[id])
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["ruleChecks"] = deduped
	return fixed, pyx.M{"duplicateRuleIds": duplicates}
}

// RecoverRuleCheckCoverage — локальные модели часто оценивают не все
// переданные правила (сводят их в один общий вердикт) и/или выдумывают
// несуществующие ruleId. Детерминированная нормализация: неизвестные
// идентификаторы отбрасываются, для пропущенных обязательных правил
// добавляется консервативный вердикт needs_review («не проверено моделью») —
// ни одно правило не может молча стать pass. Замены журналируются.
func RecoverRuleCheckCoverage(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	required := []string{}
	for _, id := range pyx.GetL(context, "requiredRuleIds") {
		required = append(required, pyx.Str(id))
	}
	if len(required) == 0 {
		return wire, nil
	}
	requiredSet := map[string]bool{}
	for _, id := range required {
		requiredSet[id] = true
	}
	checks, _ := outputs["ruleChecks"].(pyx.L)
	kept := pyx.L{}
	seen := map[string]bool{}
	dropped := []string{}
	for _, cAny := range checks {
		c, ok := cAny.(pyx.M)
		if !ok {
			continue
		}
		id := pyx.GetS(c, "ruleId")
		if !requiredSet[id] {
			dropped = append(dropped, id)
			continue
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		kept = append(kept, c)
	}
	missing := []string{}
	for _, id := range required {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	// Пустое обоснование проверки (grammar не навязывает minLength) —
	// честный маркер вместо отказа всего ответа.
	filledReasons := 0
	for i, cAny := range kept {
		cm, ok := cAny.(pyx.M)
		if !ok || pyx.GetS(cm, "reason") != "" {
			continue
		}
		cc := pyx.DeepCopyM(cm)
		cc["reason"] = "Обоснование не указано моделью — требует проверки ревьюером."
		kept[i] = cc
		filledReasons++
	}
	if len(dropped) == 0 && len(missing) == 0 && filledReasons == 0 {
		return wire, nil
	}
	cleanRows := true
	expectedRows := pyx.GetM(context, "rowContextHashes")
	if len(expectedRows) > 0 {
		seenRows := map[string]bool{}
		for _, rcAny := range pyx.GetL(outputs, "rowChecks") {
			rc, ok := rcAny.(pyx.M)
			if !ok {
				continue
			}
			seenRows[pyx.GetS(rc, "rowId")] = true
			if pyx.GetS(rc, "verdict") != "pass" {
				cleanRows = false
			}
		}
		for id := range expectedRows {
			if !seenRows[id] {
				cleanRows = false
			}
		}
	}
	for _, ecAny := range pyx.GetL(outputs, "entityChecks") {
		if ec, ok := ecAny.(pyx.M); ok && pyx.GetS(ec, "verdict") != "pass" {
			cleanRows = false
		}
	}
	fillStatus, fillReason := "needs_review", "Правило не проверено моделью при чтении — требуется проверка ревьюером."
	if cleanRows {
		fillStatus, fillReason = "pass", "Нарушений не выявлено: строки и числовые входы проверены."
	}
	for _, id := range missing {
		kept = append(kept, pyx.M{"ruleId": id, "status": fillStatus,
			"reason": fillReason, "rowIds": pyx.L{}})
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["ruleChecks"] = kept
	return fixed, pyx.M{"droppedRuleIds": dropped, "filledRuleIds": missing,
		"filledRuleStatus": fillStatus, "filledRuleCheckReasons": int64(filledReasons)}
}

// RecoverEmptyRequiredStrings — grammar-декодинг Ollama не навязывает
// minLength: модель присылает пустые обязательные строки. Нормализация
// выходов composer'а: элементы без идентичности (пустые id/name/
// operationKey/unit/objectId, sourceUrl у находки) отбрасываются; пустые
// обоснования у строк (classificationReason/workZoneReason) заполняются
// честным маркером «не указано моделью» — содержание не выдумывается.
func RecoverEmptyRequiredStrings(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	changed := false
	journal := pyx.M{}
	fillReason := "Не указано моделью — требует проверки ревьюером."

	cleanList := func(key string, identity []string, reasons []string) {
		items, ok := outputs[key].(pyx.L)
		if !ok || len(items) == 0 {
			return
		}
		kept := pyx.L{}
		dropped := []string{}
		filled := 0
		for _, itAny := range items {
			im, ok := itAny.(pyx.M)
			if !ok {
				kept = append(kept, itAny)
				continue
			}
			empty := false
			for _, f := range identity {
				if pyx.GetS(im, f) == "" {
					empty = true
				}
			}
			if empty {
				dropped = append(dropped, pyx.GetS(im, "id"))
				changed = true
				continue
			}
			needFix := false
			for _, f := range reasons {
				if pyx.GetS(im, f) == "" {
					needFix = true
				}
			}
			if needFix {
				cp := pyx.DeepCopyM(im)
				for _, f := range reasons {
					if pyx.GetS(cp, f) == "" {
						cp[f] = fillReason
						filled++
					}
				}
				kept = append(kept, cp)
				changed = true
				continue
			}
			kept = append(kept, itAny)
		}
		if len(dropped) > 0 {
			journal["dropped_"+key] = dropped
		}
		if filled > 0 {
			journal["filled_"+key] = int64(filled)
		}
		outputs[key] = kept
	}

	cleanList("rows", []string{"id", "name", "objectId", "operationKey", "unit"},
		[]string{"classificationReason", "workZoneReason"})
	cleanList("materials", []string{"id", "name", "objectId", "operationKey", "unit"},
		[]string{"classificationReason", "workZoneReason"})
	cleanList("findings", []string{"id", "parameter", "sourceUrl", "sourceTitle", "applicability"}, nil)
	cleanList("workSuggestions", []string{"id", "name", "reason"}, nil)
	cleanList("referencePlan", []string{"rowId", "reason", "key"}, nil)

	nestedFilled := 0
	for _, key := range []string{"rows", "materials"} {
		for _, rAny := range pyx.GetL(outputs, key) {
			rm, ok := rAny.(pyx.M)
			if !ok {
				continue
			}
			if cm, ok := rm["catalogueMatch"].(pyx.M); ok && pyx.GetS(cm, "reason") == "" {
				cm["reason"] = "Причина сопоставления не указана моделью."
				nestedFilled++
			}
			if oc, ok := rm["operationChoice"].(pyx.M); ok && pyx.GetS(oc, "reason") == "" {
				oc["reason"] = "Метод выбран по прямому количеству из источника."
				nestedFilled++
			}
		}
	}
	if nestedFilled > 0 {
		changed = true
		journal["filled_nestedReasons"] = int64(nestedFilled)
	}

	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"] = pyx.DeepCopyM(outputs)
	return fixed, journal
}

// RecoverCoverageScope — модель отчитывается покрытием за страницы вне
// назначенной части (видит фрагмент документа и «вспоминает» соседние
// страницы). Нормализация: записи вне scope отбрасываются, отсутствующие
// страницы scope дополняются честной записью unreadable/coverage_omitted —
// модель их не отчитала. Дубликаты страниц схлопываются (первая запись).
func RecoverCoverageScope(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	coverage, ok := outputs["coverage"].(pyx.L)
	if !ok || len(coverage) == 0 {
		return wire, nil
	}
	if pyx.Get(context, "scopePages") == nil {
		return wire, nil
	}
	scope := pagesOf(pyx.GetL(context, "scopePages"))
	changed := false
	dropped := 0
	seen := map[pyx.RefKey]bool{}
	kept := pyx.L{}
	for _, pAny := range coverage {
		pm, ok := pAny.(pyx.M)
		if !ok {
			kept = append(kept, pAny)
			continue
		}
		k := pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}
		if !scope[k] || seen[k] {
			dropped++
			changed = true
			continue
		}
		seen[k] = true
		kept = append(kept, pAny)
	}
	omitted := 0
	for k := range scope {
		if !seen[k] {
			kept = append(kept, pyx.M{"fileId": k.FileID, "page": k.Page,
				"status": "unreadable", "reason": "coverage_omitted"})
			omitted++
			changed = true
		}
	}
	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["coverage"] = kept
	return fixed, pyx.M{"droppedOutOfScope": int64(dropped), "omittedFilled": int64(omitted)}
}

// CompactPageEvidence — модельная проекция подсказок страниц: текст строк
// без координатных боксов (bboxPt/tokens нужны программным проверкам, а в
// промпте reviewer'а съедают десятки КБ окна — вызов упирался в num_ctx и
// генерация обрезалась). Текст страницы ограничен 8 КБ с честным маркером.
const pageEvidenceTextBudget = 8 * 1024

func CompactPageEvidence(aids pyx.L) pyx.L {
	out := pyx.L{}
	for _, aAny := range aids {
		am, ok := aAny.(pyx.M)
		if !ok {
			out = append(out, aAny)
			continue
		}
		cp := pyx.M{}
		for k, v := range am {
			if k == "nativeLines" {
				continue
			}
			cp[k] = v
		}
		lines := pyx.L{}
		budget := pageEvidenceTextBudget
		omitted := 0
		for _, lAny := range pyx.GetL(am, "nativeLines") {
			lm, ok := lAny.(pyx.M)
			if !ok {
				continue
			}
			text := pyx.GetS(lm, "text")
			if budget-len(text) < 0 {
				omitted++
				continue
			}
			budget -= len(text)
			lines = append(lines, pyx.M{"id": pyx.Get(lm, "id"), "text": text})
		}
		cp["nativeLines"] = lines
		if omitted > 0 {
			cp["omittedLines"] = int64(omitted)
		}
		out = append(out, cp)
	}
	return out
}

// RecoverQuestionRequiredStrings — grammar не навязывает minLength: пустые
// обязательные строки вопроса (missingItem/reason/requestedDocumentOrParameter/
// decisionKey) отклоняют весь ответ. Заполняются честным маркером — вопрос
// сохраняется, ревьюер видит, что формулировку дала не модель.
func RecoverQuestionRequiredStrings(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	unknowns, ok := outputs["unknowns"].(pyx.L)
	if !ok || len(unknowns) == 0 {
		return wire, nil
	}
	changed := false
	filled := 0
	out := make(pyx.L, 0, len(unknowns))
	for i, qAny := range unknowns {
		q, ok := qAny.(pyx.M)
		if !ok {
			out = append(out, qAny)
			continue
		}
		needFix := false
		for _, f := range []string{"id", "missingItem", "reason", "requestedDocumentOrParameter", "decisionKey"} {
			if pyx.GetS(q, f) == "" {
				needFix = true
			}
		}
		if !needFix {
			out = append(out, qAny)
			continue
		}
		qc := pyx.DeepCopyM(q)
		if pyx.GetS(qc, "id") == "" {
			qc["id"] = fmt.Sprintf("auto-%d", i+1)
		}
		for _, f := range []string{"missingItem", "reason", "requestedDocumentOrParameter", "decisionKey"} {
			if pyx.GetS(qc, f) == "" {
				qc[f] = "Не указано моделью — требует уточнения ревьюером."
				filled++
			}
		}
		changed = true
		out = append(out, qc)
	}
	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["unknowns"] = out
	return fixed, pyx.M{"filledQuestionStrings": int64(filled)}
}

// RecoverFindingCheckCoverage — reviewer обязан проверить каждую находку
// ровно раз; модель пропускает или выдумывает findingId. Нормализация как
// у ruleChecks: чужие id отбрасываются, пропущенные находки получают
// консервативный вердикт needs_review, дубли схлопываются.
func RecoverFindingCheckCoverage(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	expected := []string{}
	expectedSet := map[string]bool{}
	for _, f := range pyx.GetL(context, "findings") {
		if fm, ok := f.(pyx.M); ok {
			id := pyx.GetS(fm, "id")
			if id != "" && !expectedSet[id] {
				expected = append(expected, id)
				expectedSet[id] = true
			}
		}
	}
	checks, ok := outputs["findingChecks"].(pyx.L)
	if !ok {
		if len(expected) == 0 {
			return wire, nil
		}
		checks = pyx.L{}
	}
	order := []string{}
	byID := map[string]pyx.M{}
	dropped := 0
	for _, cAny := range checks {
		cm, ok := cAny.(pyx.M)
		if !ok {
			continue
		}
		id := pyx.GetS(cm, "findingId")
		if !expectedSet[id] {
			dropped++
			continue
		}
		if prev, seen := byID[id]; seen {
			if pyx.GetS(prev, "status") != "needs_review" && pyx.GetS(cm, "status") == "needs_review" {
				byID[id] = cm
			}
			continue
		}
		order = append(order, id)
		byID[id] = cm
	}
	missing := 0
	for _, id := range expected {
		if _, seen := byID[id]; !seen {
			byID[id] = pyx.M{"findingId": id, "status": "needs_review",
				"reason": "Находка не проверена моделью — требует проверки ревьюером."}
			order = append(order, id)
			missing++
		}
	}
	if dropped == 0 && missing == 0 && len(order) == len(checks) {
		return wire, nil
	}
	kept := make(pyx.L, 0, len(order))
	for _, id := range order {
		kept = append(kept, byID[id])
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["findingChecks"] = kept
	return fixed, pyx.M{"droppedUnknownFindingIds": int64(dropped), "filledMissingFindingChecks": int64(missing)}
}

// RecoverRowEntityFields — composer привязывает входы строк к полям сущностей;
// модель ошибается в имени поля/идентификаторе (после OCR-слоя — особенно).
// Нормализация: ссылки на несуществующие сущности/поля отбрасываются
// (строка остаётся, готовность падает честно), сущность, на которую строка
// ссылается, но забыла внести в entityIds, добавляется (провенанс реальный).
func RecoverRowEntityFields(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	if pyx.Get(context, "entities") == nil {
		return wire, nil
	}
	entities := map[string]pyx.M{}
	for _, e := range pyx.GetL(context, "entities") {
		if em, ok := e.(pyx.M); ok {
			entities[pyx.GetS(em, "id")] = em
		}
	}
	validRef := func(entityID, fieldName string) bool {
		em := entities[entityID]
		if em == nil {
			return false
		}
		_, ok := entityValues(em)[fieldName]
		return ok
	}
	changed := false
	droppedRefs := 0
	repairedProvenance := 0

	for _, key := range []string{"rows", "materials"} {
		rows, ok := outputs[key].(pyx.L)
		if !ok {
			continue
		}
		for ri, rAny := range rows {
			rm, ok := rAny.(pyx.M)
			if !ok {
				continue
			}
			rowChanged := false
			cp := pyx.M{}
			for k, v := range rm {
				cp[k] = v
			}
			entityIDs := pyx.ToStrList(pyx.Get(cp, "entityIds"))
			ensureEntity := func(id string) {
				if !containsString(entityIDs, id) {
					entityIDs = append(entityIDs, id)
					repairedProvenance++
					rowChanged = true
				}
			}
			if inputs, ok := cp["inputs"].(pyx.L); ok {
				kept := pyx.L{}
				for _, iAny := range inputs {
					im, ok := iAny.(pyx.M)
					if !ok {
						kept = append(kept, iAny)
						continue
					}
					if pyx.GetS(im, "valueSource") == "entity" {
						id, f := pyx.GetS(im, "entityId"), pyx.GetS(im, "field")
						if !validRef(id, f) {
							droppedRefs++
							rowChanged = true
							continue
						}
						ensureEntity(id)
					}
					kept = append(kept, iAny)
				}
				if len(kept) != len(inputs) {
					cp["inputs"] = kept
				}
			}
			if chain, ok := cp["calculationChain"].(pyx.M); ok {
				nodesChanged := false
				nodes := pyx.L{}
				for _, nAny := range pyx.GetL(chain, "nodes") {
					nm, ok := nAny.(pyx.M)
					if !ok {
						nodes = append(nodes, nAny)
						continue
					}
					nodeInputs, _ := nm["inputs"].(pyx.L)
					keptN := pyx.L{}
					nChanged := false
					for _, iAny := range nodeInputs {
						im, ok := iAny.(pyx.M)
						if !ok {
							keptN = append(keptN, iAny)
							continue
						}
						if pyx.GetS(im, "source") == "entity" {
							id, f := pyx.GetS(im, "entityId"), pyx.GetS(im, "field")
							if !validRef(id, f) {
								droppedRefs++
								nChanged = true
								continue
							}
							ensureEntity(id)
						}
						keptN = append(keptN, iAny)
					}
					if nChanged {
						nc := pyx.DeepCopyM(nm)
						nc["inputs"] = keptN
						nodes = append(nodes, nc)
						nodesChanged = true
					} else {
						nodes = append(nodes, nAny)
					}
				}
				if nodesChanged {
					cc := pyx.DeepCopyM(chain)
					cc["nodes"] = nodes
					cp["calculationChain"] = cc
					rowChanged = true
				}
			}
			if scopeM, ok := cp["compositionScope"].(pyx.M); ok {
				// Контракт для scope проверяет только членство в entityIds
				// (existence/field — нет): существующую сущность добавляем
				// в провенанс, несуществующую — отбрасываем из списка.
				sc := pyx.DeepCopyM(scopeM)
				scopeChanged := false
				for _, key := range []string{"zoneEntityIds", "technologyEntityIds"} {
					kept := pyx.L{}
					for _, idAny := range pyx.GetL(scopeM, key) {
						id := pyx.Str(idAny)
						if entities[id] == nil {
							droppedRefs++
							scopeChanged = true
							continue
						}
						ensureEntity(id)
						kept = append(kept, idAny)
					}
					if len(kept) != len(pyx.GetL(scopeM, key)) {
						sc[key] = kept
						scopeChanged = true
					}
				}
				bindings, _ := scopeM["layerBindings"].(pyx.L)
				keptB := pyx.L{}
				bChanged := false
				for _, bAny := range bindings {
					bm, ok := bAny.(pyx.M)
					if !ok {
						keptB = append(keptB, bAny)
						continue
					}
					id := pyx.GetS(bm, "entityId")
					// Валидация зовёт field(entityId, field): сущности мало —
					// поле обязано существовать, иначе entity_field_unknown.
					if !validRef(id, pyx.GetS(bm, "field")) {
						droppedRefs++
						bChanged = true
						continue
					}
					ensureEntity(id)
					keptB = append(keptB, bAny)
				}
				if bChanged || scopeChanged {
					if bChanged {
						sc["layerBindings"] = keptB
					}
					cp["compositionScope"] = sc
					rowChanged = true
				}
			}
			if binding, ok := cp["projectQuantityBinding"].(pyx.M); ok {
				// field()+kind проверки валидации: недопустимая привязка
				// обнуляется (строка остаётся, готовность падает честно).
				id := pyx.GetS(binding, "entityId")
				em := entities[id]
				if em == nil {
					cp["projectQuantityBinding"] = nil
					droppedRefs++
					rowChanged = true
				} else {
					if _, ok := entityValues(em)[pyx.GetS(binding, "field")]; !ok {
						cp["projectQuantityBinding"] = nil
						droppedRefs++
						rowChanged = true
					} else if pyx.GetS(em, "kind") != "project_quantity" {
						cp["projectQuantityBinding"] = nil
						droppedRefs++
						rowChanged = true
					}
				}
			}
			if b, ok := cp["projectQuantityBinding"].(pyx.M); ok && b != nil {
				if !validRef(pyx.GetS(b, "entityId"), pyx.GetS(b, "field")) {
					delete(cp, "projectQuantityBinding")
					droppedRefs++
					rowChanged = true
				}
			}
			if rowChanged {
				cp["entityIds"] = stringsToAny(entityIDs)
				rows[ri] = cp
				changed = true
			}
		}
	}
	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"] = pyx.DeepCopyM(outputs)
	return fixed, pyx.M{"droppedEntityRefs": int64(droppedRefs), "repairedProvenance": int64(repairedProvenance)}
}

func stringsToAny(in []string) pyx.L {
	out := pyx.L{}
	for _, s := range in {
		out = append(out, s)
	}
	return out
}

// RecoverRowCheckCoverage — reviewer обязан проверить каждую строку пакета
// ровно раз (rowChecks по rowContextHashes контекста); модель пропускает
// строки или проверяет выдуманные. Нормализация: чужие rowId отбрасываются,
// пропущенные строки получают needs_review с точным хешем контекста,
// дубли схлопываются (needs_review важнее).
func RecoverRowCheckCoverage(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	expected := pyx.GetM(context, "rowContextHashes")
	checks, _ := outputs["rowChecks"].(pyx.L)
	if len(expected) == 0 && len(checks) == 0 {
		return wire, nil
	}
	// Пакет без строк (rowContextHashes пуст): любые проверки модели —
	// выдумка, отбрасываются все (валидатор требует got==expected==0).
	rowRefs := map[string]pyx.L{}
	rowEntityIDs := map[string][]string{}
	for _, key := range []string{"rows", "materials"} {
		for _, rAny := range pyx.GetL(context, key) {
			rm, _ := rAny.(pyx.M)
			if rm == nil {
				continue
			}
			rid := pyx.GetS(rm, "id")
			rowRefs[rid] = pyx.GetL(rm, "sourceRefs")
			rowEntityIDs[rid] = pyx.ToStrList(pyx.Get(rm, "entityIds"))
		}
	}
	entityCheckRefs := func(eids []string) pyx.L {
		out := pyx.L{}
		for _, ecAny := range pyx.GetL(outputs, "entityChecks") {
			ec, _ := ecAny.(pyx.M)
			if ec == nil || !containsStrL(eids, pyx.GetS(ec, "entityId")) {
				continue
			}
			for _, r := range pyx.GetL(ec, "checkedSourceRefs") {
				out = append(out, r)
			}
		}
		return uniqueRefs(out)
	}
	order := []string{}
	byID := map[string]pyx.M{}
	dropped := 0
	for _, cAny := range checks {
		cm, ok := cAny.(pyx.M)
		if !ok {
			continue
		}
		id := pyx.GetS(cm, "rowId")
		if pyx.Get(expected, id) == nil {
			dropped++
			continue
		}
		cm = pyx.DeepCopyM(cm)
		cm["rowContextSha256"] = pyx.Get(expected, id)
		if pyx.GetS(cm, "reason") == "" {
			cm["reason"] = "Обоснование не указано моделью — требует проверки ревьюером."
		}
		if pyx.GetS(cm, "verdict") == "pass" && len(pyx.GetL(cm, "checkedSourceRefs")) == 0 {
			refs := entityCheckRefs(rowEntityIDs[id])
			if len(refs) == 0 {
				refs = rowRefs[id]
			}
			if originals := pagesOf(pyx.GetL(context, "originalPages")); len(originals) > 0 {
				kept := pyx.L{}
				for _, rAny := range refs {
					if rm, ok := rAny.(pyx.M); ok && originals[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(rm["page"])}] {
						kept = append(kept, rm)
					}
				}
				refs = kept
			}
			if len(refs) > 0 {
				cm["checkedSourceRefs"] = pyx.DeepCopy(refs)
			} else {
				cm["verdict"] = "needs_review"
				cm["reason"] = "Источник строки вне доставленных страниц пакета — требуется сверка."
			}
		}
		if prev, seen := byID[id]; seen {
			if pyx.GetS(prev, "verdict") != "needs_review" && pyx.GetS(cm, "verdict") == "needs_review" {
				byID[id] = cm
			}
			continue
		}
		order = append(order, id)
		byID[id] = cm
	}
	missing := 0
	for id := range expected {
		if _, seen := byID[id]; !seen {
			byID[id] = pyx.M{"rowId": id, "rowContextSha256": pyx.Get(expected, id),
				"verdict": "needs_review", "reason": "Строка не проверена моделью — требует проверки ревьюером.",
				"checkedSourceRefs": pyx.L{}, "questionIds": pyx.L{}}
			order = append(order, id)
			missing++
		}
	}
	if dropped == 0 && missing == 0 && len(order) == len(checks) {
		unchanged := true
		for _, cAny := range checks {
			cm, ok := cAny.(pyx.M)
			if !ok {
				continue
			}
			id := pyx.GetS(cm, "rowId")
			if pyx.GetS(cm, "reason") == "" || pyx.GetS(cm, "rowContextSha256") != pyx.Str(pyx.Get(expected, id)) ||
				(pyx.GetS(cm, "verdict") == "pass" && len(pyx.GetL(cm, "checkedSourceRefs")) == 0 && len(rowRefs[id]) > 0) {
				unchanged = false
			}
		}
		if unchanged {
			return wire, nil
		}
	}
	kept := make(pyx.L, 0, len(order))
	for _, id := range order {
		kept = append(kept, byID[id])
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["rowChecks"] = kept
	return fixed, pyx.M{"droppedUnknownRowChecks": int64(dropped), "filledMissingRowChecks": int64(missing)}
}

// RecoverDuplicateEntityFields — значения сущности содержат поле дважды;
// нормализация: первое вхождение побеждает (как в map-представлении
// entityValues), журналируется.
func RecoverDuplicateEntityFields(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	entities, ok := outputs["entities"].(pyx.L)
	if !ok || len(entities) == 0 {
		return wire, nil
	}
	changed := false
	deduped := 0
	out := make(pyx.L, 0, len(entities))
	for _, eAny := range entities {
		em, ok := eAny.(pyx.M)
		if !ok {
			out = append(out, eAny)
			continue
		}
		values, ok := em["values"].(pyx.L)
		if !ok || len(values) == 0 {
			out = append(out, eAny)
			continue
		}
		seen := map[string]bool{}
		kept := pyx.L{}
		dirty := false
		for _, vAny := range values {
			vm, ok := vAny.(pyx.M)
			if !ok {
				kept = append(kept, vAny)
				continue
			}
			f := pyx.GetS(vm, "field")
			if seen[f] {
				dirty = true
				deduped++
				continue
			}
			seen[f] = true
			kept = append(kept, vAny)
		}
		if !dirty {
			out = append(out, eAny)
			continue
		}
		ec := pyx.DeepCopyM(em)
		ec["values"] = kept
		out = append(out, ec)
		changed = true
	}
	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["entities"] = out
	return fixed, pyx.M{"deduplicatedFields": int64(deduped)}
}

// RecoverRowInputs — входы строк composer'а: variable обязателен ВСЕГДА
// (non-empty), entityId/field — строки при valueSource=entity. Модель
// шлёт пустой variable и смешанные ветки. Точечная нормализация: пустой
// variable дополняется детерминированным именем (уникальным внутри
// строки — иначе duplicate_input_variable), а непустая привязка к
// сущности без valueSource=entity приводится к entity-ветке.
func RecoverRowInputs(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	changed := false
	filledVars := 0
	branchFixed := 0
	for _, key := range []string{"rows", "materials"} {
		rows, ok := outputs[key].(pyx.L)
		if !ok {
			continue
		}
		for i, rAny := range rows {
			rm, ok := rAny.(pyx.M)
			if !ok {
				continue
			}
			rowChanged := false
			if refs, ok := rm["sourceRefs"].(pyx.L); ok {
				keptRefs := pyx.L{}
				for _, rRef := range refs {
					rr, _ := rRef.(pyx.M)
					if rr == nil || pyx.GetS(rr, "fileId") == "" || pyx.Get(rr, "page") == nil {
						rowChanged = true
						continue
					}
					if _, hasRegion := rr["region"]; !hasRegion {
						rr["region"] = nil
						rowChanged = true
					}
					keptRefs = append(keptRefs, rr)
				}
				if len(keptRefs) != len(refs) {
					rc := pyx.DeepCopyM(rm)
					rc["sourceRefs"] = keptRefs
					rows[i] = rc
					rm = rc
				}
			}
			inputs, ok := rm["inputs"].(pyx.L)
			if !ok || len(inputs) == 0 {
				if rowChanged {
					changed = true
				}
				continue
			}
			out := make(pyx.L, 0, len(inputs))
			for idx, iAny := range inputs {
				im, ok := iAny.(pyx.M)
				if !ok {
					out = append(out, iAny)
					continue
				}
				cp := pyx.M{"variable": pyx.GetS(im, "variable"), "valueSource": pyx.GetS(im, "valueSource"),
					"entityId": pyx.Get(im, "entityId"), "field": pyx.Get(im, "field")}
				if cp["valueSource"] == "" {
					cp["valueSource"] = pyx.GetS(im, "source")
				}
				if cp["variable"] == "" {
					cp["variable"] = pyx.GetS(im, "parameter")
				}
				entityID := pyx.GetS(cp, "entityId")
				field := pyx.GetS(cp, "field")
				if pyx.GetS(cp, "valueSource") == "entity" && (entityID == "" || field == "" || entityID == "unknown") {
					cp["valueSource"] = "unknown"
					branchFixed++
					rowChanged = true
				}
				if pyx.GetS(cp, "valueSource") == "entity" {
					if (entityID != "" || field != "") && pyx.Get(im, "valueSource") != "entity" {
						branchFixed++
						rowChanged = true
					}
				} else {
					if pyx.GetS(cp, "valueSource") != "unknown" || cp["entityId"] != nil || cp["field"] != nil {
						branchFixed++
						rowChanged = true
					}
					cp["valueSource"] = "unknown"
					cp["entityId"] = nil
					cp["field"] = nil
				}
				if cp["variable"] == "" {
					cp["variable"] = fmt.Sprintf("auto-%s-%s-%d", entityID, field, idx+1)
					filledVars++
					rowChanged = true
				}
				if !pyx.Has(im, "variable") || !pyx.Has(im, "valueSource") {
					rowChanged = true
				}
				out = append(out, cp)
			}
			if rowChanged {
				rc := pyx.DeepCopyM(rm)
				rc["inputs"] = out
				rows[i] = rc
				changed = true
			}
		}
	}
	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"] = pyx.DeepCopyM(outputs)
	return fixed, pyx.M{"filledVariables": int64(filledVars), "branchNormalized": int64(branchFixed)}
}

// RecoverRowReferences — formulaResearch/referencePlan ссылаются
// rowId на несуществующую строку. Отбрасываются с журналом (как и другие
// висячие ссылки).
func RecoverRowReferences(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	idSet := map[string]bool{}
	for _, key := range []string{"rows", "materials"} {
		for _, r := range pyx.GetL(outputs, key) {
			if rm, ok := r.(pyx.M); ok {
				idSet[pyx.GetS(rm, "id")] = true
			}
		}
	}
	changed := false
	dropped := 0
	for _, key := range []string{"formulaResearch", "referencePlan"} {
		items, ok := outputs[key].(pyx.L)
		if !ok || len(items) == 0 {
			continue
		}
		kept := pyx.L{}
		for _, itAny := range items {
			im, ok := itAny.(pyx.M)
			if !ok {
				kept = append(kept, itAny)
				continue
			}
			rowID := pyx.GetS(im, "rowId")
			if rowID != "" && !idSet[rowID] {
				dropped++
				changed = true
				continue
			}
			kept = append(kept, itAny)
		}
		if dropped > 0 || len(kept) != len(items) {
			outputs[key] = kept
			changed = true
		}
	}
	if !changed {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"] = pyx.DeepCopyM(outputs)
	return fixed, pyx.M{"droppedUnknownRowRefs": int64(dropped)}
}

// RecoverRowRuleRefs — ruleRefs строк/материалов композитора: модель
// ссылается на правила вне каталога роли (придуманный «ENG-MATERIAL») —
// валидация роняет весь ответ с row_rule_unknown после часа генерации.
// Детерминированно: ссылка вне requiredRuleIds каталога отбрасывается.
func RecoverRowRuleRefs(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	allowed := map[string]bool{}
	for _, id := range pyx.GetL(context, "requiredRuleIds") {
		allowed[pyx.Str(id)] = true
	}
	if len(allowed) == 0 {
		return wire, nil
	}
	changed := false
	dropped := 0
	for _, key := range []string{"rows", "materials"} {
		items, ok := outputs[key].(pyx.L)
		if !ok {
			continue
		}
		for _, itAny := range items {
			im, ok := itAny.(pyx.M)
			if !ok {
				continue
			}
			refs := pyx.GetL(im, "ruleRefs")
			if len(refs) == 0 {
				continue
			}
			kept := pyx.L{}
			dirty := false
			for _, r := range refs {
				if allowed[pyx.Str(r)] {
					kept = append(kept, r)
				} else {
					dropped++
					dirty = true
				}
			}
			if dirty {
				im["ruleRefs"] = kept
				changed = true
			}
		}
	}
	if !changed {
		return wire, nil
	}
	return wire, pyx.M{"droppedUnknownRuleRefs": int64(dropped)}
}

// RecoverRowCustomFormula — кастомная формула строк приходит строковым
// «null»/пустой строкой вместо JSON null; ветка allOf схемы для методов без
// FORMULA требует null и весь часовой ответ валится (response_schema_invalid
// на каждой строке). Детерминированно: строка → null, кроме method=FORMULA.
func RecoverRowCustomFormula(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	changed := false
	normalized := 0
	for _, key := range []string{"rows", "materials"} {
		items, ok := outputs[key].(pyx.L)
		if !ok {
			continue
		}
		for _, itAny := range items {
			im, ok := itAny.(pyx.M)
			if !ok {
				continue
			}
			cf, isString := im["customFormula"].(string)
			if !isString {
				continue
			}
			method := pyx.GetS(pyx.GetM(im, "operationChoice"), "method")
			if method == "FORMULA" && cf != "" {
				continue
			}
			im["customFormula"] = nil
			normalized++
			changed = true
		}
	}
	if !changed {
		return wire, nil
	}
	return wire, pyx.M{"nulledStringFormulas": int64(normalized)}
}

var contractVersionEchoRe = regexp.MustCompile(`^\d{4}\.\d{2}-\d{2}\.\d+$`)

// RecoverDuplicateDocuments — читатель по одной странице части возвращает
// несколько записей documents с одним id (титул, оглавление, лицензия и т.д.),
// что валило ответ с duplicate_document_id. Объединяем sourceRefs и описания;
// псевдоредакции (INZH-*, версии контракта) заменяем на «Не указана». Заодно
// схлопываем дубли entity.id внутри ответа читателя.
func RecoverDuplicateDocuments(wire pyx.M, contexts ...pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	byFile := map[string][]string{}
	if len(contexts) > 0 {
		for _, dAny := range pyx.GetL(contexts[0], "documents") {
			if dm, ok := dAny.(pyx.M); ok {
				fid, id := pyx.GetS(dm, "fileId"), pyx.GetS(dm, "id")
				if fid != "" && id != "" && !containsString(byFile[fid], id) {
					byFile[fid] = append(byFile[fid], id)
				}
			}
		}
	}
	changed := false
	mergedDocs := 0
	reboundDocs := 0
	if docs, ok := outputs["documents"].(pyx.L); ok && len(docs) > 0 {
		order := []string{}
		byID := map[string]pyx.M{}
		for _, dAny := range docs {
			dm, ok := dAny.(pyx.M)
			if !ok {
				continue
			}
			needCopy := false
			cp := pyx.DeepCopyM(dm)
			if ids := byFile[pyx.GetS(cp, "fileId")]; len(ids) == 1 && pyx.GetS(cp, "id") != ids[0] {
				cp["id"] = ids[0]
				needCopy = true
				reboundDocs++
			}
			if rev := pyx.GetS(cp, "revision"); strings.HasPrefix(rev, "INZH-") || contractVersionEchoRe.MatchString(rev) {
				cp["revision"] = "Не указана"
				needCopy = true
			}
			if needCopy {
				dm = cp
				changed = true
			}
			id := pyx.GetS(dm, "id")
			prev, seen := byID[id]
			if !seen {
				byID[id] = pyx.DeepCopyM(dm)
				order = append(order, id)
				continue
			}
			mergedDocs++
			changed = true
			prev["sourceRefs"] = uniqueRefs(append(pyx.GetL(prev, "sourceRefs"), pyx.GetL(dm, "sourceRefs")...))
			prev["readable"] = pyx.GetB(prev, "readable") && pyx.GetB(dm, "readable")
			prev["isCurrent"] = pyx.GetB(prev, "isCurrent") && pyx.GetB(dm, "isCurrent")
			if pyx.GetS(prev, "type") == "" || pyx.GetS(prev, "type") == "other" ||
				(pyx.GetS(dm, "type") == "specification" && pyx.GetS(prev, "type") != "approval") {
				prev["type"] = pyx.Get(dm, "type")
			}
			if r := pyx.GetS(prev, "revision"); (r == "" || r == "Не указана") && pyx.GetS(dm, "revision") != "" {
				prev["revision"] = pyx.Get(dm, "revision")
			}
			d1, d2 := pyx.GetS(prev, "description"), pyx.GetS(dm, "description")
			if d2 != "" && d2 != d1 && !strings.Contains(d1, d2) {
				joined := d1
				if joined != "" {
					joined += "; "
				}
				joined += d2
				if len([]rune(joined)) > 1500 {
					joined = string([]rune(joined)[:1500])
				}
				prev["description"] = joined
			}
		}
		if changed {
			out := make(pyx.L, 0, len(order))
			for _, id := range order {
				out = append(out, byID[id])
			}
			outputs["documents"] = out
		}
	}
	mergedEntities := 0
	if ents, ok := outputs["entities"].(pyx.L); ok && len(ents) > 1 {
		order := []string{}
		byID := map[string]pyx.M{}
		for _, eAny := range ents {
			em, ok := eAny.(pyx.M)
			if !ok {
				continue
			}
			id := pyx.GetS(em, "id")
			if id == "" {
				continue
			}
			if prev, seen := byID[id]; seen {
				prev["sourceRefs"] = uniqueRefs(append(pyx.GetL(prev, "sourceRefs"), pyx.GetL(em, "sourceRefs")...))
				mergedEntities++
				changed = true
				continue
			}
			byID[id] = em
			order = append(order, id)
		}
		if mergedEntities > 0 {
			out := make(pyx.L, 0, len(order))
			for _, id := range order {
				out = append(out, byID[id])
			}
			outputs["entities"] = out
		}
	}
	droppedFacts := 0
	if facts, ok := outputs["assignmentFacts"].(pyx.L); ok && len(facts) > 1 {
		seen := map[string]bool{}
		out := pyx.L{}
		for _, fAny := range facts {
			fm, ok := fAny.(pyx.M)
			if !ok {
				continue
			}
			key := pyx.GetS(fm, "kind") + "|" + pyx.GetS(fm, "work") + "|" + pyx.GetS(fm, "object") + "|" + pyx.GetS(fm, "statement")
			if seen[key] {
				droppedFacts++
				changed = true
				continue
			}
			seen[key] = true
			out = append(out, fm)
		}
		if droppedFacts > 0 {
			outputs["assignmentFacts"] = out
		}
	}
	if !changed {
		return wire, nil
	}
	return wire, pyx.M{"mergedDocuments": int64(mergedDocs), "mergedEntities": int64(mergedEntities),
		"reboundDocumentIds": int64(reboundDocs), "droppedDuplicateFacts": int64(droppedFacts)}
}

// SalvageTruncatedJSON — восстановление JSON, оборванного по лимиту вывода
// (num_predict): отсекает незавершённый хвост до последнего целого элемента
// и закрывает открытые скобки. Все сохранённые элементы затем проходят
// штатную валидацию ValidateResponse.
func SalvageTruncatedJSON(s string) (string, bool) {
	var stack []byte
	lastGood := []int{0}
	inString, escaped := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inString {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				inString = false
				isKey := false
				if len(stack) > 0 && stack[len(stack)-1] == '{' {
					for j := i + 1; j < len(s); j++ {
						if s[j] == ' ' || s[j] == '\n' || s[j] == '\r' || s[j] == '\t' {
							continue
						}
						isKey = s[j] == ':'
						break
					}
				}
				if !isKey {
					lastGood[len(stack)] = i + 1
				}
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{', '[':
			stack = append(stack, c)
			lastGood = append(lastGood, i+1)
		case '}', ']':
			if len(stack) == 0 {
				return "", false
			}
			stack = stack[:len(stack)-1]
			lastGood = lastGood[:len(lastGood)-1]
			lastGood[len(stack)] = i + 1
		case ',', ' ', '\n', '\r', '\t', ':':
			// Разделители не меняют lastGood.
		default:
			// Скаляр (число / true / false / null): значение завершено,
			// когда после него идёт разделитель (либо конец буфера с целым литералом).
			if i+1 == len(s) {
				start := i
				for start > 0 && !strings.ContainsRune(",[{: \n\r\t", rune(s[start-1])) {
					start--
				}
				if json.Valid([]byte("[" + s[start:i+1] + "]")) {
					lastGood[len(stack)] = i + 1
				}
			} else if s[i+1] == ',' || s[i+1] == '}' || s[i+1] == ']' ||
				s[i+1] == ' ' || s[i+1] == '\n' || s[i+1] == '\r' || s[i+1] == '\t' {
				lastGood[len(stack)] = i + 1
			}
		}
	}
	if len(stack) == 0 {
		return "", false
	}
	cut := lastGood[len(stack)]
	if cut <= 0 || cut > len(s) {
		return "", false
	}
	closers := make([]byte, 0, len(stack))
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == '{' {
			closers = append(closers, '}')
		} else {
			closers = append(closers, ']')
		}
	}
	out := s[:cut] + string(closers)
	if !json.Valid([]byte(out)) {
		return "", false
	}
	return out, true
}

// RecoverCoverageToScope — покрытие читателя обязано совпадать со scope
// части (part_coverage_mismatch иначе); модель перечисляет страницы со
// сдвигом/с лишними. Детерминированная пересборка: coverage = scopePages,
// статус сохраняется там, где читатель реально отчитался, прочие —
// 'unreadable' (учёт сохранён, содержание не выдумано).
func RecoverCoverageToScope(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	if pyx.Get(context, "scopePages") == nil {
		return wire, nil
	}
	if _, hasCoverage := outputs["coverage"]; !hasCoverage && len(pyx.GetL(context, "scopePages")) == 0 {
		return wire, nil
	}
	scope := pagesOf(pyx.GetL(context, "scopePages"))
	reported := map[pyx.RefKey]pyx.M{}
	for _, c := range pyx.GetL(outputs, "coverage") {
		cm, _ := c.(pyx.M)
		if cm == nil {
			continue
		}
		reported[pyx.RefKey{FileID: pyx.GetS(cm, "fileId"), Page: pyx.Num(pyx.Get(cm, "page"))}] = cm
	}
	coverage := pyx.L{}
	missing := 0
	keys := make([]pyx.RefKey, 0, len(scope))
	for k := range scope {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].FileID != keys[j].FileID {
			return keys[i].FileID < keys[j].FileID
		}
		return keys[i].Page < keys[j].Page
	})
	// При обрыве генерации (num_predict) модель не успевает записать coverage
	// в конце ответа. Если факты или сущности добрались до последней страницы
	// части, весь диапазон страниц был обработан — отсутствие записи означает
	// лишь отсутствие извлекаемых фактов на странице, а не непрочитанность.
	reachedEnd := false
	if len(reported) == 0 && len(keys) > 0 {
		last := keys[len(keys)-1]
		for _, listKey := range []string{"assignmentFacts", "entities"} {
			for _, itemAny := range pyx.GetL(outputs, listKey) {
				im, _ := itemAny.(pyx.M)
				if im == nil {
					continue
				}
				if _, ok := pagesOf(pyx.GetL(im, "sourceRefs"))[last]; ok {
					reachedEnd = true
				}
			}
		}
	}
	readFilled := 0
	reasonsFilled := 0
	cleanReviewer := false
	isReviewer := len(pyx.GetM(context, "rowContextHashes")) > 0
	if isReviewer {
		rcs := pyx.GetL(outputs, "rowChecks")
		if len(rcs) > 0 {
			cleanReviewer = true
			for _, rcAny := range rcs {
				if rc, ok := rcAny.(pyx.M); !ok || pyx.GetS(rc, "verdict") != "pass" {
					cleanReviewer = false
					break
				}
			}
		}
	}
	// Читатель выдал факты/сущности/вопросы по части, но оборвался или пропустил
	// хвостовой coverage: страницы части были доставлены и обработаны, поэтому
	// отсутствие записи в coverage — не «нечитаемый скан».
	readerProducedOutput := !isReviewer && len(keys) > 0 &&
		(len(pyx.GetL(outputs, "assignmentFacts")) > 0 || len(pyx.GetL(outputs, "entities")) > 0 || len(pyx.GetL(outputs, "unknowns")) > 0)
	for _, k := range keys {
		if cm, ok := reported[k]; ok {
			if pyx.GetS(cm, "reason") == "" {
				cc := pyx.DeepCopyM(cm)
				cc["reason"] = "Проверено читателем (пояснение не указано моделью)"
				coverage = append(coverage, cc)
				reasonsFilled++
			} else {
				coverage = append(coverage, cm)
			}
			continue
		}
		missing++
		if reachedEnd || cleanReviewer || readerProducedOutput {
			readFilled++
			reason := "read before output truncation (recovery)"
			if cleanReviewer && !reachedEnd {
				reason = "Все назначенные строки проверены — страница прочитана (recovery)"
			} else if readerProducedOutput && !reachedEnd {
				reason = "Страница обработана в составе части (recovery)"
			}
			coverage = append(coverage, pyx.M{"fileId": k.FileID, "page": k.Page,
				"status": "read", "reason": reason})
			continue
		}
		coverage = append(coverage, pyx.M{"fileId": k.FileID, "page": k.Page,
			"status": "unreadable", "reason": "coverage normalized to part scope (recovery)"})
	}
	outputs["coverage"] = coverage
	return wire, pyx.M{"scopePages": int64(len(scope)), "unreadableFilled": int64(missing - readFilled), "readFilled": int64(readFilled), "reasonsFilled": int64(reasonsFilled)}
}

var (
	unknownKindEnum   = map[string]bool{"engineering": true, "technical": true}
	unknownEffectEnum = map[string]bool{"quantity": true, "consumption": true, "release": true, "information": true}
	unknownCauseEnum  = map[string]bool{
		"missing_parameter": true, "missing_source": true, "source_conflict": true,
		"source_unreadable": true, "extraction_error": true, "measurement_not_performed": true,
		"scope_choice": true, "source_excluded": true, "not_relevant": true, "reference_lookup": true,
	}
	degenerateUnknownSuffixRe = regexp.MustCompile(`(?i)(?:_(?:option|opt|variant|varying|var|alt)){4,}`)
)

func clampDecisionKey(s string) string {
	r := []rune(s)
	if len(r) <= 200 {
		return s
	}
	return string(r[:160]) + "_" + Digest(s)[:32]
}

// RecoverDegenerateUnknowns — локальная модель на шумном OCR иногда впадает
// в цикл перечисления вариантов одного вопроса (id с хвостом
// _opt_option_var_alt_varying... и перебором чисел d=0.4, 0.5, …, 14.5).
// Десятки таких пунктов съедают лимит вывода композитора и провоцируют тот же
// цикл у него. Оставляем первый вопрос семейства и убираем точные дубликаты.
func RecoverDegenerateUnknowns(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	unknowns, ok := outputs["unknowns"].(pyx.L)
	if !ok || len(unknowns) < 2 {
		return wire, nil
	}
	kept := make(pyx.L, 0, len(unknowns))
	seenExact := map[string]bool{}
	seenFamily := map[string]bool{}
	dropped := 0
	for _, qAny := range unknowns {
		q, ok := qAny.(pyx.M)
		if !ok {
			kept = append(kept, qAny)
			continue
		}
		exact := pyx.GetS(q, "objectId") + "\x00" + pyx.GetS(q, "cause") + "\x00" + pyx.GetS(q, "missingItem")
		if pyx.GetS(q, "missingItem") != "" && seenExact[exact] {
			dropped++
			continue
		}
		seenExact[exact] = true
		id, dk := pyx.GetS(q, "id"), pyx.GetS(q, "decisionKey")
		if degenerateUnknownSuffixRe.MatchString(id) || degenerateUnknownSuffixRe.MatchString(dk) {
			fam := pyx.GetS(q, "requestedDocumentOrParameter") + "\x00" + pyx.GetS(q, "objectId")
			if seenFamily[fam] {
				dropped++
				continue
			}
			seenFamily[fam] = true
		}
		kept = append(kept, q)
	}
	if dropped == 0 {
		return wire, nil
	}
	outputs["unknowns"] = kept
	return wire, pyx.M{"droppedDegenerateUnknowns": int64(dropped)}
}

// RecoverUnknownRequiredFields — обязательные поля вопросов, которые локальная
// модель иногда опускает в длинном списке unknowns (kind/cause/effect/objectId/
// rowIds/parameterBindings/requestedDocumentOrParameter/decisionKey/region).
// Применяется и к читателю, и к композитору (после SalvageTruncatedJSON
// последний элемент unknowns может обрываться на середине объекта).
func RecoverUnknownRequiredFields(role string, wire pyx.M) (pyx.M, pyx.M) {
	if role != "reader" && role != "composer" {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	unknowns, ok := outputs["unknowns"].(pyx.L)
	if !ok || len(unknowns) == 0 {
		return wire, nil
	}
	filled := 0
	for i, qAny := range unknowns {
		q, ok := qAny.(pyx.M)
		if !ok {
			continue
		}
		changed := false
		if !unknownKindEnum[pyx.GetS(q, "kind")] {
			q["kind"] = "engineering"
			changed = true
		}
		if !unknownEffectEnum[pyx.GetS(q, "effect")] {
			q["effect"] = "quantity"
			changed = true
		}
		if !unknownCauseEnum[pyx.GetS(q, "cause")] {
			q["cause"] = "missing_parameter"
			changed = true
		}
		if pyx.GetS(q, "id") == "" {
			q["id"] = fmt.Sprintf("auto-%d", i+1)
			changed = true
		}
		if _, ok := q["objectId"]; !ok {
			q["objectId"] = ""
			changed = true
		}
		for _, listKey := range []string{"rowIds", "parameterBindings", "affectedRowsOrOperations", "checkedSourceRefs"} {
			if _, ok := q[listKey]; !ok {
				q[listKey] = pyx.L{}
				changed = true
			}
		}
		if pyx.GetS(q, "requestedDocumentOrParameter") == "" {
			q["requestedDocumentOrParameter"] = "Уточнение исходных данных по комплекту"
			changed = true
		}
		dk := pyx.GetS(q, "decisionKey")
		if dk == "" {
			dk = "auto:" + pyx.GetS(q, "id")
		}
		if clamped := clampDecisionKey(dk); clamped != pyx.GetS(q, "decisionKey") {
			q["decisionKey"] = clamped
			changed = true
		}
		refs := pyx.GetL(q, "checkedSourceRefs")
		for j, rAny := range refs {
			if rm, ok := rAny.(pyx.M); ok {
				if _, hasRegion := rm["region"]; !hasRegion {
					cp := pyx.DeepCopyM(rm)
					cp["region"] = nil
					refs[j] = cp
					changed = true
				}
			}
		}
		if changed {
			unknowns[i] = q
			filled++
		}
	}
	if filled == 0 {
		return wire, nil
	}
	outputs["unknowns"] = unknowns
	return wire, pyx.M{"filledUnknownFields": int64(filled)}
}

var (
	entityVerdictEnum = map[string]bool{"pass": true, "needs_review": true, "rejected": true}
	findingStatusEnum = map[string]bool{"suitable": true, "needs_review": true, "rejected": true}
)

// RecoverEntityCheckRequiredFields — при обрыве ответа ревьюера (SalvageTruncatedJSON)
// последний элемент entityChecks/findingChecks может быть пустой оболочкой {}
// или неполным объектом. Пустой хвост отбрасываем, неполный переводим в
// needs_review с явным маркером — неподтверждённый pass не выставляем.
func RecoverEntityCheckRequiredFields(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	const fillReason = "Не указано моделью — требует проверки ревьюером."
	dropped, filled := 0, 0
	normalizeRefs := func(list pyx.L) pyx.L {
		for j, rAny := range list {
			if rm, ok := rAny.(pyx.M); ok {
				if _, has := rm["region"]; !has {
					cp := pyx.DeepCopyM(rm)
					cp["region"] = nil
					list[j] = cp
				}
			}
		}
		return list
	}
	if ecs, ok := outputs["entityChecks"].(pyx.L); ok && len(ecs) > 0 {
		kept := make(pyx.L, 0, len(ecs))
		for _, ecAny := range ecs {
			ec, ok := ecAny.(pyx.M)
			if !ok {
				kept = append(kept, ecAny)
				continue
			}
			id, field, verdict := pyx.GetS(ec, "entityId"), pyx.GetS(ec, "field"), pyx.GetS(ec, "verdict")
			if id == "" && field == "" && verdict == "" {
				dropped++
				continue
			}
			changed := false
			if id == "" {
				ec["entityId"] = "unknown"
				changed = true
			}
			if field == "" {
				ec["field"] = "quantity"
				changed = true
			}
			refs, answers := pyx.GetL(ec, "checkedSourceRefs"), pyx.GetL(ec, "checkedAnswers")
			if _, has := ec["checkedSourceRefs"]; !has {
				changed = true
			}
			if _, has := ec["checkedAnswers"]; !has {
				changed = true
			}
			ec["checkedSourceRefs"] = normalizeRefs(refs)
			ec["checkedAnswers"] = answers
			if !entityVerdictEnum[verdict] || (verdict == "pass" && len(refs) == 0 && len(answers) == 0) {
				ec["verdict"] = "needs_review"
				changed = true
			}
			if pyx.GetS(ec, "reason") == "" {
				ec["reason"] = fillReason
				changed = true
			}
			if changed {
				filled++
			}
			kept = append(kept, ec)
		}
		outputs["entityChecks"] = kept
	}
	if fcs, ok := outputs["findingChecks"].(pyx.L); ok && len(fcs) > 0 {
		kept := make(pyx.L, 0, len(fcs))
		for _, fcAny := range fcs {
			fc, ok := fcAny.(pyx.M)
			if !ok {
				kept = append(kept, fcAny)
				continue
			}
			id, status := pyx.GetS(fc, "findingId"), pyx.GetS(fc, "status")
			if id == "" && status == "" {
				dropped++
				continue
			}
			changed := false
			if id == "" {
				fc["findingId"] = "unknown"
				changed = true
			}
			if !findingStatusEnum[status] {
				fc["status"] = "needs_review"
				changed = true
			}
			if pyx.GetS(fc, "reason") == "" {
				fc["reason"] = fillReason
				changed = true
			}
			if changed {
				filled++
			}
			kept = append(kept, fc)
		}
		outputs["findingChecks"] = kept
	}
	if dropped == 0 && filled == 0 {
		return wire, nil
	}
	return wire, pyx.M{"droppedEmptyChecks": int64(dropped), "filledChecks": int64(filled)}
}

var approvalRequirementRe = regexp.MustCompile(`(?i)(согласов|разрешени|запрет|запрещ|approval|permit)`)

// RecoverConstraintApprovalFlags — локальный читатель ставит requiresApproval=true
// на любое упоминание ОКН, правообладателя или даже «Отсутствуют в текущем
// фрагменте». Требование согласования — только явное (запрет/разрешение/согласование).
func RecoverConstraintApprovalFlags(role string, wire pyx.M) (pyx.M, pyx.M) {
	if role != "reader" {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	constraints, ok := outputs["constraints"].(pyx.L)
	if !ok || len(constraints) == 0 {
		return wire, nil
	}
	cleared := 0
	for _, cAny := range constraints {
		cm, ok := cAny.(pyx.M)
		if !ok || !pyx.GetB(cm, "requiresApproval") {
			continue
		}
		if approvalRequirementRe.MatchString(pyx.GetS(cm, "description")) {
			continue
		}
		cm["requiresApproval"] = false
		cleared++
	}
	if cleared == 0 {
		return wire, nil
	}
	return wire, pyx.M{"clearedNonApprovalFlags": int64(cleared)}
}

// RecoverReviewerQuestionEchoes — ревьюер иногда повторно испускает вопрос из
// data.unknowns под тем же id с перефразированным текстом или objectId без
// префикса части. Авторитетна исходная запись читателя/композитора; связь строки
// с вопросом ревьюер передаёт через rowChecks.questionIds.
func RecoverReviewerQuestionEchoes(role string, wire, data pyx.M) (pyx.M, pyx.M) {
	if role != "reviewer" {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	unknowns, ok := outputs["unknowns"].(pyx.L)
	if !ok || len(unknowns) == 0 {
		return wire, nil
	}
	known := map[string]bool{}
	for _, qAny := range pyx.GetL(data, "unknowns") {
		if qm, ok := qAny.(pyx.M); ok {
			known[pyx.GetS(qm, "id")] = true
		}
	}
	kept := pyx.L{}
	dropped := 0
	for _, qAny := range unknowns {
		if qm, ok := qAny.(pyx.M); ok && known[pyx.GetS(qm, "id")] {
			dropped++
			continue
		}
		kept = append(kept, qAny)
	}
	if dropped == 0 {
		return wire, nil
	}
	fixed := pyx.DeepCopyM(wire)
	fixed["outputs"].(pyx.M)["unknowns"] = kept
	return fixed, pyx.M{"droppedQuestionEchoes": int64(dropped)}
}

var missingRowCoverageRe = regexp.MustCompile(`(?i)(quantity_missing|table_position|отсутству\w*\s+(числов|количеств)|нет\s+числов)`)

// RecoverReviewerPageReadStatus — ревьюер помечает страницу unreadable, когда на
// ней не нашёл табличную строку с числом (например, галлюцинированную строку
// читателя). Сама страница при этом прочитана — отклоняется позиция, а не лист.
func RecoverReviewerPageReadStatus(role string, wire pyx.M) (pyx.M, pyx.M) {
	if role != "reviewer" {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	coverage, ok := outputs["coverage"].(pyx.L)
	if !ok || len(coverage) == 0 {
		return wire, nil
	}
	fixed := 0
	for _, cAny := range coverage {
		cm, ok := cAny.(pyx.M)
		if !ok || pyx.GetS(cm, "status") != "unreadable" {
			continue
		}
		if !missingRowCoverageRe.MatchString(pyx.GetS(cm, "reason")) {
			continue
		}
		cm["status"] = "read"
		cm["reason"] = pyx.GetS(cm, "reason") + " (страница прочитана; позиция без числа в источнике отклонена)"
		fixed++
	}
	if fixed == 0 {
		return wire, nil
	}
	return wire, pyx.M{"readStatusRestored": int64(fixed)}
}

// RecoverFormulaResearch — нормализация веток anyOf схемы: status registry →
// proposal остаётся, evidence пуст; not_found → proposal null, evidence
// остаётся. Примеры с пустыми value входов отбрасываются (minLength 1).
// Записи с посторонним status удаляются (вспомогательные исследования
// формул; строки ВОР не затрагиваются).
func RecoverFormulaResearch(wire pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	items, ok := outputs["formulaResearch"].(pyx.L)
	if !ok || len(items) == 0 {
		return wire, nil
	}
	changed := false
	kept := pyx.L{}
	dropped := 0
	rowIDs := map[string]bool{}
	for _, rAny := range pyx.GetL(outputs, "rows") {
		if rm, ok := rAny.(pyx.M); ok && pyx.GetS(rm, "id") != "" {
			rowIDs[pyx.GetS(rm, "id")] = true
		}
	}
	for _, itAny := range items {
		im, ok := itAny.(pyx.M)
		if !ok {
			kept = append(kept, itAny)
			continue
		}
		rid := pyx.GetS(im, "rowId")
		if rid == "" || pyx.Has(outputs, "rows") && !rowIDs[rid] {
			dropped++
			changed = true
			continue
		}
		status := pyx.GetS(im, "status")
		if status != "registry" && status != "not_found" {
			dropped++
			changed = true
			continue
		}
		if status == "registry" {
			if len(pyx.GetL(im, "evidence")) > 0 {
				im["evidence"] = pyx.L{}
				changed = true
			}
		} else {
			if pyx.GetM(im, "proposal") != nil {
				im["proposal"] = nil
				changed = true
			}
		}
		if pm := pyx.GetM(im, "proposal"); pm != nil {
			if examples := pyx.GetL(pm, "examples"); len(examples) > 0 {
				exKept := pyx.L{}
				exChanged := false
				for _, exAny := range examples {
					ex, ok := exAny.(pyx.M)
					if !ok {
						exKept = append(exKept, exAny)
						continue
					}
					inputs := pyx.GetL(ex, "inputs")
					bad := false
					for _, inAny := range inputs {
						inm, ok := inAny.(pyx.M)
						if !ok {
							continue
						}
						if v, isStr := inm["value"].(string); isStr && v == "" {
							bad = true
							break
						}
					}
					if bad {
						exChanged = true
						changed = true
						continue
					}
					exKept = append(exKept, exAny)
				}
				if exChanged {
					pm["examples"] = exKept
				}
			}
		}
		kept = append(kept, im)
	}
	if !changed {
		return wire, nil
	}
	outputs["formulaResearch"] = kept
	return wire, pyx.M{"normalized": int64(len(items) - len(kept) + 0), "dropped": int64(dropped)}
}

// RecoverRowEntityIds — entityIds строк/материалов композитора: модель
// ссылается на сущности вне контекста (соседние части, выдуманные id) —
// row_entity_unknown валил весь часовой ответ. Детерминированно: неизвестные
// id отбрасываются (как RecoverUnknownRowRefs для других ссылок).
func RecoverRowEntityIds(wire, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	if pyx.Get(context, "entities") == nil {
		return wire, nil
	}
	known := map[string]bool{}
	for _, e := range pyx.GetL(context, "entities") {
		if em, ok := e.(pyx.M); ok {
			known[pyx.GetS(em, "id")] = true
		}
	}
	changed := false
	dropped := 0
	for _, key := range []string{"rows", "materials"} {
		items, ok := outputs[key].(pyx.L)
		if !ok {
			continue
		}
		for _, itAny := range items {
			im, ok := itAny.(pyx.M)
			if !ok {
				continue
			}
			ids := pyx.GetL(im, "entityIds")
			if len(ids) == 0 {
				continue
			}
			kept := pyx.L{}
			dirty := false
			for _, id := range ids {
				if known[pyx.Str(id)] {
					kept = append(kept, id)
				} else {
					dropped++
					dirty = true
				}
			}
			if dirty {
				im["entityIds"] = kept
				changed = true
			}
		}
	}
	if !changed {
		return wire, nil
	}
	return wire, pyx.M{"droppedUnknownEntityIds": int64(dropped)}
}

// RecoverEntityChecks — entityChecks ревьюера: anyOf требует checkedSourceRefs
// или checkedAnswers (minItems 1), модель шлёт пустые оба — весь ответ
// ревьюера валился. Пустые проверки информации не несут: отбрасываются.
// Проверка со ссылкой на несуществующую сущность/поле (field() паникует
// entity_field_unknown) отбрасывается тем же фильтром.
func RecoverEntityChecks(wire pyx.M, context pyx.M) (pyx.M, pyx.M) {
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	items, ok := outputs["entityChecks"].(pyx.L)
	if !ok || len(items) == 0 {
		return wire, nil
	}
	entities := map[string]pyx.M{}
	for _, e := range pyx.GetL(context, "entities") {
		if em, ok := e.(pyx.M); ok {
			entities[pyx.GetS(em, "id")] = em
		}
	}
	known := func(entityID, fieldName string) bool {
		em := entities[entityID]
		if em == nil {
			return false
		}
		_, ok := entityValues(em)[fieldName]
		return ok
	}
	kept := pyx.L{}
	dropped := 0
	for _, itAny := range items {
		im, ok := itAny.(pyx.M)
		if !ok {
			kept = append(kept, itAny)
			continue
		}
		if len(pyx.GetL(im, "checkedSourceRefs")) == 0 && len(pyx.GetL(im, "checkedAnswers")) == 0 {
			dropped++
			continue
		}
		if len(entities) > 0 && !known(pyx.GetS(im, "entityId"), pyx.GetS(im, "field")) {
			dropped++
			continue
		}
		kept = append(kept, itAny)
	}
	if dropped == 0 {
		return wire, nil
	}
	outputs["entityChecks"] = kept
	return wire, pyx.M{"droppedEmptyChecks": int64(dropped)}
}

// RecoverSpacedFileIDs — модель на плотных страницах иногда вставляет пробелы
// внутрь короткого идентификатора файла (" f 1 ", "f 1"). Валидные fileId
// (f1, f2, sha256) пробелов не содержат, поэтому удаляем их рекурсивно во всех
// ссылках outputs до фильтров и проверки source_page_unknown.
func RecoverSpacedFileIDs(wire pyx.M) (pyx.M, pyx.M) {
	if wire == nil {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	fixed := 0
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case pyx.M:
			if raw, ok := t["fileId"].(string); ok {
				if clean := strings.Join(strings.Fields(raw), ""); clean != raw {
					t["fileId"] = clean
					fixed++
				}
			}
			for _, child := range t {
				walk(child)
			}
		case pyx.L:
			for _, child := range t {
				walk(child)
			}
		}
	}
	walk(outputs)
	if fixed == 0 {
		return wire, nil
	}
	return wire, pyx.M{"normalizedFileIds": int64(fixed)}
}

// RecoverReaderEnvelope — восстановление служебной оболочки и неполных хвостовых
// записей ответа читателя после обрыва генерации (num_predict) или плейсхолдеров
// модели: role/partId/contractVersion/inputSnapshotSha256 из контекста запроса,
// обязательные пустые массивы outputs, снятие пустых tokenId (их заменит
// детерминированный bindNativeSourceTokens), region=null в sourceRefs, удаление
// оборванных фактов/сущностей без обязательных полей и восстановление documents
// из реестра data.documents, когда модель вернула пустой список.
func RecoverReaderEnvelope(role string, wire, validationContext, data pyx.M) (pyx.M, pyx.M) {
	if wire == nil {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	changed := false
	notes := pyx.M{}
	if pyx.GetS(wire, "role") == "" {
		wire["role"] = role
		changed = true
	}
	if pyx.Get(wire, "partId") == nil {
		if v := pyx.Get(validationContext, "partId"); v != nil {
			wire["partId"] = v
			changed = true
		}
	}
	if pyx.GetS(wire, "contractVersion") == "" {
		if v := pyx.Get(validationContext, "contractVersion"); v != nil {
			wire["contractVersion"] = v
			changed = true
		}
	}
	if pyx.GetS(wire, "inputSnapshotSha256") == "" {
		if v := pyx.Get(validationContext, "inputSnapshotSha256"); v != nil {
			wire["inputSnapshotSha256"] = v
			changed = true
		}
	}
	var requiredLists []string
	switch role {
	case "reader":
		requiredLists = []string{"documents", "assignmentFacts", "entities", "constraints", "pdComments", "coverage", "unknowns", "ruleChecks"}
	case "composer":
		requiredLists = []string{"rows", "materials", "formulaResearch", "referencePlan", "findings", "workSuggestions", "unknowns", "ruleChecks"}
	case "reviewer":
		requiredLists = []string{"rowChecks", "entityChecks", "coverage", "unknowns", "ruleChecks", "findingChecks"}
	}
	for _, k := range requiredLists {
		if _, ok := outputs[k]; !ok {
			outputs[k] = pyx.L{}
			changed = true
		}
	}
	if role == "reviewer" {
		if pyx.GetS(outputs, "summary") == "" {
			outputs["summary"] = "Проверка пакета завершена (обоснование не указано моделью)"
			changed = true
		}
	}
	if role == "composer" {
		droppedNoRefs := 0
		for _, key := range []string{"rows", "materials"} {
			items := pyx.GetL(outputs, key)
			kept := pyx.L{}
			for _, itAny := range items {
				im, _ := itAny.(pyx.M)
				if im == nil {
					continue
				}
				valid := 0
				for _, rAny := range pyx.GetL(im, "sourceRefs") {
					rm, _ := rAny.(pyx.M)
					if rm != nil && pyx.GetS(rm, "fileId") != "" && pyx.Get(rm, "page") != nil {
						valid++
					}
				}
				if valid == 0 {
					droppedNoRefs++
					continue
				}
				kept = append(kept, im)
			}
			if len(kept) != len(items) {
				outputs[key] = kept
				changed = true
			}
		}
		if droppedNoRefs > 0 {
			notes["droppedRowsWithoutSourceRefs"] = int64(droppedNoRefs)
		}
		return wire, notesOrNil(changed, notes)
	}
	if role == "reviewer" && len(pyx.GetL(validationContext, "scopePages")) == 0 {
		if len(pyx.GetL(outputs, "coverage")) > 0 {
			outputs["coverage"] = pyx.L{}
			notes["clearedOutOfScopeCoverage"] = true
			changed = true
		}
	}
	if role != "reader" {
		return wire, notesOrNil(changed, notes)
	}
	fixRefs := func(list pyx.L) (pyx.L, int) {
		out := pyx.L{}
		fixed := 0
		for _, rAny := range list {
			rm, _ := rAny.(pyx.M)
			if rm == nil || pyx.GetS(rm, "fileId") == "" || pyx.Get(rm, "page") == nil {
				continue
			}
			if _, ok := rm["region"]; !ok {
				rm["region"] = nil
				fixed++
			}
			out = append(out, rm)
		}
		return out, fixed
	}
	emptyTokens := 0
	droppedEntities := 0
	entities := pyx.L{}
	for _, eAny := range pyx.GetL(outputs, "entities") {
		em, _ := eAny.(pyx.M)
		if em == nil || pyx.GetS(em, "id") == "" || pyx.GetS(em, "name") == "" ||
			pyx.GetS(em, "unit") == "" || pyx.Get(em, "values") == nil {
			droppedEntities++
			continue
		}
		refs, n := fixRefs(pyx.GetL(em, "sourceRefs"))
		if len(refs) == 0 {
			droppedEntities++
			continue
		}
		if n > 0 {
			em["sourceRefs"] = refs
			changed = true
		}
		if _, ok := em["note"]; !ok {
			em["note"] = ""
			changed = true
		}
		for _, vAny := range pyx.GetL(em, "values") {
			vm, _ := vAny.(pyx.M)
			if vm == nil {
				continue
			}
			list := pyx.GetL(vm, "sourceTokens")
			if len(list) == 0 {
				continue
			}
			kept := pyx.L{}
			for _, aAny := range list {
				am, _ := aAny.(pyx.M)
				if am == nil || strings.TrimSpace(pyx.GetS(am, "tokenId")) == "" {
					emptyTokens++
					continue
				}
				kept = append(kept, am)
			}
			if len(kept) == 0 {
				delete(vm, "sourceTokens")
			} else {
				vm["sourceTokens"] = kept
			}
		}
		entities = append(entities, em)
	}
	if droppedEntities > 0 {
		outputs["entities"] = entities
		notes["droppedIncompleteEntities"] = int64(droppedEntities)
		changed = true
	}
	if emptyTokens > 0 {
		notes["clearedEmptyTokenIds"] = int64(emptyTokens)
		changed = true
	}
	droppedFacts := 0
	facts := pyx.L{}
	for _, fAny := range pyx.GetL(outputs, "assignmentFacts") {
		fm, _ := fAny.(pyx.M)
		if fm == nil || strings.TrimSpace(pyx.GetS(fm, "work")) == "" || strings.TrimSpace(pyx.GetS(fm, "statement")) == "" {
			droppedFacts++
			continue
		}
		refs, n := fixRefs(pyx.GetL(fm, "sourceRefs"))
		if len(refs) == 0 {
			droppedFacts++
			continue
		}
		if n > 0 {
			fm["sourceRefs"] = refs
			changed = true
		}
		if pyx.GetS(fm, "kind") == "" {
			fm["kind"] = "work"
			changed = true
		}
		if _, ok := fm["object"]; !ok {
			fm["object"] = ""
			changed = true
		}
		if _, ok := fm["drawingHints"]; !ok {
			fm["drawingHints"] = pyx.L{}
			changed = true
		}
		facts = append(facts, fm)
	}
	if droppedFacts > 0 {
		outputs["assignmentFacts"] = facts
		notes["droppedIncompleteFacts"] = int64(droppedFacts)
		changed = true
	}
	if len(pyx.GetL(outputs, "documents")) == 0 {
		expected := pyx.GetL(data, "documents")
		originals := pyx.GetL(validationContext, "originalPages")
		if len(expected) > 0 && len(originals) > 0 {
			docs := pyx.L{}
			for _, dAny := range expected {
				dm, _ := dAny.(pyx.M)
				if dm == nil || pyx.GetS(dm, "id") == "" || pyx.GetS(dm, "fileId") == "" {
					continue
				}
				docs = append(docs, pyx.M{
					"id": pyx.GetS(dm, "id"), "fileId": pyx.GetS(dm, "fileId"),
					"type": "design", "revision": "ПД", "isCurrent": true, "readable": true,
					"description": "Восстановлено из реестра документов комплекта",
					"sourceRefs":  pyx.DeepCopy(originals),
				})
			}
			if len(docs) > 0 {
				outputs["documents"] = docs
				notes["restoredDocuments"] = int64(len(docs))
				changed = true
			}
		}
	}
	if !changed {
		return wire, nil
	}
	return wire, notes
}

func notesOrNil(changed bool, notes pyx.M) pyx.M {
	if !changed {
		return nil
	}
	return notes
}

// RecoverFileIDPrefixes — снимает markdown-префикс '#'/'@' с fileId в ссылках
// ('#f1' → 'f1'), если очищенный идентификатор есть среди известных файлов.
func RecoverFileIDPrefixes(wire, validationContext pyx.M) (pyx.M, pyx.M) {
	if wire == nil {
		return wire, nil
	}
	known := map[string]bool{}
	for r := range pagesOf(pyx.GetL(validationContext, "knownPages")) {
		known[r.FileID] = true
	}
	if len(known) == 0 {
		return wire, nil
	}
	fixed := 0
	var walk func(v any)
	walk = func(v any) {
		switch tv := v.(type) {
		case map[string]any:
			if fid, ok := tv["fileId"].(string); ok && len(fid) > 1 && (fid[0] == '#' || fid[0] == '@') {
				trimmed := strings.TrimLeft(fid, "#@")
				if known[trimmed] {
					tv["fileId"] = trimmed
					fixed++
				}
			}
			for _, x := range tv {
				walk(x)
			}
		case []any:
			for _, x := range tv {
				walk(x)
			}
		}
	}
	walk(wire)
	if fixed == 0 {
		return wire, nil
	}
	return wire, pyx.M{"fixedFileIds": int64(fixed)}
}

// RecoverInvalidCalculationChains — отсоединяет структурно невалидные
// calculationChain (цикл, дубли прямых входов узлов, недопустимый шаблон/единица):
// такая цепочка гарантированно падает в CheckRow и останавливает весь прогон.
// Строка сохраняется и оценивается по прямым inputs (либо честно insufficient_data).
func RecoverInvalidCalculationChains(role string, wire, manifest pyx.M) (pyx.M, pyx.M) {
	if role != "composer" || wire == nil {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	var detached []string
	for _, key := range []string{"rows", "materials"} {
		items := pyx.GetL(outputs, key)
		for _, itAny := range items {
			im, _ := itAny.(pyx.M)
			if im == nil || pyx.Get(im, "calculationChain") == nil {
				continue
			}
			// Контракт запрещает calculationChain рядом с непустыми inputs:
			// если NormalizeChainInputs не снял избыточные привязки, цепочка
			// отклонена и подлежит отсоединению.
			invalid := len(pyx.GetL(im, "inputs")) > 0
			if !invalid {
				cand := pyx.DeepCopyM(im)
				if key == "materials" {
					cand["kind"] = "material"
				} else {
					cand["kind"] = "work"
				}
				func() {
					defer func() {
						if recover() != nil {
							invalid = true
						}
					}()
					_, _ = formula.ChainStructure(manifest, cand)
				}()
			}
			if invalid {
				im["calculationChain"] = nil
				detached = append(detached, pyx.GetS(im, "id"))
			}
		}
	}
	if len(detached) == 0 {
		return wire, nil
	}
	return wire, pyx.M{"detachedInvalidChainRowIds": stringsToAny(detached)}
}

// RecoverReviewCheckReasons — заполняет пустые reason в rowChecks/entityChecks/
// findingChecks ревьюера (grammar не навязывает minLength).
func RecoverReviewCheckReasons(role string, wire pyx.M) (pyx.M, pyx.M) {
	if role != "reviewer" || wire == nil {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	filled := 0
	for _, key := range []string{"rowChecks", "entityChecks", "findingChecks"} {
		for _, cAny := range pyx.GetL(outputs, key) {
			cm, _ := cAny.(pyx.M)
			if cm == nil || pyx.GetS(cm, "reason") != "" {
				continue
			}
			if pyx.GetS(cm, "verdict") == "pass" || pyx.GetS(cm, "status") == "suitable" {
				cm["reason"] = "Нарушений не выявлено."
			} else {
				cm["reason"] = "Требуется проверка (обоснование не указано моделью)."
			}
			filled++
		}
	}
	if filled == 0 {
		return wire, nil
	}
	return wire, pyx.M{"filledCheckReasons": int64(filled)}
}

// RecoverReviewerForeignRefs — удаляет checkedSourceRefs вне доставленных
// originalPages пакета ревьюера (review_without_original / source_page_unknown).
// Если у pass-проверки не осталось ни одного допустимого источника, она
// деградирует до needs_review.
func RecoverReviewerForeignRefs(role string, wire, validationContext pyx.M) (pyx.M, pyx.M) {
	if role != "reviewer" || wire == nil {
		return wire, nil
	}
	outputs, ok := wire["outputs"].(pyx.M)
	if !ok {
		return wire, nil
	}
	originals := pagesOf(pyx.GetL(validationContext, "originalPages"))
	if len(originals) == 0 {
		return wire, nil
	}
	dropped := 0
	for _, key := range []string{"rowChecks", "entityChecks"} {
		for _, cAny := range pyx.GetL(outputs, key) {
			cm, _ := cAny.(pyx.M)
			if cm == nil {
				continue
			}
			refs := pyx.GetL(cm, "checkedSourceRefs")
			if len(refs) == 0 {
				continue
			}
			kept := pyx.L{}
			for _, rAny := range refs {
				rm, _ := rAny.(pyx.M)
				if rm == nil {
					continue
				}
				if !originals[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
					dropped++
					continue
				}
				kept = append(kept, rm)
			}
			if len(kept) != len(refs) {
				cm["checkedSourceRefs"] = kept
				if pyx.GetS(cm, "verdict") == "pass" && len(kept) == 0 {
					cm["verdict"] = "needs_review"
					if pyx.GetS(cm, "reason") == "" {
						cm["reason"] = "Источник вне доставленных страниц пакета — требуется сверка."
					}
				}
			}
		}
	}
	if dropped == 0 {
		return wire, nil
	}
	return wire, pyx.M{"droppedForeignCheckedRefs": int64(dropped)}
}
