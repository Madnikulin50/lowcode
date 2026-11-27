package checkkit

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

func zipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func validDocx(t *testing.T) []byte {
	t.Helper()
	return zipBytes(t, map[string]string{
		"[Content_Types].xml": `<?xml version="1.0"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"></Types>`,
		"word/document.xml":   `<?xml version="1.0"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body/></w:document>`,
	})
}

func TestDetectDocKind(t *testing.T) {
	cases := map[string]DocKind{
		"scan.PDF": DocPDF, "a.docx": DocOffice, "b.ODS": DocOffice,
		"img.JPEG": DocImage, "f.tiff": DocTIFF, "x.bin": DocNone, "noext": DocNone,
	}
	for name, want := range cases {
		if got := DetectDocKind(name); got != want {
			t.Fatalf("%s: got %q want %q", name, got, want)
		}
	}
}

func TestValidateDocumentSkipsNonDocs(t *testing.T) {
	res := ValidateDocument("data.bin", strings.NewReader("junk"), 0)
	if res.Kind != DocNone || !res.Valid {
		t.Fatalf("non-doc: %+v", res)
	}
}

func TestValidateOfficeValid(t *testing.T) {
	res := ValidateDocument("a.docx", bytes.NewReader(validDocx(t)), 0)
	if !res.Valid {
		t.Fatalf("valid docx: %s", res.Detail)
	}
}

func TestValidateOfficeMissingPart(t *testing.T) {
	broken := zipBytes(t, map[string]string{"[Content_Types].xml": "<x/>"})
	res := ValidateDocument("a.docx", bytes.NewReader(broken), 0)
	if res.Valid || !strings.Contains(res.Detail, "word/document.xml") {
		t.Fatalf("missing part: %+v", res)
	}
}

func TestValidateOfficeBadXML(t *testing.T) {
	bad := zipBytes(t, map[string]string{
		"[Content_Types].xml": "<x/>",
		"word/document.xml":   "<w:document><unclosed>",
	})
	res := ValidateDocument("a.docx", bytes.NewReader(bad), 0)
	if res.Valid || !strings.HasPrefix(res.Detail, "xml ") {
		t.Fatalf("bad xml: %+v", res)
	}
}

func TestValidateOfficeNotAZip(t *testing.T) {
	res := ValidateDocument("a.docx", strings.NewReader("definitely not a zip"), 0)
	if res.Valid || !strings.HasPrefix(res.Detail, "zip: ") {
		t.Fatalf("not a zip: %+v", res)
	}
}

func minimalPDF(pages int) []byte {
	var sb strings.Builder
	sb.WriteString("%PDF-1.4\n")
	sb.WriteString("1 0 obj\n<< /Type /Pages /Count " + itoa(pages) + " /Kids [")
	for i := 0; i < pages; i++ {
		sb.WriteString(itoa(i+2) + " 0 R ")
	}
	sb.WriteString("] >>\nendobj\n")
	for i := 0; i < pages; i++ {
		sb.WriteString(itoa(i+2) + " 0 obj\n<< /Type /Page /Parent 1 0 R >>\nendobj\n")
	}
	sb.WriteString("trailer\n<< /Root 1 0 R >>\nstartxref\n0\n%%EOF\n")
	return []byte(sb.String())
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func TestValidatePDFValid(t *testing.T) {
	res := ValidateDocument("scan.pdf", bytes.NewReader(minimalPDF(3)), 0)
	if !res.Valid {
		t.Fatalf("valid pdf: %s", res.Detail)
	}
	if res.Pages != 3 {
		t.Fatalf("pages: %d", res.Pages)
	}
}

func TestValidatePDFTruncated(t *testing.T) {
	full := minimalPDF(1)
	res := ValidateDocument("scan.pdf", bytes.NewReader(full[:len(full)/2]), 0)
	if res.Valid {
		t.Fatalf("truncated pdf must be invalid: %+v", res)
	}
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestValidatePNG(t *testing.T) {
	res := ValidateDocument("img.png", bytes.NewReader(pngBytes(t)), 0)
	if !res.Valid {
		t.Fatalf("png: %s", res.Detail)
	}
}

func TestValidatePNGCcorrupt(t *testing.T) {
	good := pngBytes(t)
	res := ValidateDocument("img.png", bytes.NewReader(good[:len(good)/2]), 0)
	if res.Valid {
		t.Fatalf("truncated png must be invalid: %+v", res)
	}
}

func TestValidateJPEG(t *testing.T) {
	res := ValidateDocument("img.jpg", bytes.NewReader(jpegBytes(t)), 0)
	if !res.Valid {
		t.Fatalf("jpeg: %s", res.Detail)
	}
}

// tiffFixture — minimal little-endian TIFF: одна страница, одна полоса.
func tiffFixture(t *testing.T, truncate int) []byte {
	t.Helper()
	buf := new(bytes.Buffer)
	buf.WriteString("II")
	writeU16 := func(v uint16) { binary.Write(buf, binary.LittleEndian, v) }
	writeU32 := func(v uint32) { binary.Write(buf, binary.LittleEndian, v) }
	writeU16(42)  // magic
	writeU32(8)   // IFD0 offset
	writeU16(2)   // entry count
	writeU16(273) // StripOffsets
	writeU16(3)   // SHORT
	writeU32(1)   // count
	writeU32(38)  // value: offset пикселей
	writeU16(279) // StripByteCounts
	writeU16(3)   // SHORT
	writeU32(1)   // count
	writeU32(2)   // value: 2 байта
	writeU32(0)   // next IFD
	buf.WriteString("AB")
	data := buf.Bytes()
	if truncate > 0 && truncate < len(data) {
		data = data[:truncate]
	}
	return data
}

func TestValidateTIFF(t *testing.T) {
	res := ValidateDocument("scan.tif", bytes.NewReader(tiffFixture(t, 0)), 0)
	if !res.Valid {
		t.Fatalf("tiff: %s", res.Detail)
	}
	if res.Pages != 1 {
		t.Fatalf("pages: %d", res.Pages)
	}
}

func TestValidateTIFFTruncated(t *testing.T) {
	res := ValidateDocument("scan.tif", bytes.NewReader(tiffFixture(t, 30)), 0)
	if res.Valid {
		t.Fatalf("truncated tiff must be invalid: %+v", res)
	}
}

func TestValidateTIFFBadBOM(t *testing.T) {
	res := ValidateDocument("scan.tif", bytes.NewReader([]byte("ZZ*\x00\x08\x00\x00\x00")), 0)
	if res.Valid || !strings.Contains(res.Detail, "byte order") {
		t.Fatalf("bad bom: %+v", res)
	}
}

func TestValidateDocSizeLimit(t *testing.T) {
	res := ValidateDocument("a.docx", bytes.NewReader(validDocx(t)), 16)
	if res.Valid || !strings.Contains(res.Detail, "limit") {
		t.Fatalf("size limit: %+v", res)
	}
}
