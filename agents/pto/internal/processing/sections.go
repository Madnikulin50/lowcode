package processing

import (
	"strings"
	"unicode"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Семантические части (этап 3 больших документов): части читателя режутся
// по границам разделов ПД, а не только по фиксированному числу страниц.
// Меньше межчастных ссылок — меньше срабатываний recovery, чище слияние
// composer-групп. pagesPerPart остаётся верхней границей размера части.

// sectionHeading — эвристика заголовка раздела по первым строкам страницы:
// нумерованный заголовок («1. Общие сведения», «2.1 Фасады»), строка из
// заглавных («ВЕДОМОСТЬ ОБЪЁМОВ РАБОТ») или ведомственное слово-маркер
// («План…», «Фасад…», «Разрез…») в начале строки.
func sectionHeading(page pyx.M) string {
	text := pyx.GetS(page, "nativeText")
	if text == "" {
		return ""
	}
	lines := 0
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		lines++
		if lines > 12 {
			break
		}
		if isNumberedHeading(line) || isUpperHeading(line) || isKeywordHeading(line) {
			if len(line) > 120 {
				line = line[:120]
			}
			return line
		}
	}
	return ""
}

func isNumberedHeading(line string) bool {
	i := 0
	digits := 0
	for i < len(line) && (line[i] >= '0' && line[i] <= '9' || line[i] == '.') {
		if line[i] >= '0' && line[i] <= '9' {
			digits++
		}
		i++
	}
	if digits == 0 || i >= len(line) {
		return false
	}
	rest := strings.TrimSpace(line[i:])
	if rest == "" || len(rest) < 3 {
		return false
	}
	r, _ := firstRune(rest)
	return unicode.IsUpper(r)
}

func isUpperHeading(line string) bool {
	// Названия организаций в капсе («ООО «РОГА»») — не заголовки разделов.
	if strings.ContainsAny(line, "«»") {
		return false
	}
	low := strings.ToLower(line)
	for _, org := range []string{"ооо", "ао ", "зао", "пао", "ип ", "гбу", "фгбу"} {
		if strings.HasPrefix(low, org) {
			return false
		}
	}
	letters, upper := 0, 0
	for _, r := range line {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsUpper(r) {
				upper++
			}
		}
	}
	return letters >= 8 && letters <= 90 && upper*100/letters >= 85
}

var sectionKeywords = []string{
	"план ", "фасад", "разрез", "ведомость", "спецификация", "схема",
	"узлы", "узел", "раздел", "содержание", "общие данные", "общие сведения",
	"пояснительная записка", "картограмма", "демонтаж", "ремонт",
}

func isKeywordHeading(line string) bool {
	if len(line) > 90 {
		return false
	}
	low := strings.ToLower(line)
	for _, k := range sectionKeywords {
		if strings.HasPrefix(low, k) {
			return true
		}
	}
	return false
}

func firstRune(s string) (rune, int) {
	for i, r := range s {
		return r, i
	}
	return 0, 0
}
