package prep

import (
	"bytes"
	"os"
	"os/exec"
	"testing"

	pdfcpuapi "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

func TestSplitPagesWithCairo(t *testing.T) {
	if _, err := exec.LookPath("pdftocairo"); err != nil {
		t.Skip("pdftocairo not installed")
	}
	raw, err := os.ReadFile("/home/maxim/Загрузки/Пример ПД и РД/РД и ПД/Раздел ПД №3. Том 3.5.1.2_ТКР5-1.2.pdf")
	if err != nil {
		t.Skip(err)
	}
	conf := pdfcpu.NewDefaultConfiguration()
	conf.Cmd = pdfcpu.TRIM
	var three bytes.Buffer
	if err := pdfcpuapi.Trim(bytes.NewReader(raw), &three, []string{"12-14"}, conf); err != nil {
		t.Skipf("trim: %v", err)
	}
	// Исходный трёхстраничник <16 МБ — вызываем cairo-сплиттер напрямую.
	tmp := t.TempDir()
	src := tmp + "/src.pdf"
	if err := os.WriteFile(src, three.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	cairoBin, _ := exec.LookPath("pdftocairo")
	pages, err := splitPagesWithCairo(cairoBin, src, tmp, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 3 {
		t.Fatalf("got %d pages, want 3", len(pages))
	}
	for i, p := range pages {
		if !bytes.HasPrefix(p, []byte("%PDF-")) {
			t.Fatalf("page %d is not a PDF", i+1)
		}
		txt, err := pdftotextExtract(p)
		if err != nil || len(txt) < 50 {
			t.Fatalf("page %d text len=%d err=%v", i+1, len(txt), err)
		}
	}
}
