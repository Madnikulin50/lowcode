package prep

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// fixturePDF — минимальный детерминированный PDF: 2 страницы, текст на первой.
func fixturePDF() []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 4 0 R >>",
		"",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 6 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	streams := map[int]string{
		4: "BT /F1 12 Tf 72 720 Td (OKN fixture length 2 width 5) Tj 0 -20 Td (page 1) Tj ET",
		6: "",
	}
	var buf []byte
	buf = append(buf, "%PDF-1.4\n"...)
	offsets := []int{0}
	for i, body := range objects {
		n := i + 1
		offsets = append(offsets, len(buf))
		buf = append(buf, fmt.Sprintf("%d 0 obj\n", n)...)
		if stream, ok := streams[n]; ok {
			content := fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream)
			buf = append(buf, content...)
		} else {
			buf = append(buf, body...)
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

func num(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	}
	return 0
}

func prepareFixture(t *testing.T, data []byte, name string) (map[string]any, map[string][]byte) {
	t.Helper()
	dir := t.TempDir()
	local := filepath.Join(dir, "original")
	if err := os.WriteFile(local, data, 0o600); err != nil {
		t.Fatal(err)
	}
	meta, blobs, err := Prepare([]Original{{ID: "f", Path: name, LocalPath: local, Size: int64(len(data)), SHA256: Digest(data)}},
		Options{Limits: DefaultLimits(), UseOcr: false})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	return meta, blobs
}

func TestPrepareDeterministicAndText(t *testing.T) {
	data := fixturePDF()
	first, blobs1 := prepareFixture(t, data, "sheet.pdf")
	second, blobs2 := prepareFixture(t, data, "sheet.pdf")
	c := canon(first)
	if c != canon(second) {
		t.Fatal("prepare not deterministic")
	}
	if len(blobs1) != len(blobs2) {
		t.Fatal("blobs count differs")
	}
	for k, v := range blobs1 {
		if string(blobs2[k]) != string(v) {
			t.Fatalf("blob %s differs", k)
		}
	}
	if first["status"] != "prepared" {
		t.Fatalf("status=%v errors=%v", first["status"], first["errors"])
	}
	pages := first["pages"].([]any)
	if len(pages) != 2 {
		t.Fatalf("pages=%d", len(pages))
	}
	native := pages[0].(map[string]any)["nativeText"].(string)
	if !contains(native, "length 2") {
		t.Fatalf("nativeText=%q", native)
	}
	ocr := pages[1].(map[string]any)["ocr"].(map[string]any)
	if ocr["status"] != "disabled" {
		t.Fatalf("ocr1=%v", ocr)
	}
	if first["engineeringVerified"] != false {
		t.Fatal("engineeringVerified")
	}
	if num(first["aiCalls"]) != 0 {
		t.Fatal("aiCalls")
	}
	for _, p := range pages {
		blob, ok := blobs1[p.(map[string]any)["pagePdfSha256"].(string)]
		if !ok || len(blob) == 0 {
			t.Fatal("page blob missing")
		}
	}
}

func TestPrepareZipTraversalBlock(t *testing.T) {
	zipData := zipBytes(t, map[string]string{"PD/sheet.pdf": string(fixturePDF())})
	meta, _ := prepareFixture(t, zipData, "kit.zip")
	if meta["status"] != "prepared" {
		t.Fatalf("zip status=%v", meta["status"])
	}
	pages := meta["pages"].([]any)
	if pages[0].(map[string]any)["memberPath"] != "PD/sheet.pdf" {
		t.Fatalf("memberPath=%v", pages[0].(map[string]any)["memberPath"])
	}
	badZip := zipBytes(t, map[string]string{"../outside.pdf": string(fixturePDF())})
	meta2, _ := prepareFixture(t, badZip, "kit.zip")
	if meta2["status"] != "blocked" {
		t.Fatalf("traversal status=%v", meta2["status"])
	}
	errs := meta2["errors"].([]any)
	if len(errs) == 0 || errs[0].(map[string]any)["code"] != "unsafe_archive_path" {
		t.Fatalf("errors=%v", errs)
	}
}

func TestPrepareFormatBlock(t *testing.T) {
	meta, _ := prepareFixture(t, []byte("not dwg"), "sheet.dwg")
	errs := meta["errors"].([]any)
	if len(errs) == 0 || errs[0].(map[string]any)["code"] != "pilot_format_not_supported" {
		t.Fatalf("errors=%v", errs)
	}
}

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "archive.zip")
	w, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := newZipWriter(w)
	for name, content := range files {
		zw.add(t, name, content)
	}
	zw.close(t, w)
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
