// Порт test_real_vector_parser_scale_area_and_rotation (rotation=0):
// content-stream парсер + калибровка + площадь.
package geometry

import (
	"fmt"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// vectorFixturePDF — PDF с калибровочными линиями, прямоугольником и подписями
// (аналог fixture() из test_geometry_measurement, координаты PDF bottom-left).
func vectorFixturePDF() []byte {
	sx := 10 * .0254 / 72
	content := fmt.Sprintf(`1 w
30 460 m %.4f 460 l S
30 465 m 30 455 l S
%.4f 465 m %.4f 455 l S
20 420 m 20 %.4f l S
15 420 m 25 420 l S
15 %.4f m 25 %.4f l S
50 %.4f %.4f %.4f re S
BT /F1 12 Tf 30 480 Td (Scale 1:10) Tj ET
BT /F1 12 Tf 30 440 Td (1000) Tj ET
BT /F1 12 Tf 30 250 Td (500) Tj ET
`, 30+1/sx, 30+1/sx, 30+1/sx, 420-.5/sx, 420-.5/sx, 420-.5/sx, 500-100-.5/sx, 1/sx, .5/sx)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 500 500] /Resources << /Font << /F1 5 0 R >> >> /Contents 4 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	out := []byte("%PDF-1.4\n")
	offsets := []int{0}
	for i := range objects {
		n := i + 1
		offsets = append(offsets, len(out))
		out = append(out, fmt.Sprintf("%d 0 obj\n", n)...)
		if n == 4 {
			out = append(out, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content)...)
		} else {
			out = append(out, objects[i]...)
		}
		out = append(out, "\nendobj\n"...)
	}
	xref := len(out)
	out = append(out, fmt.Sprintf("xref\n0 %d\n", len(objects)+1)...)
	out = append(out, "0000000000 65535 f \n"...)
	for _, off := range offsets[1:] {
		out = append(out, fmt.Sprintf("%010d 00000 n \n", off)...)
	}
	out = append(out, fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)...)
	return out
}

func TestVectorParserScaleArea(t *testing.T) {
	raw := vectorFixturePDF()
	prepared := pyx.M{"fileId": "f", "page": int64(1), "pagePdfSha256": DigestBytes(raw)}
	page, err := VectorPage(raw, prepared)
	if err != nil {
		t.Fatalf("VectorPage: %v", err)
	}
	paths := pyx.GetM(page, "paths")
	if len(paths) != 7 {
		t.Fatalf("paths=%d want 7", len(paths))
	}
	// Путь 6 — прямоугольник с полигоном.
	rect := pyx.GetM(paths, "6")
	if pyx.GetM(rect, "polygon") == nil {
		t.Fatalf("rect path=%v", rect)
	}
	// Слова для калибровки.
	texts := map[string]bool{}
	for _, w := range pyx.GetL(page, "words") {
		texts[pyx.GetS(w.(pyx.M), "text")] = true
	}
	for _, want := range []string{"1:10", "1000", "500"} {
		if !texts[want] {
			t.Fatalf("word %q missing: %v", want, texts)
		}
	}
	// Полный обмер через measure_scope.
	_, spec, entities := measurePage()
	spec["calibration"] = pyx.M{"scaleCaption": "1:10", "scaleDenominator": int64(10),
		"anchors": pyx.L{
			pyx.M{"axis": "x", "literal": "1000", "unit": "mm", "baselinePath": int64(0), "guidePaths": pyx.L{int64(1), int64(2)}},
			pyx.M{"axis": "y", "literal": "500", "unit": "mm", "baselinePath": int64(3), "guidePaths": pyx.L{int64(4), int64(5)}},
		}}
	result := MeasureScope(page, spec, entities, nil)
	almostEq(t, numOf(pyx.Get(result, "metrics").(pyx.M)["area"]), .5)
	if pyx.GetS(result, "quantity") != "0.5" {
		t.Fatalf("quantity=%v", pyx.Get(result, "quantity"))
	}
	// Хеш страницы не совпал — отказ.
	prepared["pagePdfSha256"] = "bad"
	if _, err := VectorPage(raw, prepared); err == nil || err.Error() != "geometry_page_hash_mismatch" {
		t.Fatalf("err=%v", err)
	}
}
