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
			for _, tf := range typed {
				if tf.work != rname || (tf.unit != "" && runit != "" && tf.unit != runit) {
					continue
				}
				for _, iAny := range pyx.GetL(rm, "inputs") {
					im, ok := iAny.(pyx.M)
					if !ok {
						continue
					}
					if pyx.GetS(im, "valueSource") != "entity" {
						continue
					}
					em := byID[pyx.GetS(im, "entityId")]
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
					vals["quantity"] = tf.val
					hydrated++
				}
				break
			}
		}
	}
	return hydrated
}
