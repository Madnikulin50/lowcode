package three

import (
	"fmt"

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
const composerGroupMaxFacts = 16
const composerGroupFactChunk = 14

// composerGroups — разбиение data composer'а на группы. Приоритет: по
// числу фактов (выходное окно), затем по байтам сущностей (входное окно).
// Возвращает список (partID, data): один элемент ("global") — прежнее
// поведение байт-в-байт.
func composerGroups(data pyx.M) []pyx.M {
	if facts := pyx.GetL(data, "assignmentFacts"); len(facts) > composerGroupMaxFacts {
		out := make([]pyx.M, 0, (len(facts)+composerGroupFactChunk-1)/composerGroupFactChunk)
		for i := 0; i < len(facts); i += composerGroupFactChunk {
			end := i + composerGroupFactChunk
			if end > len(facts) {
				end = len(facts)
			}
			gd := pyx.DeepCopyM(data)
			gd["assignmentFacts"] = facts[i:end]
			n := int64(len(out) + 1)
			gd["compositionGroup"] = pyx.M{"index": n,
				"count": int64((len(facts) + composerGroupFactChunk - 1) / composerGroupFactChunk),
				"note":  "Композиция по группам фактов читателя (выходное окно модели); строки других групп сольёт программа."}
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

// mergeComposerOutputs — слияние выходов групп composer'а. Идентификаторы
// строк/материалов/находок префиксуются группой (модель нумерует с r1 в
// каждой группе); точные дубликаты (операция+зона+единица+наименование+
// объект) схлопываются — первое вхождение побеждает, остальные в журнал.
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
					sig := pyx.GetS(cp, "operationKey") + "|" + pyx.GetS(cp, "workZone") + "|" +
						pyx.GetS(cp, "unit") + "|" + pyx.GetS(cp, "name") + "|" + pyx.GetS(cp, "objectId")
					if first, dup := seenRow[sig]; dup {
						deduped = append(deduped, pyx.GetS(cp, "id")+"≈"+first)
						continue
					}
					seenRow[sig] = pyx.GetS(cp, "id")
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
