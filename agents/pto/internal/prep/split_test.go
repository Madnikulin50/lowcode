package prep

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	pdfcpuapi "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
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

func TestCanonicalPDFKeepsObjStm(t *testing.T) {
	fake := []byte("%PDF-1.7\n1 0 obj\n<< /Type /ObjStm /N 2 >>\nstream\nx\nendstream\nendobj\ntrailer\n<< /Root 9 0 R >>\n%%EOF\n")
	if _, ok := canonicalPDF(fake); ok {
		t.Fatal("canonicalPDF must not rebuild PDFs with /ObjStm")
	}
	raw, err := os.ReadFile("/home/maxim/Загрузки/Пример ПД и РД/РД и ПД/Раздел ПД №3. Том 3.5.1.2_ТКР5-1.2.pdf")
	if err != nil {
		t.Skip(err)
	}
	tmp := t.TempDir()
	src := tmp + "/src.pdf"
	if err := os.WriteFile(src, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cairoBin, _ := exec.LookPath("pdftocairo")
	pages, err := splitPagesWithCairo(cairoBin, src, tmp, 1)
	if err != nil || len(pages) != 1 {
		t.Fatalf("split: %v", err)
	}
	det := deterministicID(pages[0])
	if _, ok := canonicalPDF(det); ok {
		t.Fatal("canonicalPDF must keep Cairo ObjStm page unchanged")
	}
	aid := ExtractReadingPage(det, map[string]any{"nativeText": "тест"}, false)
	if aid == nil {
		t.Fatal("ExtractReadingPage failed on raw Cairo page")
	}
}

func TestExtractReadingPageSurvivesUnsupportedFilter(t *testing.T) {
	raw, err := os.ReadFile("/home/maxim/Загрузки/Пример ПД и РД/РД и ПД/03102022--РД-ИССО3.10-ОП-КЖ1.13.pdf")
	if err != nil {
		t.Skip(err)
	}
	sep, err := exec.LookPath("pdfseparate")
	if err != nil {
		t.Skip("pdfseparate not installed")
	}
	tmp := t.TempDir()
	src := tmp + "/src.pdf"
	if err := os.WriteFile(src, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := tmp + "/p5.pdf"
	if err := exec.Command(sep, "-f", "5", "-l", "5", src, dst).Run(); err != nil {
		t.Fatal(err)
	}
	page5, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	aid := ExtractReadingPage(page5, map[string]any{"nativeText": "Свайное основание опоры 17п"}, false)
	if aid == nil {
		t.Fatal("ExtractReadingPage returned nil on unsupported ledongthuc filter")
	}
}

func TestCompactLayoutSpaces(t *testing.T) {
	in := "Обозначение          Наименование   \n100720-1/П-3-ТКР5     " + strings.Repeat(" ", 5000) + "12\n"
	got := compactLayoutSpaces(in)
	if strings.Contains(got, "   ") {
		t.Fatalf("long space run left: %q", got[:80])
	}
	if !strings.Contains(got, "Обозначение  Наименование\n") || !strings.HasSuffix(got, "  12\n") {
		t.Fatalf("unexpected compacted text: %q", got)
	}
}

func TestLazyOcrOnScannedPage(t *testing.T) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		t.Skip("tesseract not installed")
	}
	raw, err := os.ReadFile("/home/maxim/Загрузки/Пример ПД и РД/РД и ПД/03102022--РД-ИССО3.10-ОП-КЖ1.13.pdf")
	if err != nil {
		t.Skip(err)
	}
	tmp := t.TempDir()
	src := tmp + "/src.pdf"
	if err := os.WriteFile(src, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	sep, _ := exec.LookPath("pdfseparate")
	dst := tmp + "/p28.pdf"
	if err := exec.Command(sep, "-f", "28", "-l", "28", src, dst).Run(); err != nil {
		t.Fatal(err)
	}
	page28, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	aid := ExtractReadingPage(page28, map[string]any{"nativeText": ""}, true)
	if pyx.GetS(aid, "ocrStatus") != "recognized" || len(pyx.GetL(aid, "ocrLines")) == 0 {
		t.Fatalf("lazy OCR produced no lines: status=%v err=%v", aid["ocrStatus"], aid["ocrError"])
	}
}
