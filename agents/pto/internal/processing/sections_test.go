package processing

import (
	"strconv"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func page(id string, pageNo int64, doc, text string) pyx.M {
	return pyx.M{"id": id, "page": pageNo, "fileId": "f1", "documentId": doc,
		"nativeText": text, "pagePdfBytes": int64(1000), "pagePdfSha256": id}
}

func TestSectionHeading(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"\n\n1. Общие сведения об объекте\nтекст", true},
		{"2.1 Фасады в осях А-Б\nпродолжение", true},
		{"ВЕДОМОСТЬ ОБЪЁМОВ РАБОТ\nтаблица", true},
		{"План первого этажа\nм 1:100", true},
		{"Фасады в осях 1-12\nм 1:100", true},
		{"Общие данные\nРазработал Иванов", true},
		{"ООО «ЭКСПЕРТ СЕРВИС»\nЮридический адрес: 111024, г. Москва", false},
		{"продолжение таблицы 12.5 м2 окраска", false},
		{"", false},
	}
	for _, c := range cases {
		got := sectionHeading(pyx.M{"nativeText": c.text}) != ""
		if got != c.want {
			t.Fatalf("sectionHeading(%q)=%v want %v", c.text, got, c.want)
		}
	}
}

func TestPartsSemanticSplit(t *testing.T) {
	prepared := pyx.M{"pages": pyx.L{
		page("p1", 1, "doc", "ООО Рога\nадрес"),
		page("p2", 2, "doc", "продолжение текста без заголовка"),
		page("p3", 3, "doc", "ВЕДОМОСТЬ ОБЪЁМОВ РАБОТ\nстроки"),
		page("p4", 4, "doc", "продолжение ведомости"),
		page("p5", 5, "doc", "План первого этажа\n1:100"),
	}}
	parts := Parts(prepared, nil)
	if len(parts) != 3 {
		t.Fatalf("parts=%d want 3: %v", len(parts), parts)
	}
	if len(parts[0].PageIDs) != 2 || len(parts[1].PageIDs) != 2 || len(parts[2].PageIDs) != 1 {
		t.Fatalf("split=%v/%v/%v want 2/2/1", len(parts[0].PageIDs), len(parts[1].PageIDs), len(parts[2].PageIDs))
	}
}

func TestPartsSemanticRespectsMaxPages(t *testing.T) {
	pages := pyx.L{}
	for i := int64(1); i <= 12; i++ {
		pages = append(pages, page("p"+strconv.FormatInt(i,10), i, "doc", "обычный текст страницы без заголовков"))
	}
	parts := Parts(pyx.M{"pages": pages}, nil)
	for _, p := range parts {
		if len(p.PageIDs) > int(pyx.Num(pyx.Get(BatchPolicy, "pagesPerPart"))) {
			t.Fatalf("part %s has %d pages over limit", p.ID, len(p.PageIDs))
		}
	}
}
