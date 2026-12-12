package xlsx

import (
	"archive/zip"
	"bytes"
	stdxml "encoding/xml"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

// SheetGrid — строки листа (0-based) → колонки (0-based) → текстовое значение.
type SheetGrid map[int]map[int]string

// ReadSheets — чтение листов XLSX без внешних зависимостей (sharedStrings,
// inlineStr, числовые и строковые ячейки с кэшированным значением).
func ReadSheets(raw []byte) (map[string]SheetGrid, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, err
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[path.Clean(f.Name)] = f
	}
	readXML := func(name string, v any) error {
		f := files[path.Clean(name)]
		if f == nil {
			return fmt.Errorf("xlsx_part_missing: %s", name)
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, 64<<20))
		if err != nil {
			return err
		}
		return stdxml.Unmarshal(data, v)
	}

	var shared []string
	if files["xl/sharedStrings.xml"] != nil {
		// <si> может содержать несколько <r><t> — собираем через токены.
		f := files["xl/sharedStrings.xml"]
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		dec := stdxml.NewDecoder(io.LimitReader(rc, 64<<20))
		var cur strings.Builder
		inSI := false
		for {
			tok, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				rc.Close()
				return nil, err
			}
			switch t := tok.(type) {
			case stdxml.StartElement:
				switch t.Name.Local {
				case "si":
					inSI = true
					cur.Reset()
				case "t":
					if inSI {
						var s string
						if err := dec.DecodeElement(&s, &t); err == nil {
							cur.WriteString(s)
						}
					}
				}
			case stdxml.EndElement:
				if t.Name.Local == "si" && inSI {
					shared = append(shared, cur.String())
					inSI = false
				}
			}
		}
		rc.Close()
	}

	var wb struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			RID  string `xml:"id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := readXML("xl/workbook.xml", &wb); err != nil {
		return nil, err
	}
	var rels struct {
		Items []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := readXML("xl/_rels/workbook.xml.rels", &rels); err != nil {
		return nil, err
	}
	targets := map[string]string{}
	for _, r := range rels.Items {
		t := r.Target
		if strings.HasPrefix(t, "/") {
			t = strings.TrimPrefix(t, "/")
		} else {
			t = path.Join("xl", t)
		}
		targets[r.ID] = path.Clean(t)
	}

	out := map[string]SheetGrid{}
	for _, sh := range wb.Sheets {
		target := targets[sh.RID]
		f := files[target]
		if f == nil {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		sheet, err := parseSheetXML(rc, shared)
		rc.Close()
		if err != nil {
			return nil, err
		}
		out[sh.Name] = sheet
	}
	return out, nil
}

func parseSheetXML(r io.Reader, shared []string) (SheetGrid, error) {
	dec := stdxml.NewDecoder(io.LimitReader(r, 128<<20))
	sheet := SheetGrid{}
	var rowIdx, colIdx int
	var cellRef, cellType string
	var val strings.Builder
	inV, inIS := false, false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case stdxml.StartElement:
			switch t.Name.Local {
			case "row":
				rowIdx++
				colIdx = 0
				for _, a := range t.Attr {
					if a.Name.Local == "r" {
						if n, err := strconv.Atoi(a.Value); err == nil && n > 0 {
							rowIdx = n - 1
						}
					}
				}
				if sheet[rowIdx] == nil {
					sheet[rowIdx] = map[int]string{}
				}
			case "c":
				cellRef, cellType = "", ""
				val.Reset()
				inIS = false
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "r":
						cellRef = a.Value
					case "t":
						cellType = a.Value
					}
				}
				if cellRef != "" {
					colIdx = xlsxColIndex(cellRef)
				}
			case "v":
				inV = true
				val.Reset()
			case "is":
				inIS = true
				val.Reset()
			case "t":
				if inIS {
					var s string
					if err := dec.DecodeElement(&s, &t); err == nil {
						val.WriteString(s)
					}
				}
			}
		case stdxml.CharData:
			if inV {
				val.Write(t)
			}
		case stdxml.EndElement:
			switch t.Name.Local {
			case "v":
				inV = false
			case "is":
				inIS = false
			case "c":
				s := val.String()
				if cellType == "s" {
					if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil && n >= 0 && n < len(shared) {
						s = shared[n]
					}
				}
				if strings.TrimSpace(s) != "" && sheet[rowIdx] != nil {
					sheet[rowIdx][colIdx] = strings.TrimSpace(s)
				}
				colIdx++
			}
		}
	}
	return sheet, nil
}

func xlsxColIndex(ref string) int {
	n := 0
	for _, r := range ref {
		if r >= 'A' && r <= 'Z' {
			n = n*26 + int(r-'A'+1)
		} else if r >= 'a' && r <= 'z' {
			n = n*26 + int(r-'a'+1)
		} else {
			break
		}
	}
	if n == 0 {
		return 0
	}
	return n - 1
}
