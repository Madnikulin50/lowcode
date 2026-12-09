// Чистка извлечённого текста до отправки в модель: колонтитулы, номера
// страниц, повторы. Консервативно — строки с числовой нагрузкой (таблицы)
// и длинные строки не трогаем: мусор только сокращает контекст, данные
// не теряем.
package prep

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

var (
	// Всегда мусор (проверяется по нормализованной строке).
	noiseLinePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^(стр|страница|лист|page)\.?\s*\d+(\s*(из|of)\s*\d+)?$`),
		regexp.MustCompile(`^\d+$`),
		regexp.MustCompile(`^[-–—_=.]{2,}$`),
	}
	// Коммерческо-юридический мусор, не связанный с задачами ПТО
	// (ВОР строится из работ/количеств/цен; условия оплаты, гарантии,
	// реквизиты, подписи строками ВОР быть не могут). Якорные префиксы,
	// короткие строки с малой числовой нагрузкой — данные таблиц не
	// затрагиваются.
	nonPtoLinePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^(аванс|оплат|условия\s+оплаты|гаранти|договор|срок\s+выполнения|сроки\s+выполнения)`),
		regexp.MustCompile(`(?i)^(банк|бик|инн|кпп|огрн|р/с|к/с|реквизит|юридическ|расчетный\s+счет)`),
		regexp.MustCompile(`(?i)^(подпис|директор|генеральный|исполнитель|заказчик|тел(ефон)?\.?|e-?mail|www\.|http)`),
	}
	nonPtoLineMaxRunes  = 100
	nonPtoLineMaxDigits = 3
	noiseLineMaxRunes   = 80
)

// normalizeLine — ключ для сравнения строк (без влияния на исходный текст).
func normalizeLine(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

// isNoiseLine — всегда-мусорные паттерны (номера страниц, разделители).
func isNoiseLine(normalized string) bool {
	if normalized == "" {
		return true
	}
	for _, re := range noiseLinePatterns {
		if re.MatchString(normalized) {
			return true
		}
	}
	return false
}

// isRepeatingCandidate — короткая строка без числовой нагрузки: кандидат в
// колонтитулы. Строки с ≥2 цифрами — данные таблиц (цены, количества).
func isRepeatingCandidate(normalized string) bool {
	n := utf8.RuneCountInString(normalized)
	if n == 0 || n > noiseLineMaxRunes {
		return false
	}
	digits := 0
	for _, r := range normalized {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits < 2
}

// isNonPtoLine — коммерческо-юридический мусор (условия, реквизиты,
// подписи): для ВОР бесполезен. Якорные префиксы + малый вес цифр —
// строки работ («Доставка материалов: 2 шт») не попадают под префиксы,
// табличные строки с ценами не попадают под лимит цифр.
func isNonPtoLine(normalized string) bool {
	n := utf8.RuneCountInString(normalized)
	if n == 0 || n > nonPtoLineMaxRunes {
		return false
	}
	digits := 0
	for _, r := range normalized {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	if digits > nonPtoLineMaxDigits {
		return false
	}
	for _, re := range nonPtoLinePatterns {
		if re.MatchString(normalized) {
			return true
		}
	}
	return false
}

// CleanDocumentNoise — пост-обработка metadata extraction: по каждому
// документу считает частоту строк, убирает колонтитулы (со 2-й+ страницы
// появления), номера страниц, схлопывает 3+ подряд одинаковых строк.
// Мутирует pages на месте, возвращает статистику.
func CleanDocumentNoise(pages pyx.L) pyx.M {
	byDoc := map[string][]int{}
	for i, pAny := range pages {
		pm, ok := pAny.(pyx.M)
		if !ok {
			continue
		}
		fid := pyx.GetS(pm, "fileId")
		byDoc[fid] = append(byDoc[fid], i)
	}
	removedLines := int64(0)
	collapsed := int64(0)
	for _, idxs := range byDoc {
		// Частота нормализованной строки по документу (только кандидаты).
		freq := map[string]int{}
		firstSeen := map[string]int{}
		for order, pi := range idxs {
			pm := pages[pi].(pyx.M)
			for _, ln := range strings.Split(pyx.GetS(pm, "nativeText"), "\n") {
				n := normalizeLine(ln)
				if !isRepeatingCandidate(n) {
					continue
				}
				freq[n]++
				if _, ok := firstSeen[n]; !ok {
					firstSeen[n] = order
				}
			}
		}
		pageCount := len(idxs)
		for order, pi := range idxs {
			pm := pages[pi].(pyx.M)
			src := pyx.GetS(pm, "nativeText")
			if strings.TrimSpace(src) == "" {
				continue
			}
			out := make([]string, 0, 64)
			prev := ""
			prevRun := 0
			for _, ln := range strings.Split(src, "\n") {
				n := normalizeLine(ln)
				if isNoiseLine(n) {
					removedLines++
					continue
				}
				if isNonPtoLine(n) {
					removedLines++
					continue
				}
				if isRepeatingCandidate(n) && freq[n] >= 3 && freq[n]*2 >= pageCount && firstSeen[n] < order {
					// Колонтитул: повторяется на половине+ страниц, уже
					// встречался на более ранней странице документа.
					removedLines++
					continue
				}
				if n == prev {
					prevRun++
					if prevRun >= 2 { // третья и далее подряд — схлопываем
						collapsed++
						continue
					}
				} else {
					prev = n
					prevRun = 0
				}
				out = append(out, ln)
			}
			pm["nativeText"] = strings.Join(out, "\n")
		}
	}
	return pyx.M{"removedLines": removedLines, "collapsedRepeats": collapsed}
}
