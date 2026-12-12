package prep

import (
	"bytes"
	"os"
	"testing"

	pdfcpuapi "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestExtractCartogramLegendRowsZhuk(t *testing.T) {
	raw, err := os.ReadFile("/home/maxim/Загрузки/projects/ПР_19-08)2026 ПД_Жуковского 8с3 (1)(1).pdf")
	if err != nil {
		t.Skip(err)
	}
	trim := func(pno string) []byte {
		var buf bytes.Buffer
		conf := pdfcpu.NewDefaultConfiguration()
		conf.Cmd = pdfcpu.TRIM
		if err := pdfcpuapi.Trim(bytes.NewReader(raw), &buf, []string{pno}, conf); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	wantCounts := map[string]int{"104": 12, "105": 10, "106": 9, "107": 10, "108": 1}
	for pno, want := range wantCounts {
		rows := ExtractCartogramLegendRows(trim(pno))
		if len(rows) != want {
			for _, r := range rows {
				t.Logf("p.%s %2d | %-70s | %s %s", pno, r.Num, r.Name, r.Quantity, r.Unit)
			}
			t.Fatalf("page %s: got %d rows, want %d", pno, len(rows), want)
		}
	}
	p104 := ExtractCartogramLegendRows(trim("104"))
	if p104[0].Name != "деформация и разрушение кирпичной кладки" || p104[0].Quantity != "5.73" || p104[0].Unit != "м²" {
		t.Fatalf("p104 row 1 = %+v", p104[0])
	}
	if p104[9].Quantity != "2.06" || p104[9].Unit != "м.п" {
		t.Fatalf("p104 row 10 (split unit) = %+v", p104[9])
	}
	p108 := ExtractCartogramLegendRows(trim("108"))
	if p108[0].Quantity != "83.18" || p108[0].Unit != "м²" || p108[0].Name != "деформация и разрушение существующего мощения" {
		t.Fatalf("p108 row 1 = %+v", p108[0])
	}
}
