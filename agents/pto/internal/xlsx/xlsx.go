// Package xlsx — порт cabinet/lib/pto-xlsx.ts: зависимостно-независимый
// OOXML-экспортер черновой ВОР (zip + worksheet XML). Полный набор листов из
// оригинала (21 лист с модулями-подписями) портирован частично: ядро ВОР,
// спецификация, расчёты, комментарии, источники, вопросы, готовность строк.
package xlsx

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"sort"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Meta — метаданные книги (порт meta).
type Meta struct {
	Title       string
	Project     string
	Discipline  string
	Run         int
	Status      string
	CreatedAt   string
	JobID       string
	RuleVersion string
	Summary     string
}

var crcTable = func() []uint32 {
	table := make([]uint32, 256)
	for n := 0; n < 256; n++ {
		c := uint32(n)
		for k := 0; k < 8; k++ {
			if c&1 != 0 {
				c = 0xedb88320 ^ (c >> 1)
			} else {
				c >>= 1
			}
		}
		table[n] = c
	}
	return table
}()

func crc(data []byte) uint32 {
	c := uint32(0xffffffff)
	for _, b := range data {
		c = crcTable[(c^uint32(b))&255] ^ (c >> 8)
	}
	return c ^ 0xffffffff
}

// xml — порт xml(): фильтрация управляющих символов + экранирование.
func xml(v any) string {
	s := []rune(fmt.Sprint(v))
	var out strings.Builder
	count := 0
	for _, c := range s {
		if c == 9 || c == 10 || c == 13 || (c >= 32 && c <= 0xd7ff) || (c >= 0xe000 && 0xfffd >= c) || (c >= 0x10000 && c <= 0x10ffff) {
			out.WriteRune(c)
			count++
			if count >= 32760 {
				break
			}
		}
	}
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return replacer.Replace(out.String())
}

// zipFiles — порт zip(): минимальный zip-писатель (store, без сжатия для
// детерминизма; OOXML принимает и stored entries).
func zipFiles(files map[string]string) []byte {
	var body, directory bytes.Buffer
	offset := 0
	names := []string{}
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	count := 0
	for _, path := range names {
		name := []byte(path)
		data := []byte(files[path])
		checksum := crc(data)
		local := make([]byte, 30)
		binary.LittleEndian.PutUint32(local[0:], 0x04034b50)
		binary.LittleEndian.PutUint16(local[4:], 20)
		binary.LittleEndian.PutUint16(local[6:], 0x800)
		binary.LittleEndian.PutUint16(local[12:], 0x5821)
		binary.LittleEndian.PutUint32(local[14:], checksum)
		binary.LittleEndian.PutUint32(local[18:], uint32(len(data)))
		binary.LittleEndian.PutUint32(local[22:], uint32(len(data)))
		binary.LittleEndian.PutUint16(local[26:], uint16(len(name)))
		body.Write(local)
		body.Write(name)
		body.Write(data)
		central := make([]byte, 46)
		binary.LittleEndian.PutUint32(central[0:], 0x02014b50)
		binary.LittleEndian.PutUint16(central[4:], 20)
		binary.LittleEndian.PutUint16(central[6:], 20)
		binary.LittleEndian.PutUint16(central[8:], 0x800)
		binary.LittleEndian.PutUint16(central[14:], 0x5821)
		binary.LittleEndian.PutUint32(central[16:], checksum)
		binary.LittleEndian.PutUint32(central[20:], uint32(len(data)))
		binary.LittleEndian.PutUint32(central[24:], uint32(len(data)))
		binary.LittleEndian.PutUint16(central[28:], uint16(len(name)))
		binary.LittleEndian.PutUint32(central[42:], uint32(offset))
		directory.Write(central)
		directory.Write(name)
		offset += 30 + len(name) + len(data)
		count++
	}
	end := make([]byte, 22)
	binary.LittleEndian.PutUint32(end[0:], 0x06054b50)
	binary.LittleEndian.PutUint16(end[8:], uint16(count))
	binary.LittleEndian.PutUint16(end[10:], uint16(count))
	binary.LittleEndian.PutUint32(end[12:], uint32(directory.Len()))
	binary.LittleEndian.PutUint32(end[16:], uint32(offset))
	var out bytes.Buffer
	out.Write(body.Bytes())
	out.Write(directory.Bytes())
	out.Write(end)
	return out.Bytes()
}

func col(i int) string { return string(rune('A' + i)) }

var safeNumberRe = regexpSafeNumber()

func regexpSafeNumber() func(v any) bool {
	return func(v any) bool {
		s, ok := v.(string)
		if !ok {
			return false
		}
		matched, err := regexpMatch(`^-?\d+(?:\.\d+)?$`, s)
		if err != nil || !matched {
			return false
		}
		digits := strings.ReplaceAll(strings.ReplaceAll(s, "-", ""), ".", "")
		digits = strings.TrimLeft(digits, "0")
		if len(digits) > 15 {
			return false
		}
		return true
	}
}

// cell — порт cell()/textCell().
func cell(i, n int, value any, style int) string {
	if m, ok := value.(pyx.M); ok {
		if f, ok := m["formula"].(string); ok {
			v := fmt.Sprint(m["value"])
			abs := false
			if fv, err := parseFloat(v); err == nil && fv != 0 && (fv < 1e-6 && fv > -1e-6) {
				abs = true
			}
			s := style
			if abs {
				s = 6
			}
			return fmt.Sprintf(`<c r="%s%d" s="%d"><f>%s</f><v>%s</v></c>`, col(i), n, s, xml(f), xml(v))
		}
	}
	if _, isNum := value.(float64); isNum || (safeNumberRe(value) && (style == 3 || style == 4)) {
		v := fmt.Sprint(value)
		tiny := false
		if fv, err := parseFloat(v); err == nil && fv != 0 && (fv < 1e-6 && fv > -1e-6) {
			tiny = true
		}
		s := style
		if tiny {
			s = 6
		}
		return fmt.Sprintf(`<c r="%s%d" s="%d"><v>%s</v></c>`, col(i), n, s, xml(v))
	}
	return fmt.Sprintf(`<c r="%s%d" s="%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, col(i), n, style, xml(value))
}

func parseFloat(s string) (float64, error) {
	var f float64
	_, err := fmt.Sscanf(s, "%g", &f)
	return f, err
}

func regexpMatch(pattern, s string) (bool, error) {
	// Мини-матчер только для safeNumber-шаблона.
	if pattern != `^-?\d+(?:\.\d+)?$` {
		return false, fmt.Errorf("unsupported pattern")
	}
	if s == "" {
		return false, nil
	}
	i := 0
	if s[0] == '-' {
		i++
	}
	digits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
		digits++
	}
	if digits == 0 {
		return false, nil
	}
	if i < len(s) && s[i] == '.' {
		i++
		frac := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
			frac++
		}
		if frac == 0 {
			return false, nil
		}
	}
	return i == len(s), nil
}

// Sheet — лист книги.
type Sheet struct {
	Name    string
	Title   string
	Width   []int
	Lines   []string
	Last    int
	Filter  bool
	Headers []string
	Meta    Meta
}

// Workbook — набор листов.
type Workbook struct {
	Sheets []*Sheet
	Meta   Meta
}

// NewWorkbook — конструктор.
func NewWorkbook(meta Meta) *Workbook { return &Workbook{Meta: meta} }

// AddSheet — порт sheet(): заголовки и шапка.
func (w *Workbook) AddSheet(name, title string, headers []string, widths []int, filter bool) *Sheet {
	s := &Sheet{Name: name, Width: widths, Filter: filter, Headers: headers, Meta: w.Meta}
	w.Sheets = append(w.Sheets, s)
	s.Append([]any{title}, 1, nil)
	s.Append([]any{"", w.Meta.Title, w.Meta.Project, "", "", w.Meta.Discipline}, 0, nil)
	s.Append([]any{"", fmt.Sprintf("Запуск %d · %s", w.Meta.Run, w.Meta.Status), "", "", "", w.Meta.CreatedAt}, 0, nil)
	s.Append([]any{w.Meta.Summary}, 0, nil)
	s.Append([]any{"", "Методика: " + w.Meta.RuleVersion, "", "", "", "Задание: " + w.Meta.JobID}, 0, nil)
	headerRow := make([]any, len(headers))
	for i, h := range headers {
		headerRow[i] = h
	}
	s.Append(headerRow, 2, nil)
	return s
}

// Append — порт append().
func (s *Sheet) Append(values []any, style int, styles map[int]int) int {
	s.Last++
	n := s.Last
	lines := 1
	for i, v := range values {
		if text, ok := v.(string); ok {
			width := 40
			if i < len(s.Width) {
				width = s.Width[i]
			}
			chunk := width - 2
			if chunk < 8 {
				chunk = 8
			}
			count := 0
			for _, l := range strings.Split(text, "\n") {
				c := len(l) / chunk
				if len(l)%chunk != 0 || c == 0 {
					c++
				}
				count += c
			}
			if count > lines {
				lines = count
			}
		}
	}
	height := 26
	switch {
	case n == 1:
		height = 30
	case n == 4:
		height = len(s.Meta.Summary)/130*15 + 15
		if height < 32 {
			height = 32
		}
		if height > 120 {
			height = 120
		}
	case style == 2:
		height = 32
	default:
		height = lines*14 + 10
		if height < 26 {
			height = 26
		}
		if height > 409 {
			height = 409
		}
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf(`<row r="%d" ht="%d" customHeight="1">`, n, height))
	for i, v := range values {
		st := style
		if styles != nil {
			if custom, ok := styles[i]; ok {
				st = custom
			}
		}
		sb.WriteString(cell(i, n, v, st))
	}
	sb.WriteString("</row>")
	s.Lines = append(s.Lines, sb.String())
	return n
}

// Render — порт render().
func (s *Sheet) Render() string {
	lastCol := col(len(s.Width) - 1)
	var sb strings.Builder
	sb.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	sb.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">`)
	sb.WriteString(fmt.Sprintf(`<dimension ref="A1:%s%d"/>`, lastCol, s.Last))
	sb.WriteString(`<sheetViews><sheetView workbookViewId="0" showGridLines="0"><pane ySplit="6" topLeftCell="A7" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews>`)
	sb.WriteString(`<sheetFormatPr defaultRowHeight="26"/><cols>`)
	for i, w := range s.Width {
		sb.WriteString(fmt.Sprintf(`<col min="%d" max="%d" width="%d" customWidth="1"/>`, i+1, i+1, w))
	}
	sb.WriteString(`</cols><sheetData>`)
	sb.WriteString(strings.Join(s.Lines, ""))
	sb.WriteString(`</sheetData>`)
	if s.Filter {
		sb.WriteString(fmt.Sprintf(`<autoFilter ref="A6:%s%d"/>`, lastCol, s.Last))
	}
	sb.WriteString(fmt.Sprintf(`<mergeCells count="2"><mergeCell ref="A1:%s1"/><mergeCell ref="A4:%s4"/></mergeCells>`, lastCol, lastCol))
	sb.WriteString(`<pageSetup orientation="landscape" paperSize="9" fitToWidth="1" fitToHeight="0"/></worksheet>`)
	return sb.String()
}

// Bytes — сборка книги (порт финального zip сборщика vorWorkbook).
func (w *Workbook) Bytes() []byte {
	files := map[string]string{}
	files["_rels/.rels"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`
	files["docProps/core.xml"] = fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><cp:coreProperties xmlns:cp="http://schemas.openxmlformats.org/package/2006/metadata/core-properties" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:dcterms="http://purl.org/dc/terms/" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance"><dc:title>%s</dc:title><dc:creator>ПТО · низкокодовая платформа</dc:creator></cp:coreProperties>`, xml(w.Meta.Title))
	workbookSheets := strings.Builder{}
	rels := strings.Builder{}
	for i, s := range w.Sheets {
		workbookSheets.WriteString(fmt.Sprintf(`<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, xml(s.Name), i+1, i+1))
		rels.WriteString(fmt.Sprintf(`<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, i+1, i+1))
		files[fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1)] = s.Render()
	}
	files["xl/workbook.xml"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>` + workbookSheets.String() + `</sheets></workbook>`
	files["xl/_rels/workbook.xml.rels"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`
	files["xl/styles.xml"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><styleSheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><fonts count="1"><font><sz val="10"/><name val="Calibri"/></font></fonts><fills count="1"><fill><patternFill patternType="none"/></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/></cellXfs></styleSheet>`
	files["[Content_Types].xml"] = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` + func() string {
		var out strings.Builder
		for i := range w.Sheets {
			out.WriteString(fmt.Sprintf(`<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, i+1))
		}
		return out.String()
	}() + `</Types>`
	return zipFiles(files)
}

var _ = flate.BestSpeed
