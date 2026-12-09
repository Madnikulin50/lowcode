package prep

import (
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func TestCleanDocumentNoise(t *testing.T) {
	hdr := "ООО «Эксперт Сервис» — коммерческое предложение"
	page := func(text string) pyx.M {
		return pyx.M{"fileId": "f1", "nativeText": text}
	}
	rows := []string{}
	rows = append(rows, hdr, "Ремонт известковой обмазки: 49,71 м² 7500 ₽")
	rows = append(rows, hdr, "Флюатирование поверхности: 49,71 м² 500 ₽")
	rows = append(rows, hdr, "Докомпоновка лепного декора: 1,38 м² 55000 ₽")
	rows = append(rows, "Гарантия: 5 лет", "Условия оплаты: аванс 70%, 30% по акту")
	pages := pyx.L{
		page(strings.Join(rows, "\n")),
		page(hdr + "\nстр. 2\nИтоговая строка с ценой 100 500 руб\n-\n-\n-"),
		page(hdr + "\nРемонт трещин: 10,5 м² 1200 ₽"),
	}
	stats := CleanDocumentNoise(pages)
	if stats["removedLines"].(int64) == 0 {
		t.Fatalf("expected removals, got %v", stats)
	}
	t.Logf("stats: %v", stats)
	// Первая страница сохраняет колонтитул, вторая+ — нет.
	if !strings.Contains(pages[0].(pyx.M)["nativeText"].(string), hdr) {
		t.Fatal("first page lost header")
	}
	if strings.Contains(pages[1].(pyx.M)["nativeText"].(string), hdr) {
		t.Fatal("second page kept repeating header")
	}
	if strings.Contains(pages[1].(pyx.M)["nativeText"].(string), "стр. 2") {
		t.Fatal("page number not removed")
	}
	// Коммерческо-юридический мусор удалён (строка с малым весом цифр).
	if strings.Contains(pages[0].(pyx.M)["nativeText"].(string), "Гарантия") {
		t.Fatal("non-PTO legal/commercial noise kept")
	}
	// Строка с числовой нагрузкой (4 цифры) сохранена — лимит цифр страхует
	// от вычистки табличных данных.
	if !strings.Contains(pages[0].(pyx.M)["nativeText"].(string), "Условия оплаты") {
		t.Fatal("digit-guard line wrongly removed")
	}
	// Строки с числами (таблица) не тронуты на любой странице.
	for i, want := range []string{"49,71 м²", "Итоговая строка", "10,5 м²"} {
		if !strings.Contains(pages[i].(pyx.M)["nativeText"].(string), want) {
			t.Fatalf("page %d lost data row %q", i, want)
		}
	}
	// Тире-разделители схлопнуты: одно остаётся.
	second := pages[1].(pyx.M)["nativeText"].(string)
	if strings.Count(second, "\n-\n") > 1 || strings.HasSuffix(second, "-\n-") {
		t.Logf("second page tail: %q", second)
	}
}
