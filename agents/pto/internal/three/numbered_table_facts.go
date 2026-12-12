package three

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"regexp"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

var (
	tablePageHintRe   = regexp.MustCompile(`(?i)ведомост|наименование\s+работ|столбец\s+«(?:площадь|кол-во)`)
	cartogramPageRe   = regexp.MustCompile(`(?i)картограмма\s+дефектов`)
	legendPageRe      = regexp.MustCompile(`(?i)условные\s+обозначения`)
	repairWorkTableRe = regexp.MustCompile(`(?i)ведомость\s+ремонтных\s+работ`)
)

func preparedPage(prepared pyx.M, key pyx.RefKey) pyx.M {
	for _, pAny := range pyx.GetL(prepared, "pages") {
		if pm, ok := pAny.(pyx.M); ok && pm != nil &&
			pyx.GetS(pm, "fileId") == key.FileID && pyx.Num(pyx.Get(pm, "page")) == key.Page {
			return pm
		}
	}
	return nil
}

// ensureNumberedTableFacts — заменяет факты читателя с табличных страниц на
// геометрически восстановленные нумерованные строки (pdftotext -bbox-layout).
// На многострочных таблицах САПР линейный поток перемешивает ячейки, и модель
// сдвигает количества между соседними работами; координаты слов дают точную
// пару «наименование ↔ количество» без вызова модели.
func ensureNumberedTableFacts(state pyx.M, prepared pyx.M, loadBlob func(pageID string) ([]byte, error)) (replacedPages, addedFacts int) {
	if loadBlob == nil {
		return 0, 0
	}
	factPages := map[pyx.RefKey]int{}
	for _, fAny := range pyx.GetL(state, "assignmentFacts") {
		fm, _ := fAny.(pyx.M)
		if fm == nil {
			continue
		}
		for r := range pagesOf(pyx.GetL(fm, "sourceRefs")) {
			factPages[r]++
		}
	}
	type pageTable struct {
		key       pyx.RefKey
		pageID    string
		pdfSHA    string
		objName   string
		cartogram bool
	}
	var candidates []pageTable
	for _, pAny := range pyx.GetL(prepared, "pages") {
		pm, _ := pAny.(pyx.M)
		if pm == nil {
			continue
		}
		key := pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}
		native := pyx.GetS(pm, "nativeText")
		isCartogram := cartogramPageRe.MatchString(native) && legendPageRe.MatchString(native)
		hint := isCartogram || tablePageHintRe.MatchString(native) || factPages[key] >= 3
		if !hint {
			continue
		}
		obj := ""
		if regexp.MustCompile(`(?i)фасад`).MatchString(native) {
			obj = "Фасады"
		} else if regexp.MustCompile(`(?i)приямк`).MatchString(native) {
			obj = "Приямок"
		}
		candidates = append(candidates, pageTable{
			key: key, pageID: pyx.GetS(pm, "id"), pdfSHA: pyx.GetS(pm, "pagePdfSha256"), objName: obj, cartogram: isCartogram,
		})
	}
	if len(candidates) == 0 {
		return 0, 0
	}
	replaced := map[pyx.RefKey]bool{}
	newFacts := pyx.L{}
	for _, cand := range candidates {
		raw, err := loadBlob(cand.pageID)
		if err != nil || len(raw) == 0 {
			continue
		}
		if cand.pdfSHA != "" {
			sum := sha256.Sum256(raw)
			if hex.EncodeToString(sum[:]) != cand.pdfSHA {
				continue
			}
		}
		kind := "work"
		section := "Ведомость ремонтных работ"
		var rows []prep.NumberedRow
		if cand.cartogram {
			rows = prep.ExtractCartogramLegendRows(raw)
			section = "Картограмма дефектов"
		} else {
			rows = prep.ExtractNumberedTableRows(raw)
			if len(rows) < 3 {
				continue
			}
			// Заголовок «Ведомость ремонтных работ» задаёт работы, даже если
			// строки названы по материалу/конструкции («Кирпич М150», «Труба 40х40»).
			if !repairWorkTableRe.MatchString(pyx.GetS(preparedPage(prepared, cand.key), "nativeText")) && prep.LooksLikeMaterialRows(rows) {
				kind = "material"
				section = "Ведомость материалов"
			}
		}
		if len(rows) == 0 {
			continue
		}
		replaced[cand.key] = true
		replacedPages++
		for _, r := range rows {
			stmt := r.Statement
			if cand.objName != "" {
				stmt = cand.objName + ": " + stmt
			}
			newFacts = append(newFacts, pyx.M{
				"kind": kind, "work": r.Name, "object": cand.objName,
				"statement":       stmt,
				"sourceRefs":      pyx.L{pyx.M{"fileId": cand.key.FileID, "page": cand.key.Page, "region": nil}},
				"drawingHints":    pyx.L{},
				"tableSection":    section,
				"numberedTable":   true,
				"cartogramLegend": cand.cartogram,
			})
			addedFacts++
		}
	}
	if len(replaced) == 0 {
		return 0, 0
	}
	keptFacts := pyx.L{}
	for _, fAny := range pyx.GetL(state, "assignmentFacts") {
		fm, _ := fAny.(pyx.M)
		if fm == nil {
			continue
		}
		drop := false
		for r := range pagesOf(pyx.GetL(fm, "sourceRefs")) {
			if replaced[r] {
				drop = true
				break
			}
		}
		if !drop {
			keptFacts = append(keptFacts, fm)
		}
	}
	state["assignmentFacts"] = append(keptFacts, newFacts...)
	keptEntities := pyx.L{}
	for _, eAny := range pyx.GetL(state, "entities") {
		em, _ := eAny.(pyx.M)
		if em == nil {
			continue
		}
		refs := pagesOf(pyx.GetL(em, "sourceRefs"))
		onlyReplaced := len(refs) > 0
		for r := range refs {
			if !replaced[r] {
				onlyReplaced = false
				break
			}
		}
		kind := pyx.GetS(em, "kind")
		if onlyReplaced && kind != "object_info" && kind != "document" && kind != "technology" {
			continue
		}
		keptEntities = append(keptEntities, em)
	}
	state["entities"] = keptEntities
	log.Printf("numbered tables: replaced %d page(s), extracted %d exact rows", replacedPages, addedFacts)
	return replacedPages, addedFacts
}

func isComposerNoiseFact(fm pyx.M) bool {
	if fm == nil {
		return true
	}
	kind := strings.ToLower(pyx.GetS(fm, "kind"))
	work := strings.ToLower(strings.TrimSpace(pyx.GetS(fm, "work")))
	stmt := strings.TrimSpace(pyx.GetS(fm, "statement"))
	if kind == "header_info" || strings.HasPrefix(work, "header_info") {
		return true
	}
	for _, col := range []string{"столбец «Масштаб»", "столбец «Лист»", "столбец «Отметка»", "столбец «Обозначение»", "столбец «Кол.»"} {
		if strings.Contains(stmt, col) {
			return true
		}
	}
	if normalizeFacade(pyx.GetS(fm, "work")) != "" {
		lowStmt := strings.ToLower(stmt)
		if strings.TrimSpace(stmt) == strings.TrimSpace(pyx.GetS(fm, "work")) ||
			strings.HasPrefix(lowStmt, "масштаб ") || strings.HasPrefix(lowStmt, "отметка ") {
			return true
		}
	}
	for _, prefix := range []string{
		"инв. №", "взам. инв", "лист", "формат", "шифр", "масштаб", "стадия",
		"разраб.", "гап", "гип", "подпись", "согласовано", "редактирование технического задания",
		"анализ состояния", "оформление картограммы", "картографирование дефектов",
		"очистка и уборка инструментов", "фасадная работа: обмеры",
	} {
		if strings.HasPrefix(work, prefix) {
			return true
		}
	}
	for _, prefix := range []string{
		"Инв. №", "Взам. инв", "Лист:", "Лист ", "Формат ", "Шифр", "Масштаб ",
		"Стадия ", "Разраб.", "ГАП ", "ГИП ", "Подпись и дата", "Согласовано",
	} {
		if strings.HasPrefix(stmt, prefix) {
			return true
		}
	}
	if strings.Contains(stmt, "(наименование работы из контекста цветовой схемы)") {
		return true
	}
	return false
}

// composerRelevantFacts — факты для LLM-композитора: только осмысленные работы
// БЕЗ явного количества (для них нужно честно запросить объём у инженера).
// Количественные факты уже превращаются в точные строки ВОР детерминированно
// (ensureNumberedTableFacts + ensureQuantityFactRows) — передавать их в модель
// означает платить десятки минут CPU за сдвинутые количества и галлюцинации.
func composerRelevantFacts(facts pyx.L) pyx.L {
	out := pyx.L{}
	seen := map[string]bool{}
	for _, fAny := range facts {
		fm, _ := fAny.(pyx.M)
		if fm == nil || isComposerNoiseFact(fm) || pyx.GetS(fm, "kind") != "work" {
			continue
		}
		if _, _, _, ok := parseFactQuantity(pyx.GetS(fm, "statement")); ok {
			continue
		}
		key := normalizeFactName(pyx.GetS(fm, "work"))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, fm)
	}
	return out
}
