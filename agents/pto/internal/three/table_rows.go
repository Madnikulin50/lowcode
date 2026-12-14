// Детерминированное восстановление строк ВОР из табличных фактов читателя.
// Локальная модель при копировании 14+ строк в 34-полевую схему пропускает
// позиции, сдвигает objectId и привязывает чужие сущности. Факт читателя уже
// содержит точное наименование, число, единицу и страницу — программа
// восстанавливает пропущенные строки и исправляет ошибочные привязки.
package three

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

var (
	facadeRe       = regexp.MustCompile(`(?i)фасад[а-яё]*\s+в\s+ос[яь]х\s+([а-яёa-z0-9]+(?:\s*[-–—]\s*[а-яёa-z0-9]+)?)`)
	docSHA256Re    = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
	dimParameterRe = regexp.MustCompile(`(?i)(?:^|[^\p{L}])(ширина|шириной|ширину|ширине|высота|высотой|высоту|высоте|толщина|толщиной|толщину|толщине|длина|длиной|длину|длине|диаметр|диаметром|диаметре|радиус|радиусом|радиусе|размер|размеры|размером|размере|схема|схемы|схеме|схему|габарит|габарита|габарите|габариты|траектория|траектории)(?:$|[^\p{L}])`)
	snakeCaseTagRe = regexp.MustCompile(`^[a-z0-9]+(?:_[a-z0-9]+)+$`)
)

func cleanFactObject(obj string) string {
	obj = strings.TrimSpace(obj)
	if docSHA256Re.MatchString(obj) {
		return ""
	}
	return obj
}

func isDesignParameterLabel(stmtName, work string) bool {
	if dimParameterRe.MatchString(stmtName) {
		return true
	}
	w := strings.TrimSpace(work)
	if snakeCaseTagRe.MatchString(w) && !factMatchesWorkLabel(stmtName, w) {
		return true
	}
	return false
}

func stemFactWords(s string) string {
	words := strings.Fields(normalizeFactName(s))
	for i, w := range words {
		r := []rune(w)
		if len(r) > 5 {
			words[i] = string(r[:len(r)-2])
		}
	}
	return strings.Join(words, " ")
}

// factMatchesWorkLabel — мягкое сравнение подписи количества с названием работы:
// читатель может склонять последнее слово («точки подключений» vs «точки подключения»).
func factMatchesWorkLabel(stmtName, work string) bool {
	if factMatchesRowName(stmtName, work) {
		return true
	}
	sn, wn := stemFactWords(stmtName), stemFactWords(work)
	if sn == "" || wn == "" {
		return false
	}
	return sn == wn || (len([]rune(sn)) >= 15 && strings.HasPrefix(wn, sn)) ||
		(len([]rune(wn)) >= 15 && strings.HasPrefix(sn, wn))
}

// parameterFactIsWorkVolume — факты kind=parameter обычно описывают геометрию
// («Ширина габарита: 12,3 м», «сваи диаметром 1,2 м», «опоры № … 19л»), а не объём
// ВОР. Оставляем только те, где число относится к самой работе/дефекту
// («Промывка цоколя … — 93,00 м²», «деформация кладки 5,73 м²»).
func parameterFactIsWorkVolume(fm pyx.M, stmtName string) bool {
	if pyx.GetB(fm, "numberedTable") {
		return true
	}
	if isDesignParameterLabel(stmtName, pyx.GetS(fm, "work")) {
		return false
	}
	work := strings.TrimSpace(pyx.GetS(fm, "work"))
	if work == "" {
		return true
	}
	return factMatchesWorkLabel(stmtName, work)
}

func factDedupKey(f quantityFact) string {
	var pages []string
	for r := range pagesOf(f.refs) {
		pages = append(pages, fmt.Sprintf("%s:%d", r.FileID, r.Page))
	}
	obj := f.object
	if m := factObjectMarkerRe.FindStringSubmatch(obj); m != nil {
		obj = strings.ToLower(m[1])
	}
	return strings.Join([]string{
		normalizeFactName(f.name), normalizeUnit(f.unit), decimalString(f.val),
		f.facade, obj, strings.Join(pages, ","),
	}, "|")
}

func normalizeFacade(s string) string {
	m := facadeRe.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	v := strings.ToLower(strings.ReplaceAll(m[1], "ё", "е"))
	return strings.NewReplacer("–", "-", "—", "-", " ", "").Replace(v)
}

func facadeObjectLabel(facade string) string {
	if facade == "" {
		return ""
	}
	return "Фасад в Осях " + strings.ToUpper(facade)
}

func pageFacadeIndex(prepared []pyx.M) map[pyx.RefKey]string {
	out := map[pyx.RefKey]string{}
	if len(prepared) == 0 || prepared[0] == nil {
		return out
	}
	for _, pAny := range pyx.GetL(prepared[0], "pages") {
		pm, _ := pAny.(pyx.M)
		if pm == nil {
			continue
		}
		if f := normalizeFacade(pyx.GetS(pm, "nativeText")); f != "" {
			out[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = f
		}
	}
	return out
}

func resolveFactFacade(object, stmt string, refs pyx.L, pageFacade map[pyx.RefKey]string) string {
	if f := normalizeFacade(object); f != "" {
		return f
	}
	for _, rAny := range refs {
		rm, _ := rAny.(pyx.M)
		if rm == nil {
			continue
		}
		if f := pageFacade[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}]; f != "" {
			return f
		}
	}
	return normalizeFacade(stmt)
}

type quantityFact struct {
	index         int
	name          string
	stmtName      string
	unit          string
	val           float64
	object        string
	facade        string
	section       string
	refs          pyx.L
	numberedTable bool
}

func parseQuantityFacts(state pyx.M, prepared ...pyx.M) []quantityFact {
	pageFacade := pageFacadeIndex(prepared)
	drawingPages := map[pyx.RefKey]bool{}
	if len(prepared) > 0 && prepared[0] != nil {
		detailRe := regexp.MustCompile(`(?i)конструктивный разрез|колористическое решение`)
		for _, pAny := range pyx.GetL(prepared[0], "pages") {
			pm, _ := pAny.(pyx.M)
			if pm != nil && detailRe.MatchString(pyx.GetS(pm, "nativeText")) {
				drawingPages[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
			}
		}
	}
	out := []quantityFact{}
	seen := map[string]bool{}
	for idx, fAny := range pyx.GetL(state, "assignmentFacts") {
		fm, ok := fAny.(pyx.M)
		if !ok || pyx.GetS(fm, "kind") == "material" || isComposerNoiseFact(fm) {
			continue
		}
		stmt := pyx.GetS(fm, "statement")
		if strings.Contains(stmt, "Колористическое решение") {
			continue
		}
		isParam := strings.EqualFold(pyx.GetS(fm, "kind"), "parameter")
		segs := splitFactStatements(stmt)
		multi := len(segs) > 1
		for _, seg := range segs {
			val, rawUnit, sepIdx, ok := parseFactQuantity(seg)
			if !ok {
				continue
			}
			if u := normalizeUnit(rawUnit); u == "мм" || u == "см" || u == "%" || u == "%." {
				continue
			}
			prefix := strings.TrimSpace(seg[:sepIdx])
			stmtName := strings.TrimSpace(sectionPrefixRe.ReplaceAllString(prefix, ""))
			if isParam && !parameterFactIsWorkVolume(fm, stmtName) {
				continue
			}
			name := ""
			if multi {
				// В составном факте каждая работа имеет собственное наименование
				// до «;», а fact.work — общее («Свайное основание опоры №17п»).
				name = stmtName
			} else {
				name = strings.TrimSpace(pyx.GetS(fm, "work"))
			}
			if normalizeFactName(name) == "" {
				name = stmtName
			}
			obj := cleanFactObject(pyx.GetS(fm, "object"))
			if normalizeFactName(name) == "" {
				name = obj
			}
			if normalizeFactName(name) == "" {
				continue
			}
			section := "Основные работы"
			if ts := strings.TrimSpace(pyx.GetS(fm, "tableSection")); ts != "" {
				section = ts
			} else if m := sectionPrefixRe.FindStringSubmatchIndex(prefix); m != nil {
				section = strings.TrimSpace(prefix[:m[1]-1])
			}
			refs := pyx.GetL(fm, "sourceRefs")
			onDrawing := false
			for r := range pagesOf(refs) {
				if drawingPages[r] {
					onDrawing = true
					break
				}
			}
			if onDrawing && !pyx.GetB(fm, "numberedTable") && prep.IsMaterialName(name) {
				continue
			}
			qf := quantityFact{
				index: idx, name: name, stmtName: stmtName, unit: strings.TrimSpace(rawUnit), val: val,
				object: obj, facade: resolveFactFacade(obj, seg, refs, pageFacade),
				section: section, refs: refs, numberedTable: pyx.GetB(fm, "numberedTable"),
			}
			dk := factDedupKey(qf)
			if seen[dk] {
				continue
			}
			seen[dk] = true
			out = append(out, qf)
		}
	}
	return out
}

func factMatchesRowName(factName, rowName string) bool {
	fn, rn := normalizeFactName(factName), normalizeFactName(rowName)
	if fn == "" || rn == "" {
		return false
	}
	return fn == rn || (len([]rune(fn)) >= 15 && strings.HasPrefix(rn, fn)) ||
		(len([]rune(rn)) >= 15 && strings.HasPrefix(fn, rn)) ||
		(len([]rune(fn)) >= 10 && strings.Contains(rn, fn))
}

func defaultOperationChoice() pyx.M {
	return pyx.M{"id": "OTHER-WORK", "method": "MEASURED-QUANTITY",
		"reason": "Подтверждённое количество из документа", "quantityParameterId": "quantity"}
}

func guessWorkZone(name string) string {
	n := strings.ToLower(name)
	for _, kw := range []string{"цокол", "каркас", "приямк", "кладк", "блоков"} {
		if strings.Contains(n, kw) {
			return "конструктив"
		}
	}
	return "фасад"
}

func tableUnitPattern(unit string) string {
	switch normalizeUnit(unit) {
	case "м²":
		return `(?:м²|м2|m2|²м)`
	case "м³":
		return `(?:м³|м3|m3|³м)`
	case "м.п":
		return `(?:м\.?п\.?|п\.?м\.?|мп)`
	case "шт":
		return `(?:шт\.?|штук\w*)`
	case "компл":
		return `(?:компл\.?)`
	case "смена":
		return `(?:смен[аы]?)`
	default:
		return regexp.QuoteMeta(strings.TrimSpace(unit))
	}
}

// factQuantityOnPages проверяет, что количество из факта действительно есть на
// указанных страницах с читаемым текстом. Геометрически восстановленные строки
// (numberedTable) уже проверены по координатам слов. Если страницы без текста —
// проверку оставляет numericSourceReview (OCR/скан).
func factQuantityOnPages(fact quantityFact, prepared []pyx.M) bool {
	if fact.numberedTable || len(prepared) == 0 || prepared[0] == nil {
		return true
	}
	pages := map[pyx.RefKey]string{}
	for _, pAny := range pyx.GetL(prepared[0], "pages") {
		pm, _ := pAny.(pyx.M)
		if pm == nil {
			continue
		}
		k := pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}
		pages[k] = pyx.GetS(pm, "nativeText") + "\n" + pyx.GetS(pm, "prepText")
	}
	num := regexp.QuoteMeta(decimalString(fact.val))
	if strings.Contains(num, `\.`) {
		num = strings.Replace(num, `\.`, `[.,]`, 1)
	} else {
		num += `(?:[.,]0+)?`
	}
	re := regexp.MustCompile(`(?i)(^|[^\d.,])` + num + `\s*` + tableUnitPattern(fact.unit) + `($|[^\d\w²³.])`)
	reUnitFirst := regexp.MustCompile(`(?i)(^|[^\d\w])` + tableUnitPattern(fact.unit) + `\s+` + num + `($|[^\d.,])`)
	readable := false
	for r := range pagesOf(fact.refs) {
		txt, ok := pages[r]
		if !ok || strings.TrimSpace(txt) == "" {
			continue
		}
		readable = true
		norm := strings.ReplaceAll(txt, "\u00a0", " ")
		if re.MatchString(norm) || reUnitFirst.MatchString(norm) {
			return true
		}
	}
	return !readable
}

func fallbackFactObjectID(state pyx.M, fact quantityFact) string {
	if obj := cleanFactObject(fact.object); obj != "" {
		return obj
	}
	for _, kind := range []string{"object", "object_info"} {
		for _, eAny := range pyx.GetL(state, "entities") {
			if em, ok := eAny.(pyx.M); ok && pyx.GetS(em, "kind") == kind && pyx.GetS(em, "name") != "" {
				return pyx.GetS(em, "name")
			}
		}
	}
	if guessWorkZone(fact.name) == "фасад" {
		return "Фасады"
	}
	return "Основные работы"
}

// clearBogusNormCoverage — прямая табличная позиция ВОР не входит в полную норму
// другой строки: локальный композитор иногда проставляет coveredByNorm=true и
// consumptionNormId="/norm" при catalogueMatch.status="not_found".
func clearBogusNormCoverage(row pyx.M) bool {
	if pyx.GetS(pyx.GetM(row, "operationChoice"), "method") != "MEASURED-QUANTITY" {
		return false
	}
	cm := pyx.GetM(row, "catalogueMatch")
	status := pyx.GetS(cm, "status")
	if status == "matched" || status == "applicable" {
		return false
	}
	changed := false
	if pyx.GetB(row, "coveredByNorm") {
		row["coveredByNorm"] = false
		changed = true
	}
	if pyx.Get(row, "consumptionNormId") != nil {
		row["consumptionNormId"] = nil
		changed = true
	}
	if status == "not_found" || pyx.GetS(cm, "entryId") == "" || pyx.GetS(cm, "reason") == "" {
		row["catalogueMatch"] = pyx.M{"status": "not_applicable", "entryId": nil, "reason": "Прямая табличная позиция документа"}
		changed = true
	}
	return changed
}

// ensureQuantityFactRows — восстанавливает пропущенные табличные строки и
// исправляет привязки/единицы у строк, ошибочно связанных с чужими сущностями.
func ensureQuantityFactRows(state pyx.M, output pyx.M, prepared ...pyx.M) (added, repaired int) {
	facts := parseQuantityFacts(state, prepared...)
	if len(facts) == 0 {
		return 0, 0
	}
	entities := pyx.GetL(state, "entities")
	byID := map[string]pyx.M{}
	for _, eAny := range entities {
		if em, ok := eAny.(pyx.M); ok {
			byID[pyx.GetS(em, "id")] = em
		}
	}
	rows, _ := output["rows"].(pyx.L)
	if rows == nil {
		rows = pyx.L{}
	}
	usedRows := map[int]bool{}
	dropRows := map[int]bool{}
	for ri, rAny := range rows {
		if rm, ok := rAny.(pyx.M); ok {
			if strings.EqualFold(pyx.GetS(rm, "unit"), "unknown") ||
				strings.HasPrefix(pyx.GetS(rm, "name"), "Неизвестные ") {
				dropRows[ri] = true
			}
		}
	}
	for fi, fact := range facts {
		stableID := fmt.Sprintf("fact:f%03d", fi+1)
		objID := fact.object
		if fact.facade != "" {
			objID = facadeObjectLabel(fact.facade)
		}
		if objID == "" {
			objID = fallbackFactObjectID(state, fact)
		}
		if !factQuantityOnPages(fact, prepared) {
			for ri, rAny := range rows {
				if rm, ok := rAny.(pyx.M); ok {
					if pyx.GetS(rm, "id") == stableID || containsStrL(pyx.ToStrList(pyx.Get(rm, "entityIds")), "hydrated:"+stableID) {
						dropRows[ri] = true
					}
				}
			}
			qid := "unverified:" + stableID
			exists := false
			for _, qAny := range pyx.GetL(output, "unknowns") {
				if qm, ok := qAny.(pyx.M); ok && pyx.GetS(qm, "id") == qid {
					exists = true
					break
				}
			}
			if !exists {
				output["unknowns"] = append(pyx.GetL(output, "unknowns"), pyx.M{
					"id": qid, "kind": "engineering", "cause": "missing_source", "effect": "quantity",
					"objectId": objID, "rowIds": pyx.L{}, "parameterBindings": pyx.L{}, "affectedRowsOrOperations": pyx.L{},
					"missingItem":                  "Подтверждённое документом количество для «" + fact.name + "»",
					"reason":                       fmt.Sprintf("Значение %s %s не найдено на указанных страницах документа — позиция не включена в ВОР до подтверждения обмером.", decimalString(fact.val), fact.unit),
					"requestedDocumentOrParameter": "Обмер или ведомость с подтверждённым объёмом работы «" + fact.name + "»",
					"checkedSourceRefs":            fact.refs, "decisionKey": qid,
				})
			}
			continue
		}
		matchIdx := -1
		for ri, rAny := range rows {
			if usedRows[ri] || dropRows[ri] {
				continue
			}
			rm, ok := rAny.(pyx.M)
			if !ok {
				continue
			}
			if fact.facade != "" && pyx.GetS(rm, "id") != stableID {
				rowFacade := normalizeFacade(pyx.GetS(rm, "objectId"))
				if rowFacade == "" {
					rowFacade = normalizeFacade(pyx.GetS(rm, "name"))
				}
				if rowFacade != fact.facade {
					continue
				}
			}
			if !rowMatchesFactObject(fact.object, rm) {
				continue
			}
			if factMatchesRowName(fact.name, pyx.GetS(rm, "name")) ||
				factMatchesRowName(fact.stmtName, pyx.GetS(rm, "name")) ||
				(objID != "" && factMatchesRowName(objID, pyx.GetS(rm, "name"))) {
				if matchIdx == -1 {
					matchIdx = ri
				} else {
					dropRows[ri] = true
				}
			}
		}
		if matchIdx == -1 {
			id := stableID
			synthID := "hydrated:" + id
			zone := guessWorkZone(fact.name)
			rowName, opKey := fact.name, fact.name
			if fact.facade != "" {
				suffix := "фасад в осях " + fact.facade
				if !strings.Contains(strings.ToLower(rowName), suffix) {
					rowName = rowName + " — " + suffix
					opKey = opKey + " (" + suffix + ")"
				}
			} else if obj := strings.TrimSpace(fact.object); obj != "" &&
				strings.Contains(strings.ToLower(obj), "фасад") &&
				!strings.Contains(strings.ToLower(rowName), strings.ToLower(obj)) {
				rowName = rowName + " — " + obj
				opKey = opKey + " (" + obj + ")"
			}
			rows = append(rows, pyx.M{
				"id": id, "name": rowName, "unit": fact.unit, "section": fact.section,
				"objectId": objID, "operationKey": opKey,
				"workZone": zone, "workZoneReason": "Раздел «" + fact.section + "»",
				"conservationKind": "ремонт", "classificationReason": "Табличная позиция документа",
				"entityIds":             pyx.L{synthID},
				"inputs":                pyx.L{pyx.M{"variable": "quantity", "valueSource": "entity", "entityId": synthID, "field": "quantity"}},
				"operationChoice":       defaultOperationChoice(),
				"catalogueMatch":        pyx.M{"status": "not_applicable", "entryId": nil, "reason": "Прямая табличная позиция документа"},
				"catalogueParameterIds": pyx.L{},
				"compositionScope": pyx.M{"objectIds": pyx.L{objID}, "operationKeys": pyx.L{opKey},
					"zoneEntityIds": pyx.L{}, "technologyEntityIds": pyx.L{}, "layerBindings": pyx.L{}, "consumptionBasis": "per_cycle"},
				"sourceRefs": fact.refs, "technologyBasis": pyx.L{}, "technologyNote": "",
				"constraintRefs": pyx.L{}, "remarkIds": pyx.L{}, "ruleRefs": pyx.L{"ENG-SOURCE", "ENG-MEASUREMENT"},
				"internetFindingIds": pyx.L{}, "objectProvisionIds": pyx.L{},
				"note": "Восстановлено программно из таблицы документа", "calculationChain": nil,
				"customFormula": nil, "consumptionNormId": nil, "projectQuantityBinding": nil,
				"designerApprovalRef": nil, "requiresDesignerApproval": false,
				"forbiddenForHeritage": false, "coveredByNorm": false,
			})
			usedRows[len(rows)-1] = true
			added++
			continue
		}
		usedRows[matchIdx] = true
		row := rows[matchIdx].(pyx.M)
		changed := false
		if pyx.GetS(row, "id") != stableID {
			row["id"] = stableID
			changed = true
		}
		// Единица из таблицы — первична, если модель записала другую.
		if normalizeUnit(pyx.GetS(row, "unit")) != normalizeUnit(fact.unit) {
			row["unit"] = fact.unit
			changed = true
		}
		if objID != "" && pyx.GetS(row, "objectId") != objID {
			row["objectId"] = objID
			changed = true
		}
		if fact.facade != "" {
			suffix := "фасад в осях " + fact.facade
			if !strings.Contains(strings.ToLower(pyx.GetS(row, "name")), suffix) {
				row["name"] = pyx.GetS(row, "name") + " — " + suffix
				changed = true
			}
			if cs := pyx.GetM(row, "compositionScope"); cs != nil {
				cs["objectIds"] = pyx.L{objID}
			}
		}
		if pyx.GetS(row, "operationKey") == "" {
			row["operationKey"] = fact.name
			changed = true
		}
		if fact.facade != "" {
			opKey := pyx.GetS(row, "operationKey")
			if !strings.Contains(strings.ToLower(opKey), "фасад в осях "+fact.facade) {
				opKey = opKey + " (фасад в осях " + fact.facade + ")"
				row["operationKey"] = opKey
				changed = true
			}
			if cs := pyx.GetM(row, "compositionScope"); cs != nil {
				cs["operationKeys"] = pyx.L{opKey}
			}
		}
		if len(pyx.GetL(row, "ruleRefs")) == 0 {
			row["ruleRefs"] = pyx.L{"ENG-SOURCE", "ENG-MEASUREMENT"}
			changed = true
		}
		if pyx.GetS(pyx.GetM(row, "catalogueMatch"), "reason") == "" {
			cm := pyx.GetM(row, "catalogueMatch")
			if cm == nil {
				cm = pyx.M{"status": "not_applicable", "entryId": nil}
				row["catalogueMatch"] = cm
			}
			cm["reason"] = "Табличная позиция документа"
			changed = true
		}
		if note := strings.TrimSpace(pyx.Str(pyx.Get(row, "technologyNote"))); note != "" &&
			note != "Не указано" && note != "-" && note != "—" && len(pyx.GetL(row, "technologyBasis")) == 0 {
			row["technologyBasis"] = pyx.DeepCopy(pyx.Get(row, "sourceRefs"))
			changed = true
		}
		// Проверяем, что строка привязана к сущности именно этой работы,
		// а не к случайной сущности из списка clarifications.
		boundOK := false
		for _, iAny := range pyx.GetL(row, "inputs") {
			im, ok := iAny.(pyx.M)
			if !ok || pyx.GetS(im, "field") != "quantity" {
				continue
			}
			em := byID[pyx.GetS(im, "entityId")]
			if em == nil {
				continue
			}
			if factMatchesRowName(fact.name, pyx.GetS(em, "name")) ||
				(fact.object != "" && factMatchesRowName(fact.object, pyx.GetS(em, "name"))) {
				boundOK = true
			}
		}
		if !boundOK {
			synthID := "hydrated:" + stableID
			row["entityIds"] = pyx.L{synthID}
			row["inputs"] = pyx.L{pyx.M{"variable": "quantity", "valueSource": "entity", "entityId": synthID, "field": "quantity"}}
			row["calculationChain"] = nil
			changed = true
		}
		choice := pyx.GetM(row, "operationChoice")
		method := pyx.GetS(choice, "method")
		if choice == nil || (method != "MEASURED-QUANTITY" && !strings.HasPrefix(method, "direct")) {
			choice = defaultOperationChoice()
			row["operationChoice"] = choice
			changed = true
		}
		if pyx.GetS(choice, "method") == "MEASURED-QUANTITY" {
			if inputs, ok := row["inputs"].(pyx.L); ok && len(inputs) == 1 {
				if im, ok := inputs[0].(pyx.M); ok && pyx.GetS(im, "variable") != "quantity" {
					cp := pyx.DeepCopyM(im)
					cp["variable"] = "quantity"
					row["inputs"] = pyx.L{cp}
					changed = true
				}
			}
			if pyx.GetS(choice, "quantityParameterId") != "quantity" {
				cp := pyx.DeepCopyM(choice)
				cp["quantityParameterId"] = "quantity"
				row["operationChoice"] = cp
				changed = true
			}
		}
		if oid := pyx.GetS(row, "objectId"); oid != "" {
			scope := pyx.GetM(row, "compositionScope")
			if scope == nil {
				scope = pyx.M{}
				row["compositionScope"] = scope
			}
			scope["objectIds"] = pyx.L{oid}
			scope["operationKeys"] = pyx.L{pyx.GetS(row, "operationKey")}
		}
		if clearBogusNormCoverage(row) {
			changed = true
		}
		if changed {
			repaired++
		}
	}
	if len(dropRows) > 0 {
		kept := pyx.L{}
		for ri, rAny := range rows {
			if !dropRows[ri] {
				kept = append(kept, rAny)
			}
		}
		rows = kept
	}
	output["rows"] = rows
	if mats, ok := output["materials"].(pyx.L); ok && len(mats) > 0 {
		keptM := pyx.L{}
		for _, mAny := range mats {
			mm, ok := mAny.(pyx.M)
			if !ok {
				continue
			}
			if strings.EqualFold(pyx.GetS(mm, "unit"), "unknown") || strings.HasPrefix(pyx.GetS(mm, "name"), "Неизвестные ") {
				continue
			}
			if isMoneyUnit(pyx.GetS(mm, "unit")) {
				continue
			}
			if pyx.Get(mm, "calculationChain") == nil && pyx.GetS(pyx.GetM(mm, "catalogueMatch"), "status") != "matched" {
				inputs := pyx.GetL(mm, "inputs")
				allUnknown := len(inputs) > 0
				for _, iAny := range inputs {
					if im, ok := iAny.(pyx.M); !ok || pyx.GetS(im, "valueSource") != "unknown" {
						allUnknown = false
						break
					}
				}
				if allUnknown {
					continue
				}
			}
			choice := pyx.GetM(mm, "operationChoice")
			if pyx.GetS(choice, "method") == "MEASURED-QUANTITY" || strings.HasPrefix(pyx.GetS(choice, "method"), "direct") {
				cp := pyx.DeepCopyM(mm)
				cp["operationChoice"] = pyx.M{"id": "OTHER-MATERIAL", "method": "MEASURED-QUANTITY",
					"reason": "Подтверждённое количество из документа", "quantityParameterId": "quantity"}
				if inputs, ok := cp["inputs"].(pyx.L); ok && len(inputs) == 1 {
					if im, ok := inputs[0].(pyx.M); ok {
						ic := pyx.DeepCopyM(im)
						ic["variable"] = "quantity"
						cp["inputs"] = pyx.L{ic}
					}
				}
				mm = cp
			}
			keptM = append(keptM, mm)
		}
		output["materials"] = keptM
	}
	return added, repaired
}
