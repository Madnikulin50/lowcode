package checkkit

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"
	"path/filepath"
	"strings"
)

// DocKind — класс документа для валидации формата.
type DocKind string

const (
	DocNone   DocKind = ""       // не документ — валидация не применяется
	DocOffice DocKind = "office" // docx/xlsx/pptx/odt/ods
	DocPDF    DocKind = "pdf"
	DocImage  DocKind = "image" // jpg/jpeg/png
	DocTIFF   DocKind = "tiff"  // tif/tiff (сканы)
)

// DocResult — вердикт валидации одного документа.
type DocResult struct {
	Kind   DocKind
	Valid  bool
	Detail string // причина при невалидности / пояснение
	Pages  int    // PDF/TIFF: число страниц (0 — не определено)
}

// DetectDocKind определяет класс документа по имени файла.
func DetectDocKind(name string) DocKind {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".docx", ".xlsx", ".pptx", ".odt", ".ods":
		return DocOffice
	case ".pdf":
		return DocPDF
	case ".jpg", ".jpeg", ".png":
		return DocImage
	case ".tif", ".tiff":
		return DocTIFF
	}
	return DocNone
}

// officeMainParts — обязательные части OOXML/ODF-пакета.
var officeMainParts = map[string][]string{
	".docx": {"[Content_Types].xml", "word/document.xml"},
	".xlsx": {"[Content_Types].xml", "xl/workbook.xml"},
	".pptx": {"[Content_Types].xml", "ppt/presentation.xml"},
	".odt":  {"mimetype", "content.xml"},
	".ods":  {"mimetype", "content.xml"},
}

// ValidateDocument проверяет корректность формата документа потоком.
// Читает до maxBytes; превышение — невалидно (файл обрезан для разбора).
func ValidateDocument(name string, r io.Reader, maxBytes int64) *DocResult {
	kind := DetectDocKind(name)
	if kind == DocNone {
		return &DocResult{Kind: DocNone, Valid: true, Detail: "not a document"}
	}
	if maxBytes <= 0 {
		maxBytes = 64 << 20
	}
	limited := &io.LimitedReader{R: r, N: maxBytes + 1}
	data, err := io.ReadAll(limited)
	if err != nil {
		return &DocResult{Kind: kind, Valid: false, Detail: "read: " + err.Error()}
	}
	if int64(len(data)) > maxBytes {
		return &DocResult{Kind: kind, Valid: false, Detail: fmt.Sprintf("exceeds parse limit %d bytes", maxBytes)}
	}
	switch kind {
	case DocOffice:
		return validateOffice(name, data)
	case DocPDF:
		return validatePDF(data)
	case DocImage:
		return validateRaster(data)
	case DocTIFF:
		return validateTIFF(data)
	}
	return &DocResult{Kind: kind, Valid: true}
}

// validateOffice: валидность zip-контейнера, наличие основных частей,
// well-formedness главного XML.
func validateOffice(name string, data []byte) *DocResult {
	res := &DocResult{Kind: DocOffice}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		res.Detail = "zip: " + err.Error()
		return res
	}
	parts := map[string]bool{}
	for _, f := range zr.File {
		parts[f.Name] = true
	}
	ext := strings.ToLower(filepath.Ext(name))
	for _, need := range officeMainParts[ext] {
		if !parts[need] {
			res.Detail = "missing " + need
			return res
		}
	}
	main := officeMainParts[ext][len(officeMainParts[ext])-1]
	for _, f := range zr.File {
		if f.Name != main {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			res.Detail = "open " + main + ": " + err.Error()
			return res
		}
		body, err := io.ReadAll(io.LimitReader(rc, 32<<20))
		rc.Close()
		if err != nil {
			res.Detail = "read " + main + ": " + err.Error()
			return res
		}
		if err := wellFormedXML(body); err != nil {
			res.Detail = "xml " + main + ": " + err.Error()
			return res
		}
	}
	res.Valid = true
	res.Detail = main + " ok"
	return res
}

// wellFormedXML проверяет, что документ — корректный XML (без схемы).
func wellFormedXML(b []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(b))
	for {
		if _, err := dec.Token(); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// validatePDF: сигнатура в первом килобайте, trailer/startxref/%%EOF,
// число страниц по "/Type /Page".
func validatePDF(data []byte) *DocResult {
	res := &DocResult{Kind: DocPDF}
	head := data
	if len(head) > 1024 {
		head = head[:1024]
	}
	if !bytes.Contains(head, []byte("%PDF-")) {
		res.Detail = "missing %PDF signature"
		return res
	}
	if !bytes.Contains(data, []byte("startxref")) {
		res.Detail = "missing startxref"
		return res
	}
	if !bytes.Contains(data, []byte("trailer")) {
		res.Detail = "missing trailer"
		return res
	}
	tail := data
	if len(tail) > 4096 {
		tail = tail[len(tail)-4096:]
	}
	if !bytes.Contains(tail, []byte("%%EOF")) {
		res.Detail = "missing %%EOF"
		return res
	}
	// "/Type/Page" встречается и в "/Type/Pages" — вычитаем.
	// Пробел после "/Type" у разных генераторов разный — считаем оба варианта.
	pageMarkers := bytes.Count(data, []byte("/Type/Page")) + bytes.Count(data, []byte("/Type /Page"))
	pagesMarkers := bytes.Count(data, []byte("/Type/Pages")) + bytes.Count(data, []byte("/Type /Pages"))
	pages := pageMarkers - pagesMarkers
	if pages < 0 {
		pages = 0
	}
	res.Valid = true
	res.Pages = pages
	res.Detail = fmt.Sprintf("pages=%d", pages)
	return res
}

// validateRaster: полная декодируемость первого кадра PNG/JPEG.
func validateRaster(data []byte) *DocResult {
	res := &DocResult{Kind: DocImage, Pages: 1}
	if _, err := png.Decode(bytes.NewReader(data)); err == nil {
		res.Valid = true
		res.Detail = "png ok"
		return res
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err == nil {
		res.Valid = true
		res.Detail = "jpeg ok"
		return res
	}
	res.Detail = "png/jpeg decode failed"
	return res
}

// TIFF-типы полей и их размеры (classic TIFF, little/big endian).
var tiffTypeSize = map[uint16]uint32{1: 1, 2: 1, 3: 2, 4: 4, 5: 8, 6: 1, 7: 1, 8: 2, 9: 4, 10: 8, 11: 4, 12: 8}

// validateTIFF: заголовок, цепочка IFD (каждая IFD — страница),
// strip offsets/byte counts не выходят за границы файла.
func validateTIFF(data []byte) *DocResult {
	res := &DocResult{Kind: DocTIFF}
	if len(data) < 8 {
		res.Detail = "tiff header too short"
		return res
	}
	var u16 func(off int) uint16
	var u32 func(off int) uint32
	switch {
	case data[0] == 'I' && data[1] == 'I':
		u16 = func(o int) uint16 { return binary.LittleEndian.Uint16(data[o:]) }
		u32 = func(o int) uint32 { return binary.LittleEndian.Uint32(data[o:]) }
	case data[0] == 'M' && data[1] == 'M':
		u16 = func(o int) uint16 { return binary.BigEndian.Uint16(data[o:]) }
		u32 = func(o int) uint32 { return binary.BigEndian.Uint32(data[o:]) }
	default:
		res.Detail = "tiff byte order mark missing"
		return res
	}
	if u16(2) != 42 {
		res.Detail = fmt.Sprintf("tiff magic %d != 42", u16(2))
		return res
	}
	ifd := u32(4)
	for ifd != 0 {
		res.Pages++
		if res.Pages > 100000 {
			res.Detail = "ifd chain too long"
			res.Pages = 0
			return res
		}
		end := int64(ifd) + 2 + int64(u16(int(ifd)))*12 + 4
		if end > int64(len(data)) {
			res.Detail = "ifd beyond EOF"
			return res
		}
		n := int(u16(int(ifd)))
		for i := 0; i < n; i++ {
			e := int(ifd) + 2 + i*12
			tag := u16(e)
			typ := u16(e + 2)
			cnt := u32(e + 4)
			val := u32(e + 8)
			ts, ok := tiffTypeSize[typ]
			if !ok {
				continue
			}
			// StripOffsets(273)/StripByteCounts(279)/TileOffsets(324)/TileByteCounts(325).
			if tag != 273 && tag != 279 && tag != 324 && tag != 325 {
				continue
			}
			total := uint64(cnt) * uint64(ts)
			if total > uint64(len(data)) {
				res.Detail = fmt.Sprintf("tag %d array too large", tag)
				return res
			}
			if total > 4 {
				// Значение — смещение массива; сам массив должен лежать в файле.
				if uint64(val)+total > uint64(len(data)) {
					res.Detail = fmt.Sprintf("tag %d array beyond EOF", tag)
					return res
				}
			}
			// Грубая проверка границ полос для одиночного значения.
			if cnt == 1 {
				lo := uint64(val)
				hi := lo
				if tag == 273 || tag == 324 {
					hi = lo + 1
				}
				if hi > uint64(len(data)) {
					res.Detail = fmt.Sprintf("tag %d points beyond EOF", tag)
					return res
				}
				_ = lo
			}
		}
		ifd = u32(int(ifd) + 2 + n*12)
	}
	if res.Pages == 0 {
		res.Detail = "no ifd found"
		return res
	}
	res.Valid = true
	res.Detail = fmt.Sprintf("pages=%d", res.Pages)
	return res
}
