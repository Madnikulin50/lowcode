package prep

import (
	"bytes"
	"os"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	pdfcpuapi "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestExtractNumberedTableRowsZhuk(t *testing.T) {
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
	rows := ExtractNumberedTableRows(trim("131"))
	if len(rows) != 19 {
		for _, r := range rows {
			t.Logf("%2d | %-70s | %s %s", r.Num, r.Name, r.Quantity, r.Unit)
		}
		t.Fatalf("page 131: got %d rows, want 19", len(rows))
	}
	want := map[int][2]string{
		1:  {"13.87", "м²"},
		2:  {"0.23", "м³"},
		3:  {"4.44", "м²"},
		4:  {"0.83", "м²"},
		5:  {"32.17", "м.п"},
		6:  {"325.8", "п.м"},
		7:  {"138.85", "м²"},
		8:  {"465.33", "м²"},
		9:  {"76.21", "м²"},
		10: {"70.63", "м²"},
		11: {"1", "шт"},
		12: {"1", "шт"},
		13: {"2.23", "м²"},
		14: {"10.73", "м²"},
		15: {"216.18", "м.п"},
		16: {"7.3", "м²"},
		17: {"13.4", "м²"},
		18: {"1", "шт"},
		19: {"83.18", "м²"},
	}
	for _, r := range rows {
		w := want[r.Num]
		if r.Quantity != w[0] {
			t.Errorf("row %d (%s): qty = %s, want %s", r.Num, r.Name, r.Quantity, w[0])
		}
		if r.Num == 8 && r.Name != "Покраска Стен по существующему положению" {
			t.Errorf("row 8 name = %q", r.Name)
		}
		if r.Num == 19 && r.Name != "Устройство отмостки" {
			t.Errorf("row 19 name = %q", r.Name)
		}
	}
	mat := ExtractNumberedTableRows(trim("133"))
	if len(mat) != 7 || !LooksLikeMaterialRows(mat) {
		t.Fatalf("page 133: got %d rows (material=%v), want 7 material rows", len(mat), LooksLikeMaterialRows(mat))
	}
	lines := NumberedTableEvidenceLines(trim("131"))
	if len(lines) != 19 {
		t.Fatalf("evidence lines on 131 = %d, want 19", len(lines))
	}
	l11 := lines[10].(pyx.M)
	toks := pyx.GetL(l11, "tokens")
	if len(toks) != 1 || pyx.GetS(toks[0].(pyx.M), "literal") != "1" || pyx.GetS(toks[0].(pyx.M), "unit") != "шт" {
		t.Fatalf("row 11 evidence tokens = %v", l11)
	}
	for _, pno := range []string{"104", "105", "106", "107", "108"} {
		if got := NumberedTableEvidenceLines(trim(pno)); len(got) != 0 {
			t.Fatalf("page %s: unexpected numbered table evidence (%d lines)", pno, len(got))
		}
	}
}
