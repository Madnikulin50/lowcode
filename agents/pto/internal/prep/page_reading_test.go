// Порты tests/test_page_reading.py (engine-уровень): токены/координаты,
// бюджет bounded_page, кэш, exact binding через numeric review.
package prep

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// singlePagePDF — одностраничный PDF с текстом.
func singlePagePDF(text string) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	stream := fmt.Sprintf("BT /F1 12 Tf 72 720 Td (%s) Tj ET", text)
	var buf []byte
	buf = append(buf, "%PDF-1.4\n"...)
	offsets := []int{0}
	for i := range objects {
		n := i + 1
		offsets = append(offsets, len(buf))
		buf = append(buf, fmt.Sprintf("%d 0 obj\n", n)...)
		if n == 4 {
			buf = append(buf, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream)...)
		} else {
			buf = append(buf, objects[i]...)
		}
		buf = append(buf, "\nendobj\n"...)
	}
	xref := len(buf)
	buf = append(buf, fmt.Sprintf("xref\n0 %d\n", len(objects)+1)...)
	buf = append(buf, "0000000000 65535 f \n"...)
	for _, off := range offsets[1:] {
		buf = append(buf, fmt.Sprintf("%010d 00000 n \n", off)...)
	}
	buf = append(buf, fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)...)
	return buf
}

func TestNativeTextTokensAndExplicitBudget(t *testing.T) {
	raw := singlePagePDF("HEIGHT -0.50 m LENGTH 27.95 m")
	page := ExtractReadingPage(raw, pyx.M{}, false)
	rest := pyx.M{}
	for k, v := range page {
		if k != "sha256" {
			rest[k] = v
		}
	}
	// sha самой страницы не хранится — проверяем bounded-версию.
	bounded := BoundedPage(page, "f", 1, 24000)
	restB := pyx.M{}
	for k, v := range bounded {
		if k != "sha256" {
			restB[k] = v
		}
	}
	if pyx.GetS(bounded, "sha256") != DigestValue(restB) {
		t.Fatal("bounded sha mismatch")
	}
	width := numF(pyx.Get(bounded, "widthPt"))
	height := numF(pyx.Get(bounded, "heightPt"))
	found := false
	for _, l := range pyx.GetL(bounded, "nativeLines") {
		lm := l.(pyx.M)
		for _, tok := range pyx.GetL(lm, "tokens") {
			tm := tok.(pyx.M)
			bbox := pyx.GetL(tm, "bboxPt")
			if numF(bbox[0]) < 0 || numF(bbox[0]) > numF(bbox[2]) || numF(bbox[2]) > width ||
				numF(bbox[1]) < 0 || numF(bbox[1]) > numF(bbox[3]) || numF(bbox[3]) > height {
				t.Fatalf("token bbox out of page: %v", bbox)
			}
			if pyx.GetS(tm, "literal") == "-0.50" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("token -0.50 missing")
	}
	_ = rest
	// Многострочная страница: крошечный бюджет опускает строки явно.
	lines := []string{}
	for i := 0; i < 35; i++ {
		lines = append(lines, fmt.Sprintf("BT /F1 10 Tf 40 %d Td (HEIGHT -0.50 LENGTH 27.95) Tj ET", 750-i*20))
	}
	big := singlePagePDFMulti(lines)
	rawBig := ExtractReadingPage(big, pyx.M{}, false)
	tiny := BoundedPage(rawBig, "f", 1, 1500)
	if pyx.Num(pyx.Get(tiny, "omittedNativeLines")) <= 0 {
		t.Fatalf("omittedNativeLines=%v", pyx.Get(tiny, "omittedNativeLines"))
	}
	again := BoundedPage(tiny, "f", 1, 1500)
	if pyx.Num(pyx.Get(again, "omittedNativeLines")) != pyx.Num(pyx.Get(tiny, "omittedNativeLines")) {
		t.Fatal("re-bounded omitted changed")
	}
	restA := pyx.M{}
	for k, v := range again {
		if k != "sha256" {
			restA[k] = v
		}
	}
	if pyx.GetS(again, "sha256") != DigestValue(restA) {
		t.Fatal("re-bounded sha unstable")
	}
}

// singlePagePDFMulti — одностраничный PDF с несколькими текстовыми строками.
func singlePagePDFMulti(streams []string) []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	stream := strings.Join(streams, "\n")
	var buf []byte
	buf = append(buf, "%PDF-1.4\n"...)
	offsets := []int{0}
	for i := range objects {
		n := i + 1
		offsets = append(offsets, len(buf))
		buf = append(buf, fmt.Sprintf("%d 0 obj\n", n)...)
		if n == 4 {
			buf = append(buf, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream)...)
		} else {
			buf = append(buf, objects[i]...)
		}
		buf = append(buf, "\nendobj\n"...)
	}
	xref := len(buf)
	buf = append(buf, fmt.Sprintf("xref\n0 %d\n", len(objects)+1)...)
	buf = append(buf, "0000000000 65535 f \n"...)
	for _, off := range offsets[1:] {
		buf = append(buf, fmt.Sprintf("%010d 00000 n \n", off)...)
	}
	buf = append(buf, fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)...)
	return buf
}

func TestCachedPageReuseAndCorruption(t *testing.T) {
	tmp := t.TempDir()
	raw := singlePagePDF("HEIGHT -0.50 m")
	prepared := pyx.M{"ocr": pyx.M{"status": "recognized", "text": "10",
		"words": pyx.L{pyx.M{"text": "10", "confidence": 95.0, "bboxPixels": pyx.L{int64(20), int64(20), int64(20), int64(20)}}},
		"error": nil, "dpi": int64(180)}}
	first := CachedReadingPage(raw, prepared, tmp)
	second := CachedReadingPage(raw, prepared, tmp)
	if DigestValue(first) != DigestValue(second) {
		t.Fatal("cache miss on second call")
	}
	// Порча кэша → пересборка с тем же результатом.
	entries, _ := filepath.Glob(filepath.Join(tmp, "*.json"))
	if len(entries) != 1 {
		t.Fatalf("cache entries=%v", entries)
	}
	data, _ := os.ReadFile(entries[0])
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	value := record["value"].(map[string]any)
	lines := value["nativeLines"].([]any)
	lines[0].(map[string]any)["text"] = "tampered"
	tampered, _ := json.Marshal(record)
	if err := os.WriteFile(entries[0], tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	third := CachedReadingPage(raw, prepared, tmp)
	if DigestValue(third) != DigestValue(first) {
		t.Fatal("corrupted cache must be rebuilt")
	}
}

// readingFact — entity с привязкой к токену страницы (порт fact()).
func readingFact(page pyx.M, value, literal, unit string) pyx.M {
	var tokenID string
	for _, l := range pyx.GetL(page, "nativeLines") {
		for _, tok := range pyx.GetL(l.(pyx.M), "tokens") {
			if pyx.GetS(tok.(pyx.M), "literal") == literal {
				tokenID = pyx.GetS(tok.(pyx.M), "id")
			}
		}
	}
	return pyx.M{"id": "e", "name": "Surface", "kind": "geometry", "unit": unit,
		"values":       pyx.M{"height": value},
		"sourceRefs":   pyx.L{pyx.M{"fileId": "f", "page": int64(1), "region": nil}},
		"sourceTokens": pyx.M{"height": pyx.L{pyx.M{"fileId": "f", "page": int64(1), "tokenId": tokenID}}}}
}

func TestExactBindingMismatchUnitForeignMissing(t *testing.T) {
	raw := singlePagePDF("HEIGHT -0.50 m LENGTH 27.95 m")
	aid := BoundedPage(ExtractReadingPage(raw, pyx.M{}, false), "f", 1, 24000)
	pages := pyx.L{aid}
	e := readingFact(aid, "-0.50", "-0.50", "m")
	report := vor.NumericReviewResult(pyx.L{e}, pages, pyx.L{})
	if got := pyx.GetS(pyx.GetL(report, "checks")[0].(pyx.M), "status"); got != "matched_native" {
		t.Fatalf("status=%s", got)
	}
	// Неверное значение — mismatch с предложенной коррекцией, факт неизменен.
	e2 := readingFact(aid, "-0.15", "-0.50", "m")
	before := DigestValue(e2)
	report = vor.NumericReviewResult(pyx.L{e2}, pages, pyx.L{})
	if got := pyx.GetS(pyx.GetL(report, "checks")[0].(pyx.M), "status"); got != "source_value_mismatch" {
		t.Fatalf("status=%s", got)
	}
	corrections := pyx.GetL(report, "proposedCorrections")
	if len(corrections) != 1 || pyx.GetS(corrections[0].(pyx.M), "proposedValue") != "-0.50" {
		t.Fatalf("corrections=%v", corrections)
	}
	if DigestValue(e2) != before {
		t.Fatal("entity mutated")
	}
	// Неверная единица.
	wrong := readingFact(aid, "-0.50", "-0.50", "mm")
	report = vor.NumericReviewResult(pyx.L{wrong}, pages, pyx.L{})
	if got := pyx.GetS(pyx.GetL(report, "checks")[0].(pyx.M), "status"); got != "source_unit_mismatch" {
		t.Fatalf("status=%s", got)
	}
	// Чужая страница.
	wrong = readingFact(aid, "-0.50", "-0.50", "m")
	pyx.GetL(pyx.GetM(wrong, "sourceTokens"), "height")[0].(pyx.M)["page"] = int64(2)
	report = vor.NumericReviewResult(pyx.L{wrong}, pages, pyx.L{})
	if got := pyx.GetS(pyx.GetL(report, "checks")[0].(pyx.M), "status"); got != "source_binding_foreign" {
		t.Fatalf("status=%s", got)
	}
	// Нет привязки.
	wrong = readingFact(aid, "-0.50", "-0.50", "m")
	wrong["sourceTokens"] = pyx.M{}
	report = vor.NumericReviewResult(pyx.L{wrong}, pages, pyx.L{})
	if got := pyx.GetS(pyx.GetL(report, "checks")[0].(pyx.M), "status"); got != "source_binding_missing" {
		t.Fatalf("status=%s", got)
	}
	// Совпадение в другом месте страницы не переопределяет выбранную метку.
	wrong = readingFact(aid, "27.95", "-0.50", "m")
	report = vor.NumericReviewResult(pyx.L{wrong}, pages, pyx.L{})
	if got := pyx.GetS(pyx.GetL(report, "checks")[0].(pyx.M), "status"); got != "source_value_mismatch" {
		t.Fatalf("status=%s", got)
	}
}
