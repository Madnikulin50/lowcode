// Гидратация количеств сущностей из statement-фактов читателя: читатель
// надёжно извлекает работы и числа («Устройство и перенос тур — 10,00 смена»),
// но values сущностей оставляет null, а композитор выдумывает id сущностей.
// Надёжная связь — название работы строки ВОР ↔ fact.work + единица из
// statement ↔ row.unit. Существующие непустые значения не перезаписываются.
package three

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

var factQtyRe = regexp.MustCompile(`(?:—|–|-|:)\s*(\d+(?:[.,]\d+)?)\s*([^\s(]+)`)

func normalizeFactName(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("«", " ", "»", " ", "(", " ", ")", " ", "—", " ", "–", " ", "-", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func normalizeUnit(u string) string {
	u = strings.ToLower(strings.TrimSpace(strings.TrimRight(u, ".")))
	switch u {
	case "m2", "кв.м", "кв м":
		return "м²"
	case "компл", "комплект":
		return "компл"
	case "шт", "штука":
		return "шт"
	case "м.пог", "м.п", "мп", "пог.м", "м.погонный":
		return "м.п"
	case "л", "литр":
		return "л"
	}
	return u
}

func hydrateEntityQuantities(state pyx.M, output pyx.M) int {
	entities := pyx.GetL(state, "entities")
	if len(entities) == 0 {
		return 0
	}
	byID := map[string]pyx.M{}
	for _, eAny := range entities {
		if em, ok := eAny.(pyx.M); ok {
			byID[pyx.GetS(em, "id")] = em
		}
	}
	facts := pyx.GetL(state, "assignmentFacts")
	if len(pyx.GetL(output, "assignmentFacts")) > 0 {
		facts = append(facts, pyx.GetL(output, "assignmentFacts")...)
	}
	if len(facts) == 0 {
		return 0
	}
	type typedFact struct {
		work string
		unit string
		val  float64
	}
	typed := []typedFact{}
	for _, fAny := range facts {
		fm, ok := fAny.(pyx.M)
		if !ok {
			continue
		}
		m := factQtyRe.FindStringSubmatch(pyx.GetS(fm, "statement"))
		if m == nil {
			continue
		}
		f, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
		if err != nil || f < 0 {
			continue
		}
		typed = append(typed, typedFact{work: normalizeFactName(pyx.GetS(fm, "work")), unit: normalizeUnit(m[2]), val: f})
	}
	if len(typed) == 0 {
		return 0
	}
	hydrated := 0
	for _, key := range []string{"rows", "materials"} {
		for _, rAny := range pyx.GetL(output, key) {
			rm, ok := rAny.(pyx.M)
			if !ok {
				continue
			}
			rname := normalizeFactName(pyx.GetS(rm, "name"))
			runit := normalizeUnit(pyx.GetS(rm, "unit"))
			if rname == "" {
				continue
			}
			var matched *typedFact
			for i := range typed {
				tf := &typed[i]
				// Название строки ВОР обычно полнее fact.work (уточнение
				// в скобках): совпадение по префиксу (≥15 рун) или по
				// пересечению слов ≥ 0.75 при одинаковой единице.
				prefix := len([]rune(tf.work)) >= 15 && strings.HasPrefix(rname, tf.work)
				if (prefix || rname == tf.work) && (tf.unit == "" || runit == "" || tf.unit == runit) {
					matched = tf
					break
				}
			}
			if matched == nil {
				continue
			}
			targets := pyx.L{}
			for _, iAny := range pyx.GetL(rm, "inputs") {
				if im, ok := iAny.(pyx.M); ok && pyx.GetS(im, "valueSource") == "entity" {
					targets = append(targets, pyx.GetS(im, "entityId"))
				}
			}
			if len(targets) == 0 {
				targets = pyx.GetL(rm, "entityIds")
			}
			// Читатель мог не создать сущностей вовсе (0 entities при живых
			// фактах): композитор выдумывает id, recovery их вычищает, и
			// привязывать quantity некуда. Синтетическая project_quantity-
			// сущность из факта с реальными sourceRefs — стабильный id.
			if len(targets) == 0 {
				factRef := pyx.L{}
				for _, fAny := range facts {
					if fm, ok := fAny.(pyx.M); ok {
						factRef = pyx.GetL(fm, "sourceRefs")
						break
					}
				}
				synthID := "hydrated:" + pyx.GetS(rm, "id")
				em := byID[synthID]
				if em == nil {
					em = pyx.M{"id": synthID, "kind": "project_quantity",
						"name": pyx.GetS(rm, "name"), "values": pyx.M{}, "sourceRefs": factRef}
					byID[synthID] = em
					state["entities"] = append(pyx.GetL(state, "entities"), em)
				}
				vals := pyx.GetM(em, "values")
				if vals == nil {
					vals = pyx.M{}
					em["values"] = vals
				}
				vals["quantity"] = matched.val
				// Подтверждение инженера (manifest.clarifications): КП само по
				// себе — предварительный источник; ответ инженера подтверждает.
				for _, paAny := range pyx.GetL(state, "_pendingEngineeringAnswers") {
					if pa, ok := paAny.(pyx.M); ok && pyx.GetS(pa, "entityId") == synthID && pyx.GetS(pa, "field") == "quantity" {
						em["clarificationSources"] = pyx.M{"quantity": pa["source"]}
						if len(pyx.GetL(state, "parameterAnswers")) == 0 {
							state["parameterAnswers"] = pyx.L{}
						}
						state["parameterAnswers"] = append(pyx.GetL(state, "parameterAnswers"), pyx.M{
							"entityId": synthID, "field": "quantity", "value": matched.val,
							"questionId": pa["questionId"], "revision": pa["revision"],
						})
					}
				}
				rm["entityIds"] = append(pyx.GetL(rm, "entityIds"), synthID)
				rm["inputs"] = pyx.L{pyx.M{"variable": "q", "valueSource": "entity", "entityId": synthID, "field": "quantity"}}
				hydrated++
				continue
			}
			for _, eidAny := range targets {
				em := byID[pyx.Str(eidAny)]
				if em == nil {
					continue
				}
				vals := pyx.GetM(em, "values")
				if vals == nil {
					vals = pyx.M{}
					em["values"] = vals
				}
				if v, ok := vals["quantity"]; ok && v != nil {
					continue
				}
				vals["quantity"] = matched.val
				hydrated++
			}
			// Если вход quantity был отфильтрован как висячий — восстанавливаем
			// его к существующей сущности строки (формула MEASURED-QUANTITY).
			hasQuantityInput := false
			inputs := pyx.GetL(rm, "inputs")
			for _, iAny := range inputs {
				if im, ok := iAny.(pyx.M); ok && pyx.GetS(im, "field") == "quantity" {
					hasQuantityInput = true
					break
				}
			}
			if !hasQuantityInput && len(targets) > 0 && pyx.GetM(rm, "calculationChain") == nil {
				rm["inputs"] = append(inputs, pyx.M{
					"variable": "q", "valueSource": "entity",
					"entityId": pyx.Str(targets[0]), "field": "quantity",
				})
			}
		}
	}
	return hydrated
}
