// Гидратация количеств сущностей из statement-фактов читателя: читатель
// надёжно извлекает работы и числа («Устройство и перенос тур — 10,00 смена»),
// но values сущностей оставляет null — шаблон MEASURED-QUANTITY тогда считает
// null. Детерминированно: заполняем quantity только при совпадении строки
// таблицы (fact.object ↔ локальный id сущности) и имени работы; существующие
// непустые значения никогда не перезаписываются.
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

func nameOverlap(a, b string) float64 {
	wa := strings.Fields(normalizeFactName(a))
	wb := strings.Fields(normalizeFactName(b))
	if len(wa) == 0 || len(wb) == 0 {
		return 0
	}
	set := map[string]bool{}
	for _, w := range wa {
		set[w] = true
	}
	hit := 0
	for _, w := range wb {
		if set[w] {
			hit++
		}
	}
	return float64(hit) / float64(len(wb))
}

func hydrateEntityQuantities(state pyx.M, output pyx.M) int {
	entities := pyx.GetL(state, "entities")
	if len(entities) == 0 {
		return 0
	}
	facts := pyx.GetL(state, "assignmentFacts")
	if len(pyx.GetL(output, "assignmentFacts")) > 0 {
		facts = append(facts, pyx.GetL(output, "assignmentFacts")...)
	}
	if len(facts) == 0 {
		return 0
	}
	hydrated := 0
	for _, eAny := range entities {
		em, ok := eAny.(pyx.M)
		if !ok {
			continue
		}
		vals := pyx.GetM(em, "values")
		if vals == nil {
			continue
		}
		if v, ok := vals["quantity"]; ok && v != nil {
			continue
		}
		id := pyx.GetS(em, "id")
		if idx := strings.LastIndexByte(id, ':'); idx >= 0 {
			id = id[idx+1:]
		}
		ename := pyx.GetS(em, "name")
		if ename == "" {
			ename = pyx.GetS(em, "title")
		}
		for _, fAny := range facts {
			fm, ok := fAny.(pyx.M)
			if !ok || pyx.GetS(fm, "object") != id {
				continue
			}
			stmt := pyx.GetS(fm, "statement")
			m := factQtyRe.FindStringSubmatch(stmt)
			if m == nil {
				continue
			}
			if ename != "" && nameOverlap(ename, pyx.GetS(fm, "work")) < 0.34 {
				continue
			}
			numStr := strings.ReplaceAll(m[1], ",", ".")
			f, err := strconv.ParseFloat(numStr, 64)
			if err != nil || f < 0 {
				continue
			}
			vals["quantity"] = f
			hydrated++
			break
		}
	}
	return hydrated
}
