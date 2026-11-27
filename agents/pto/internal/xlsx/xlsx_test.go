package xlsx

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func metaFixture() Meta {
	return Meta{Title: "Жуковского, 8", Project: "p-1", Discipline: "ОКН", Run: 17,
		Status: "calculated_draft", CreatedAt: "2026-11-20", JobID: "job-1",
		RuleVersion: "INZH-RULES-2026.10-25.1", Summary: "Черновая ВОР: подтверждено 1, всего строк 1."}
}

func rowFixture() pyx.M {
	return pyx.M{"id": "work", "name": "Окраска", "section": "Фасады", "unit": "м²",
		"quantity": "10", "programCalculatedQuantity": "10", "status": "confirmed",
		"kind": "work", "checks": pyx.L{}, "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(131)}},
		"formula": "length*height",
		"inputDetails": pyx.L{pyx.M{"variable": "length", "value": "2", "unit": "м",
			"entityId": "surface", "field": "length", "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(131)}}},
			pyx.M{"variable": "height", "value": "5", "unit": "м",
				"entityId": "surface", "field": "height", "sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(131)}}}}}
}

// buildVorWorkbook — ядровый набор листов (порт vorWorkbook, упрощённый).
func buildVorWorkbook(meta Meta, rows pyx.L, files map[string]string, issues pyx.L) *Workbook {
	wb := NewWorkbook(meta)
	source := func(refs pyx.L) string {
		parts := []string{}
		for _, r := range refs {
			rm := r.(pyx.M)
			name := files[pyx.GetS(rm, "fileId")]
			if name == "" {
				name = pyx.GetS(rm, "fileId")
			}
			part := name + ", стр. " + pyx.Str(pyx.Get(rm, "page"))
			if region := pyx.Str(pyx.Get(rm, "region")); region != "" {
				part += " · " + region
			}
			parts = append(parts, part)
		}
		return strings.Join(parts, "\n")
	}
	statusLabel := map[string]string{"confirmed": "Подтверждено", "preliminary": "Предварительно", "insufficient_data": "Нет данных"}
	work := wb.AddSheet("ВОР", "Ведомость объёмов работ · черновик",
		[]string{"№", "Позиция", "Раздел", "Объём", "Ед.", "Основание", "Примечание", "Готовность"},
		[]int{6, 48, 16, 18, 10, 62, 70, 32}, true)
	materials := wb.AddSheet("Спецификация", "Материалы · черновик",
		[]string{"№", "Материал", "Раздел", "Количество", "Ед.", "Основание", "Примечание", "Готовность"},
		[]int{6, 48, 16, 18, 10, 62, 70, 32}, true)
	calc := wb.AddSheet("Расчёты", "Вспомогательные расчёты объёмов",
		[]string{"ID", "Позиция / параметр", "Переменная / формула", "Значение", "Ед.", "Источник", "Комментарий"},
		[]int{16, 46, 30, 20, 10, 62, 74}, false)
	comments := wb.AddSheet("Комментарии к ПД", "Комментарии и ограничения объекта",
		[]string{"Тип / критичность", "Описание", "Источник", "Обоснование", "Рекомендация", "Затронутые операции", "Влияние"},
		[]int{24, 55, 50, 55, 55, 35, 55}, true)
	sources := wb.AddSheet("Источники", "Документы и базы, на которые ссылается методика",
		[]string{"Источник", "Статус", "Влияние на расчёт", "Подтверждение", "Правила со ссылкой", "Комментарий"},
		[]int{40, 34, 62, 58, 66, 70}, false)
	questions := wb.AddSheet("Вопросы", "Вопросы и недостающие данные",
		[]string{"№", "Проблема", "Источник", "Предлагаемое решение", "Затронутые позиции"},
		[]int{8, 64, 64, 80, 50}, true)
	readiness := wb.AddSheet("Готовность строк", "Подтверждённые объёмы и предварительные расчёты",
		[]string{"ID", "Позиция", "Подтверждённый объём", "Предварительный расчёт", "Ед.", "Статус", "Замечания"},
		[]int{28, 48, 24, 24, 12, 32, 80}, false)
	count := map[string]int{"work": 0, "material": 0}
	for _, rowAny := range rows {
		r := rowAny.(pyx.M)
		kind := pyx.GetS(r, "kind")
		target := work
		if kind == "material" {
			target = materials
		}
		count[kind]++
		basis := source(pyx.GetL(r, "sourceRefs"))
		note := strings.Join(pyx.ToStrList(pyx.Get(r, "checks")), "\n")
		target.Append([]any{count[kind], pyx.Get(r, "name"), pyx.Get(r, "section"), pyx.Get(r, "quantity"),
			pyx.Get(r, "unit"), basis, note, statusLabel[pyx.GetS(r, "status")]}, 0, nil)
		calc.Append([]any{pyx.Get(r, "id"), pyx.Get(r, "name"), pyx.Get(r, "formula"), pyx.Get(r, "quantity"),
			pyx.Get(r, "unit"), basis, note}, 0, map[int]int{3: 3})
		for _, inputAny := range pyx.GetL(r, "inputDetails") {
			input := inputAny.(pyx.M)
			calc.Append([]any{pyx.Get(r, "id"), pyx.Get(input, "entityId"), pyx.Get(input, "variable"),
				pyx.Get(input, "value"), pyx.Get(input, "unit"), source(pyx.GetL(input, "sourceRefs")), ""}, 0, map[int]int{3: 4})
		}
		readiness.Append([]any{pyx.Get(r, "id"), pyx.Get(r, "name"), pyx.Get(r, "quantity"),
			pyx.Get(r, "programCalculatedQuantity"), pyx.Get(r, "unit"), statusLabel[pyx.GetS(r, "status")],
			strings.Join(pyx.ToStrList(pyx.Get(r, "checks")), "\n")}, 0, nil)
	}
	if count["work"] == 0 {
		work.Append([]any{"", "Работы ещё не рассчитаны", "", "", "", issueCodes(issues)}, 0, nil)
	}
	_ = comments
	_ = sources
	_ = questions
	return wb
}

func issueCodes(issues pyx.L) string {
	codes := []string{}
	for _, i := range issues {
		if im, ok := i.(pyx.M); ok {
			codes = append(codes, pyx.GetS(im, "code"))
		}
	}
	return strings.Join(codes, "; ")
}

func TestVorWorkbook(t *testing.T) {
	wb := buildVorWorkbook(metaFixture(), pyx.L{rowFixture()}, map[string]string{"f": "sheet.pdf"}, pyx.L{})
	data := wb.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	found := map[string]bool{}
	for _, f := range zr.File {
		found[f.Name] = true
	}
	for _, name := range []string{"[Content_Types].xml", "xl/workbook.xml", "xl/worksheets/sheet1.xml"} {
		if !found[name] {
			t.Errorf("missing %s", name)
		}
	}
	sheet1, _ := zr.Open("xl/worksheets/sheet1.xml")
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(sheet1)
	content := buf.String()
	for _, want := range []string{"Ведомость объёмов работ", "Окраска", "sheet.pdf, стр. 131", "10", "Подтверждено"} {
		if !strings.Contains(content, want) {
			t.Errorf("sheet1 missing %q", want)
		}
	}
	// Детерминизм.
	wb2 := buildVorWorkbook(metaFixture(), pyx.L{rowFixture()}, map[string]string{"f": "sheet.pdf"}, pyx.L{})
	if !bytes.Equal(wb2.Bytes(), data) {
		t.Error("workbook not deterministic")
	}
}

func TestCellRendering(t *testing.T) {
	got := cell(0, 1, "a<b&c", 0)
	if !strings.Contains(got, "a&lt;b&amp;c") {
		t.Errorf("escaping: %s", got)
	}
	got = cell(3, 5, pyx.M{"formula": "A1*B1", "value": "10"}, 3)
	if !strings.Contains(got, "<f>A1*B1</f><v>10</v>") {
		t.Errorf("formula cell: %s", got)
	}
	if !safeNumberRe("465.33") || safeNumberRe("abc") || safeNumberRe("1234567890123456") {
		t.Error("safeNumber")
	}
}
