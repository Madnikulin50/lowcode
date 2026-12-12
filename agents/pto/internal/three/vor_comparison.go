package three

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/xlsx"
)

// ComparisonFile — эталонный файл комплекта (ВОР/ЛСР заказчика) для сверки.
type ComparisonFile struct {
	Name string
	Data []byte
}

type customerVorPos struct {
	Pos, Name, Unit, Basis, Note, Section string
	Qty                                   float64
	Calculated                            bool
}

type cartogramCell struct {
	Page int
	Name string
	Unit string
	Qty  float64
}

var (
	customerPosRe  = regexp.MustCompile(`^(\d+\.\d+(?:\.\d+)?)(\*)?$`)
	cartogramPgRe  = regexp.MustCompile(`(?i)(?:стр\.?|л\.?)\s*(\d+)`)
	nonWordSplitRe = regexp.MustCompile(`[^а-яёa-z0-9]+`)
)

// AttachVorComparison — сверяет рассчитанную ВОР с листами «ВОР» и
// «Картограммы дефектов» приложенного XLSX заказчика. Числа не переносятся
// из эталона в расчёт: фиксируется только факт совпадения или расхождения.
func AttachVorComparison(result pyx.M, files []ComparisonFile) {
	for _, f := range files {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".xlsx") || len(f.Data) == 0 {
			continue
		}
		sheets, err := xlsx.ReadSheets(f.Data)
		if err != nil || len(sheets) == 0 {
			continue
		}
		vorSheet := findVorSheet(sheets)
		if vorSheet == nil {
			continue
		}
		positions := parseCustomerVorSheet(vorSheet)
		cartCells := parseCartogramSheet(findCartogramSheet(sheets))
		if len(positions) == 0 && len(cartCells) == 0 {
			continue
		}
		compareRowsWithCustomerVor(result, f.Name, positions, cartCells)
		return
	}
}

func findVorSheet(sheets map[string]xlsx.SheetGrid) xlsx.SheetGrid {
	for name, sh := range sheets {
		if strings.EqualFold(strings.TrimSpace(name), "вор") {
			return sh
		}
	}
	for name, sh := range sheets {
		if strings.Contains(strings.ToLower(name), "вор") && !strings.Contains(strings.ToLower(name), "сверка") {
			return sh
		}
	}
	return nil
}

func findCartogramSheet(sheets map[string]xlsx.SheetGrid) xlsx.SheetGrid {
	for name, sh := range sheets {
		if strings.Contains(strings.ToLower(name), "картограмм") {
			return sh
		}
	}
	return nil
}

func sortedRowIdx(sh xlsx.SheetGrid) []int {
	idx := make([]int, 0, len(sh))
	for r := range sh {
		idx = append(idx, r)
	}
	sort.Ints(idx)
	return idx
}

func parseCustomerVorSheet(sh xlsx.SheetGrid) []customerVorPos {
	if sh == nil {
		return nil
	}
	var out []customerVorPos
	section := ""
	for _, ri := range sortedRowIdx(sh) {
		row := sh[ri]
		a := strings.TrimSpace(row[0])
		if strings.HasPrefix(strings.ToLower(a), "раздел ") {
			section = a
			continue
		}
		m := customerPosRe.FindStringSubmatch(a)
		if m == nil {
			continue
		}
		qty, ok := parseLooseNumber(row[4])
		if !ok || strings.TrimSpace(row[1]) == "" {
			continue
		}
		out = append(out, customerVorPos{
			Pos: m[1], Calculated: m[2] == "*", Section: section,
			Name: strings.TrimSpace(row[1]), Unit: strings.TrimSpace(row[3]), Qty: qty,
			Basis: strings.TrimSpace(row[5]), Note: strings.TrimSpace(row[6]),
		})
	}
	return out
}

func parseCartogramSheet(sh xlsx.SheetGrid) []cartogramCell {
	if sh == nil {
		return nil
	}
	var colPage map[int]int
	var out []cartogramCell
	for _, ri := range sortedRowIdx(sh) {
		row := sh[ri]
		if colPage == nil {
			found := map[int]int{}
			for ci, h := range row {
				if m := cartogramPgRe.FindStringSubmatch(h); m != nil && (strings.Contains(strings.ToLower(h), "фасад") || strings.Contains(strings.ToLower(h), "периметр")) {
					if pg, err := strconv.Atoi(m[1]); err == nil {
						found[ci] = pg
					}
				}
			}
			// Заголовок таблицы содержит ≥2 колонок фасадов/периметра; строка
			// названия листа («…по фасадам, стр. 104–108») заголовком не является.
			if len(found) >= 2 {
				colPage = found
			}
			continue
		}
		if _, err := strconv.Atoi(strings.TrimSpace(row[0])); err != nil {
			continue
		}
		name, unit := strings.TrimSpace(row[1]), strings.TrimSpace(row[2])
		if name == "" {
			continue
		}
		for ci, pg := range colPage {
			if q, ok := parseLooseNumber(row[ci]); ok {
				out = append(out, cartogramCell{Page: pg, Name: name, Unit: unit, Qty: q})
			}
		}
	}
	return out
}

func parseLooseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	s = strings.NewReplacer("\u00a0", "", " ", "", ",", ".").Replace(s)
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

var comparisonSynonyms = map[string][]string{
	"кладка":          {"кирпич", "кладк"},
	"кирпич":          {"кладк", "кирпич"},
	"оштукатуривание": {"штукатур", "раствор", "выравниван"},
	"штукатурный":     {"оштукатуриван", "штукатур", "раствор"},
	"армирование":     {"армирующ", "сетк", "армирован"},
	"армирующая":      {"армирован", "сетк"},
	"каркас":          {"труб", "каркас"},
	"труба":           {"каркас", "труб"},
	"фартук":          {"листов", "лист", "фартук"},
	"листовой":        {"фартук", "листов", "металл"},
	"покрытие":        {"поликарбонат", "покрыти"},
	"поликарбонат":    {"покрыти", "поликарбонат"},
	"окраска":         {"покраска", "окраск", "грунтовка"},
	"покраска":        {"окраска", "покраск", "грунтовка"},
	"демонтаж":        {"выборка", "демонтаж", "мощени"},
	"выборка":         {"демонтаж", "выборк", "мощени"},
	"столярных":       {"оконн", "столярн"},
	"оконных":         {"столярн", "оконн"},
}

func comparisonTokens(s string) (base, expanded map[string]bool) {
	s = strings.ToLower(strings.ReplaceAll(s, "ё", "е"))
	base, expanded = map[string]bool{}, map[string]bool{}
	for _, tok := range nonWordSplitRe.Split(s, -1) {
		if len([]rune(tok)) < 4 {
			continue
		}
		base[tok] = true
		expanded[tok] = true
		for key, syns := range comparisonSynonyms {
			if strings.HasPrefix(tok, key) {
				for _, syn := range syns {
					expanded["~"+syn] = true
				}
			}
		}
	}
	return base, expanded
}

func tokenMatch(a, b string) bool {
	a, b = strings.TrimPrefix(a, "~"), strings.TrimPrefix(b, "~")
	if a == b {
		return true
	}
	ra, rb := []rune(a), []rune(b)
	if len(ra) >= 9 && len(rb) >= 9 && string(ra[:8]) == string(rb[:8]) {
		return true
	}
	return len(ra) >= 5 && len(rb) >= 5 && (strings.HasPrefix(a, b) || strings.HasPrefix(b, a))
}

func nameSimilarity(a, b string) float64 {
	ba, ea := comparisonTokens(a)
	bb, eb := comparisonTokens(b)
	if len(ba) == 0 || len(bb) == 0 {
		return 0
	}
	matched := 0
	used := map[string]bool{}
	for x := range ba {
		for y := range eb {
			if !used[y] && tokenMatch(x, y) {
				matched++
				used[y] = true
				break
			}
		}
	}
	for x := range ea {
		if strings.HasPrefix(x, "~") {
			for y := range bb {
				if !used[y] && tokenMatch(x, y) {
					matched++
					used[y] = true
					break
				}
			}
		}
	}
	den := len(ba)
	if len(bb) < den {
		den = len(bb)
	}
	if matched > den {
		matched = den
	}
	return float64(matched) / float64(den)
}

func sameComparisonUnit(a, b string) bool {
	return normalizeUnit(a) == normalizeUnit(b)
}

func compareRowsWithCustomerVor(result pyx.M, sourceFile string, positions []customerVorPos, cartCells []cartogramCell) {
	rows := pyx.GetL(result, "rows")
	matchedRow := map[int]bool{}
	matchedPos := map[int]bool{}
	items := pyx.L{}
	matched, mismatches := 0, 0
	var missing []pyx.M

	type pair struct {
		pi, ri int
		score  float64
	}
	var pairs []pair
	candsByPos := map[int][]pair{}
	for pi, pos := range positions {
		tol := 0.005
		if pos.Qty*0.0005 > tol {
			tol = pos.Qty * 0.0005
		}
		for ri, rAny := range rows {
			rm, _ := rAny.(pyx.M)
			if rm == nil || rm["quantity"] == nil || !sameComparisonUnit(pyx.GetS(rm, "unit"), pos.Unit) {
				continue
			}
			sim := nameSimilarity(pos.Name, pyx.GetS(rm, "name"))
			if sim >= 0.45 {
				c := pair{pi: pi, ri: ri, score: sim}
				candsByPos[pi] = append(candsByPos[pi], c)
				if sim >= 0.55 && absF(comparisonQty(rm["quantity"])-pos.Qty) <= tol {
					pairs = append(pairs, c)
				}
			}
		}
		sort.Slice(candsByPos[pi], func(i, j int) bool {
			if candsByPos[pi][i].score != candsByPos[pi][j].score {
				return candsByPos[pi][i].score > candsByPos[pi][j].score
			}
			return candsByPos[pi][i].ri < candsByPos[pi][j].ri
		})
	}
	// Глобально закрепляем самые сильные пары «позиция ↔ строка», чтобы позиция
	// с тем же числом (2.1 расчистка 4,44 м²) не перехватывала строку 2.2.
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].score != pairs[j].score {
			return pairs[i].score > pairs[j].score
		}
		if pairs[i].pi != pairs[j].pi {
			return pairs[i].pi < pairs[j].pi
		}
		return pairs[i].ri < pairs[j].ri
	})
	for _, p := range pairs {
		if matchedPos[p.pi] || matchedRow[p.ri] {
			continue
		}
		matchedPos[p.pi] = true
		matchedRow[p.ri] = true
	}

	for pi, pos := range positions {
		candidates := candsByPos[pi]
		tol := 0.005
		if pos.Qty*0.0005 > tol {
			tol = pos.Qty * 0.0005
		}
		status, note := "", ""
		var matchedIDs pyx.L
		ourQty := 0.0
		if matchedPos[pi] {
			for _, c := range candidates {
				if matchedRow[c.ri] {
					rm := rows[c.ri].(pyx.M)
					q := comparisonQty(rm["quantity"])
					if absF(q-pos.Qty) <= tol {
						status = "matched"
						matchedIDs = pyx.L{pyx.GetS(rm, "id")}
						ourQty = q
						break
					}
				}
			}
		}
		if status == "" && len(candidates) > 1 {
			sum := 0.0
			var ids pyx.L
			var idxs []int
			for _, c := range candidates {
				if matchedRow[c.ri] {
					continue
				}
				rm := rows[c.ri].(pyx.M)
				sum += comparisonQty(rm["quantity"])
				ids = append(ids, pyx.GetS(rm, "id"))
				idxs = append(idxs, c.ri)
			}
			if len(idxs) > 1 && absF(sum-pos.Qty) <= tol {
				status = "matched_sum"
				for _, ix := range idxs {
					matchedRow[ix] = true
				}
				matchedIDs = ids
				ourQty = sum
				note = "Количество совпадает суммой по фасадам"
			}
		}
		if status == "" {
			for _, c := range candidates {
				if matchedRow[c.ri] || c.score < 0.65 {
					continue
				}
				status = "quantity_mismatch"
				best := rows[c.ri].(pyx.M)
				ourQty = comparisonQty(best["quantity"])
				matchedIDs = pyx.L{pyx.GetS(best, "id")}
				note = fmt.Sprintf("В ВОР заказчика %s %s, в расчёте %s %s", decimalString(pos.Qty), pos.Unit, decimalString(ourQty), pyx.GetS(best, "unit"))
				break
			}
		}
		if status == "" {
			if pos.Calculated {
				status = "customer_calculated"
				note = "Расчётная позиция сметчика (*): в графической ВОР ПД отдельной строкой не выделена"
			} else {
				status = "missing_in_vor"
				note = "Позиция ВОР заказчика не найдена в рассчитанной ВОР"
			}
			missing = append(missing, pyx.M{"pos": pos.Pos, "name": pos.Name, "unit": pos.Unit, "quantity": decimalString(pos.Qty), "calculated": pos.Calculated, "note": note})
		} else if status == "matched" || status == "matched_sum" {
			matched++
		} else {
			mismatches++
		}
		for _, idAny := range matchedIDs {
			for _, rAny := range rows {
				rm := rAny.(pyx.M)
				if pyx.GetS(rm, "id") == pyx.Str(idAny) {
					label := "Совпадает с ВОР заказчика (п. " + pos.Pos + ")"
					if status == "quantity_mismatch" {
						label = "Расхождение с ВОР заказчика (п. " + pos.Pos + ")"
					}
					rm["comparison"] = pyx.M{"status": status, "customerPos": pos.Pos, "label": label}
				}
			}
		}
		items = append(items, pyx.M{
			"pos": pos.Pos, "section": pos.Section, "name": pos.Name, "unit": pos.Unit,
			"customerQty": decimalString(pos.Qty), "ourQty": decimalString(ourQty),
			"calculated": pos.Calculated, "status": status, "rowIds": matchedIDs,
			"basis": pos.Basis, "note": note,
		})
	}

	cartMatched := 0
	for ri, rAny := range rows {
		if matchedRow[ri] {
			continue
		}
		rm, _ := rAny.(pyx.M)
		if rm == nil {
			continue
		}
		q := comparisonQty(rm["quantity"])
		unit := pyx.GetS(rm, "unit")
		pages := pagesOf(pyx.GetL(rm, "sourceRefs"))
		found := false
		for _, cc := range cartCells {
			pageHit := false
			for r := range pages {
				if r.Page == int64(cc.Page) {
					pageHit = true
					break
				}
			}
			if pageHit && absF(cc.Qty-q) <= 0.005 && sameComparisonUnit(cc.Unit, unit) {
				found = true
				break
			}
		}
		if found {
			cartMatched++
			rm["comparison"] = pyx.M{"status": "confirmed_by_cartogram", "label": "Дефект картограммы ПД — совпадает с XLSX"}
		} else {
			rm["comparison"] = pyx.M{"status": "not_in_customer_vor", "label": "Нет в ВОР заказчика (дополнительная позиция ПД)"}
		}
	}
	// Ячейки картограмм XLSX, не вошедшие в нашу ВОР.
	var missingCart []pyx.M
	for _, cc := range cartCells {
		found := false
		for _, rAny := range rows {
			rm, _ := rAny.(pyx.M)
			if rm == nil || rm["quantity"] == nil {
				continue
			}
			for r := range pagesOf(pyx.GetL(rm, "sourceRefs")) {
				if pyx.Num(r.Page) == pyx.Num(cc.Page) && absF(comparisonQty(rm["quantity"])-cc.Qty) <= 0.005 && sameComparisonUnit(pyx.GetS(rm, "unit"), cc.Unit) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			missingCart = append(missingCart, pyx.M{"page": cc.Page, "name": cc.Name, "unit": cc.Unit, "quantity": decimalString(cc.Qty)})
		}
	}

	summary := fmt.Sprintf("Сверка с ВОР заказчика (%s): совпало %d из %d позиций", sourceFile, matched, len(positions))
	if mismatches > 0 {
		summary += fmt.Sprintf(", расхождений по количеству: %d", mismatches)
	}
	if len(missing) > 0 {
		summary += fmt.Sprintf(", не вошло позиций заказчика: %d (из них расчётных сметчика «*»: %d)", len(missing), countCalculated(missing))
	}
	if len(cartCells) > 0 {
		summary += fmt.Sprintf("; картограммы дефектов: %d/%d ячеек совпадают", len(cartCells)-len(missingCart), len(cartCells))
	}
	summary += "."
	result["vorComparison"] = pyx.M{
		"sourceFile":            sourceFile,
		"customerPositions":     int64(len(positions)),
		"matched":               int64(matched),
		"quantityMismatches":    int64(mismatches),
		"missingInVor":          missing,
		"cartogramCells":        int64(len(cartCells)),
		"cartogramMatched":      int64(len(cartCells) - len(missingCart)),
		"missingCartogramCells": missingCart,
		"items":                 items,
		"summary":               summary,
	}
}

func countCalculated(items []pyx.M) int {
	n := 0
	for _, m := range items {
		if pyx.GetB(m, "calculated") {
			n++
		}
	}
	return n
}

func comparisonQty(v any) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(pyx.Str(v)), 64)
	return f
}
