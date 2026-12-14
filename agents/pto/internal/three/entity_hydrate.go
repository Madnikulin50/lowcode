// Гидратация количеств сущностей из statement-фактов читателя: читатель
// надёжно извлекает работы и числа («Устройство и перенос тур — 10,00 смена»),
// но values сущностей оставляет null, а композитор выдумывает id сущностей.
// Надёжная связь — название работы строки ВОР ↔ fact.work / fact.object /
// подпись statement + единица из statement ↔ row.unit. Существующие непустые
// значения не перезаписываются.
package three

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func validFactUnit(u string) bool {
	switch formula.Unit(u) {
	case "m2", "m3", "m", "mm", "cm", "pcs", "set", "kg", "l", "%":
		return !isMoneyUnit(u)
	}
	return false
}

var (
	factQtyRe       = regexp.MustCompile(`(?:—|–|-|:)\s*(\d[\d\s\x{00A0}]*(?:[.,]\d+)?)\s*([^\s(]+)`)
	tableColQtyRe   = regexp.MustCompile(`(\d[\d\s\x{00A0}]*(?:[.,]\d+)?)\s*(м²|м2|m2|м³|м3|m3|п\.м\.?|м\.п\.?|мп|шт|компл\.?|кг|л)\s*\((?:столбец|строка)\s`)
	trailingQtyRe   = regexp.MustCompile(`(\d[\d\s\x{00A0}]*(?:[.,]\d+)?)\s*(м²|м2|m2|м³|м3|m3|п\.м\.?|м\.п\.?|мп|шт|компл\.?|смен[аы]?|кг|л|м)\s*$`)
	unitFirstQtyRe  = regexp.MustCompile(`(?:^|[^\p{L}])(м²|м2|m2|м³|м3|m3|п\.м\.?|м\.п\.?|мп|шт\.?|компл\.?|смен[аы]?|кг|л|м)\s+(\d[\d\s\x{00A0}]*(?:[.,]\d+)?)\s*$`)
	sectionPrefixRe = regexp.MustCompile(`^[A-Za-zА-Яа-яЁё\s]{3,}:\s*`)
)

// splitFactStatements — читатель иногда объединяет несколько работ одного
// объекта в один statement через «;» («… I группы шт. 50; … II группы м3 65,12»).
func splitFactStatements(stmt string) []string {
	if !strings.Contains(stmt, ";") {
		return []string{stmt}
	}
	parts := strings.Split(stmt, ";")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{stmt}
	}
	return out
}

func normalizeFactName(s string) string {
	s = strings.ToLower(s)
	s = strings.NewReplacer("«", " ", "»", " ", "(", " ", ")", " ", "—", " ", "–", " ", "-", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

func normalizeUnit(u string) string {
	u = strings.ToLower(strings.TrimSpace(strings.TrimRight(u, ".")))
	switch u {
	case "m2", "м2", "м²", "кв.м", "кв м":
		return "м²"
	case "m3", "м3", "м³", "куб.м", "куб м":
		return "м³"
	case "компл", "комплект":
		return "компл"
	case "шт", "штука":
		return "шт"
	case "м.пог", "м.п", "мп", "пог.м", "м.погонный", "п.м":
		return "м.п"
	case "л", "литр":
		return "л"
	}
	return u
}

func isMoneyUnit(u string) bool {
	switch normalizeUnit(u) {
	case "₽", "руб", "р", "rub", "rur":
		return true
	}
	return false
}

var objectListSuffixRe = regexp.MustCompile(`(?i)^[\d\s,]*(?:[а-яёa-z]\s*(?:,|и)\s*[\d\s,]*)*$`)

// isObjectListNumber — «… на опорах № 1, 4, 7, 10, 13, 16, 18п и 19л»: «19л» —
// номер опоры, а не 19 литров. Явный разделитель «— 5 шт» сюда не попадает.
func isObjectListNumber(stmt string, numStart int) bool {
	if numStart <= 0 || numStart > len(stmt) {
		return false
	}
	before := stmt[:numStart]
	idx := strings.LastIndex(before, "№")
	if idx < 0 {
		return false
	}
	tail := before[idx+len("№"):]
	if !strings.ContainsAny(tail, "0123456789") {
		return false
	}
	return objectListSuffixRe.MatchString(tail)
}

// parseFactQuantity — извлекает количество и единицу из конца statement.
// Поиск с конца не цепляет дефисы/тире внутри названия («СВАО-3М», «1–2 атм»).
func parseFactQuantity(stmt string) (val float64, unit string, sepIdx int, ok bool) {
	matches := factQtyRe.FindAllStringSubmatchIndex(stmt, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		loc := matches[i]
		if loc[0] <= 0 {
			continue
		}
		rawUnit := stmt[loc[4]:loc[5]]
		if !validFactUnit(rawUnit) {
			continue
		}
		rawNum := strings.NewReplacer(" ", "", "\u00a0", "", ",", ".").Replace(stmt[loc[2]:loc[3]])
		f, err := strconv.ParseFloat(rawNum, 64)
		if err != nil || f < 0 {
			continue
		}
		return f, rawUnit, loc[0], true
	}
	// Ведомости дефектов без тире перед числом: «… 110,86 п.м (столбец «Кол-во»)».
	colMatches := tableColQtyRe.FindAllStringSubmatchIndex(stmt, -1)
	for i := len(colMatches) - 1; i >= 0; i-- {
		loc := colMatches[i]
		if loc[0] <= 0 {
			continue
		}
		rawUnit := stmt[loc[4]:loc[5]]
		if !validFactUnit(rawUnit) {
			continue
		}
		rawNum := strings.NewReplacer(" ", "", "\u00a0", "", ",", ".").Replace(stmt[loc[2]:loc[3]])
		f, err := strconv.ParseFloat(rawNum, 64)
		if err != nil || f < 0 {
			continue
		}
		return f, rawUnit, loc[0], true
	}
	// Табличные строки без тире/двоеточия: «участки намокания стен 153,78м²».
	// Якорь $ исключает размеры внутри фразы («раскрытием до 5 мм 110,86 п.м»);
	// мм/см в список не входят, чтобы ширина дефекта не стала объёмом работ.
	if loc := trailingQtyRe.FindStringSubmatchIndex(stmt); loc != nil && loc[0] > 0 {
		rawUnit := stmt[loc[4]:loc[5]]
		if !validFactUnit(rawUnit) || isObjectListNumber(stmt, loc[2]) {
			return 0, "", 0, false
		}
		rawNum := strings.NewReplacer(" ", "", "\u00a0", "", ",", ".").Replace(stmt[loc[2]:loc[3]])
		if f, err := strconv.ParseFloat(rawNum, 64); err == nil && f >= 0 {
			return f, rawUnit, loc[0], true
		}
	}
	// Формат таблиц «Ед. изм. | Кол-во» в одну строку: «… I группы шт. 50», «… м3 65,12».
	if loc := unitFirstQtyRe.FindStringSubmatchIndex(stmt); loc != nil && loc[0] > 0 {
		rawUnit := stmt[loc[2]:loc[3]]
		if validFactUnit(rawUnit) && !isObjectListNumber(stmt, loc[4]) {
			rawNum := strings.NewReplacer(" ", "", "\u00a0", "", ",", ".").Replace(stmt[loc[4]:loc[5]])
			if f, err := strconv.ParseFloat(rawNum, 64); err == nil && f >= 0 {
				return f, rawUnit, loc[0], true
			}
		}
	}
	return 0, "", 0, false
}

func decimalString(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

var factObjectMarkerRe = regexp.MustCompile(`(?i)№\s*([0-9]+[а-яёa-z0-9]*)`)

// rowMatchesFactObject — факты разных пронумерованных объектов («Опора №17п»
// и «Опора №18п») с одинаковым названием работ не должны перекрёстно
// привязываться к чужим строкам ВОР.
func rowMatchesFactObject(factObj string, rm pyx.M) bool {
	m := factObjectMarkerRe.FindStringSubmatch(factObj)
	if m == nil {
		return true
	}
	marker := "№" + strings.ToLower(m[1])
	if ro := pyx.GetS(rm, "objectId"); ro != "" {
		if rm2 := factObjectMarkerRe.FindStringSubmatch(ro); rm2 != nil {
			return strings.ToLower(rm2[1]) == strings.ToLower(m[1])
		}
	}
	compact := strings.ReplaceAll(normalizeFactName(pyx.GetS(rm, "name")), " ", "")
	return strings.Contains(compact, marker)
}

func bindPendingAnswer(state pyx.M, em pyx.M, field string) {
	for _, paAny := range pyx.GetL(state, "_pendingEngineeringAnswers") {
		pa, ok := paAny.(pyx.M)
		if !ok || pyx.GetS(pa, "entityId") != pyx.GetS(em, "id") || pyx.GetS(pa, "field") != field {
			continue
		}
		cs := pyx.GetM(em, "clarificationSources")
		if cs == nil {
			cs = pyx.M{}
			em["clarificationSources"] = cs
		}
		cs[field] = pa["source"]
		vals := pyx.GetM(em, "values")
		if vals == nil {
			vals = pyx.M{}
			em["values"] = vals
		}
		if f, ok := pa["value"].(float64); ok {
			vals[field] = decimalString(f)
		} else {
			vals[field] = pa["value"]
		}
	}
}

var factRowIDRe = regexp.MustCompile(`^fact:f(\d+)$`)

func hydrateEntityQuantities(state pyx.M, output pyx.M, prepared ...pyx.M) int {
	entities := pyx.GetL(state, "entities")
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
	pageFacade := pageFacadeIndex(prepared)
	type typedFact struct {
		names  []string
		unit   string
		val    float64
		refs   pyx.L
		facade string
		object string
	}
	typed := []typedFact{}
	for _, fAny := range facts {
		fm, ok := fAny.(pyx.M)
		if !ok {
			continue
		}
		stmt := pyx.GetS(fm, "statement")
		refs := pyx.GetL(fm, "sourceRefs")
		for _, seg := range splitFactStatements(stmt) {
			f, unit, sepIdx, ok := parseFactQuantity(seg)
			if !ok {
				continue
			}
			nameSet := map[string]bool{}
			names := []string{}
			addName := func(raw string) {
				n := normalizeFactName(raw)
				if n != "" && !nameSet[n] {
					nameSet[n] = true
					names = append(names, n)
				}
			}
			prefix := strings.TrimSpace(seg[:sepIdx])
			if stripped := sectionPrefixRe.ReplaceAllString(prefix, ""); stripped != prefix {
				addName(stripped)
			}
			obj := cleanFactObject(pyx.GetS(fm, "object"))
			addName(prefix)
			addName(pyx.GetS(fm, "work"))
			addName(obj)
			if len(names) == 0 {
				continue
			}
			typed = append(typed, typedFact{names: names, unit: normalizeUnit(unit), val: f, refs: refs,
				facade: resolveFactFacade(obj, seg, refs, pageFacade), object: obj})
		}
	}
	if len(typed) == 0 {
		return 0
	}
	var indexedFacts []quantityFact
	if len(pyx.GetL(output, "assignmentFacts")) == 0 {
		indexedFacts = parseQuantityFacts(state, prepared...)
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
			if rname == "" || isMoneyUnit(runit) {
				continue
			}
			rowFacade := normalizeFacade(pyx.GetS(rm, "objectId"))
			if rowFacade == "" {
				rowFacade = normalizeFacade(pyx.GetS(rm, "name"))
			}
			var matched *typedFact
			if m := factRowIDRe.FindStringSubmatch(pyx.GetS(rm, "id")); m != nil && len(indexedFacts) > 0 {
				if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 && n <= len(indexedFacts) {
					qf := indexedFacts[n-1]
					qUnit := normalizeUnit(qf.unit)
					if (qUnit == "" || runit == "" || qUnit == runit) && (rowFacade == "" || qf.facade == rowFacade) {
						matched = &typedFact{unit: qUnit, val: qf.val, refs: qf.refs, facade: qf.facade}
					}
				}
			}
			for i := 0; matched == nil && i < len(typed); i++ {
				tf := &typed[i]
				if tf.unit != "" && runit != "" && tf.unit != runit {
					continue
				}
				if rowFacade != "" && tf.facade != rowFacade {
					continue
				}
				if !rowMatchesFactObject(tf.object, rm) {
					continue
				}
				for _, fn := range tf.names {
					prefix := len([]rune(fn)) >= 15 && strings.HasPrefix(rname, fn)
					contains := len([]rune(fn)) >= 10 && strings.Contains(rname, fn)
					if prefix || contains || rname == fn {
						matched = tf
						break
					}
				}
				if matched != nil {
					break
				}
			}
			if matched == nil {
				continue
			}
			targets := pyx.L{}
			for _, iAny := range pyx.GetL(rm, "inputs") {
				if im, ok := iAny.(pyx.M); ok && pyx.GetS(im, "valueSource") == "entity" {
					if id := pyx.GetS(im, "entityId"); byID[id] != nil {
						targets = append(targets, id)
					}
				}
			}
			if len(targets) == 0 {
				for _, idAny := range pyx.GetL(rm, "entityIds") {
					if id := pyx.Str(idAny); byID[id] != nil {
						targets = append(targets, id)
					}
				}
			}
			// Если ни один target не существует в state.entities (читатель не
			// создал сущностей или композитор/восстановление указал hydrated:*),
			// создаём синтетическую work_scope-сущность из факта с реальными
			// sourceRefs и перепривязываем строку к ней.
			if len(targets) == 0 {
				synthID := "hydrated:" + pyx.GetS(rm, "id")
				em := byID[synthID]
				if em == nil {
					em = pyx.M{"id": synthID, "kind": "work_scope", "unit": pyx.GetS(rm, "unit"),
						"name": pyx.GetS(rm, "name"), "values": pyx.M{}, "sourceRefs": matched.refs}
					byID[synthID] = em
					state["entities"] = append(pyx.GetL(state, "entities"), em)
				} else if pyx.GetS(em, "unit") == "" {
					em["unit"] = pyx.GetS(rm, "unit")
				}
				if matched.facade != "" {
					em["objectId"] = facadeObjectLabel(matched.facade)
				}
				vals := pyx.GetM(em, "values")
				if vals == nil {
					vals = pyx.M{}
					em["values"] = vals
				}
				vals["quantity"] = decimalString(matched.val)
				bindPendingAnswer(state, em, "quantity")
				if !containsStrL(pyx.ToStrList(pyx.Get(rm, "entityIds")), synthID) {
					rm["entityIds"] = append(pyx.GetL(rm, "entityIds"), synthID)
				}
				rm["inputs"] = pyx.L{pyx.M{"variable": "quantity", "valueSource": "entity", "entityId": synthID, "field": "quantity"}}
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
				if v, ok := vals["quantity"]; !ok || v == nil {
					vals["quantity"] = decimalString(matched.val)
					hydrated++
				} else if f, isFloat := v.(float64); isFloat {
					vals["quantity"] = decimalString(f)
				}
				bindPendingAnswer(state, em, "quantity")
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
					"variable": "quantity", "valueSource": "entity",
					"entityId": pyx.Str(targets[0]), "field": "quantity",
				})
			}
		}
	}
	return hydrated
}
