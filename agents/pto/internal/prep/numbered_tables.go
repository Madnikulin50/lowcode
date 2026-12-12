package prep

import (
	"bytes"
	"encoding/xml"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// NumberedRow — строка нумерованной таблицы работ/материалов, извлечённая
// геометрически по координатам слов (pdftotext -bbox-layout).
type NumberedRow struct {
	Num       int
	Name      string
	Quantity  string
	Unit      string
	Statement string
}

type bboxWord struct {
	X0, Y0, X1, Y1 float64
	Text           string
}

var (
	intWordRe  = regexp.MustCompile(`^\d{1,2}$`)
	numWordRe  = regexp.MustCompile(`^\d+(?:[.,]\d+)?$`)
	stampWords = map[string]bool{
		"Инв.": true, "Подпись": true, "Взам.": true, "Согласовано": true,
		"Шифр:6/26-ПР": true, "Шифр": true, "Формат": true, "Изм.": true,
		"Лист": true, "Листов": true, "Стадия": true, "Разраб.": true,
		"ГАП": true, "ГИП": true, "Дата": true, "№док": true, "Кол-во": true,
	}
)

// ExtractNumberedTableRows — восстанавливает последовательные нумерованные
// строки таблицы (1..N, N >= 3) по координатам слов одностраничного PDF.
// В отличие от линейного текста, устойчиво к многострочным ячейкам и
// перемешанному content-stream экспорту САПР: номер строки и её количество
// связываются по близости координаты строки (±3 pt), а наименование собирается
// из слов колонки между соседними номерами.
func ExtractNumberedTableRows(pagePDF []byte) []NumberedRow {
	binary, err := exec.LookPath("pdftotext")
	if err != nil {
		return nil
	}
	tmp, err := os.CreateTemp("", "pto-bbox-*.pdf")
	if err != nil {
		return nil
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(pagePDF); err != nil {
		_ = tmp.Close()
		return nil
	}
	_ = tmp.Close()
	out, err := exec.Command(binary, "-bbox-layout", tmp.Name(), "-").Output()
	if err != nil {
		return nil
	}
	return ParseBBoxNumberedRows(out)
}

// NumberedTableEvidenceLines — строки nativeLines с точными токенами количеств
// из геометрического разбора таблицы. Линейный GetPlainText САПР разносит ячейки
// по разным строкам, а фильтр номеров страниц (^\d+$) удаляет одиночную «1» из
// «1 шт.»; координатный разбор возвращает точную пару число + единица.
func NumberedTableEvidenceLines(pagePDF []byte) pyx.L {
	rows := ExtractNumberedTableRows(pagePDF)
	if len(rows) == 0 {
		return nil
	}
	out := make(pyx.L, 0, len(rows))
	for _, r := range rows {
		id := "t" + strconv.Itoa(r.Num)
		out = append(out, pyx.M{
			"id":     id,
			"text":   r.Name + " — " + r.Quantity + " " + r.Unit,
			"bboxPt": pyx.L{0, 0, 0, 0},
			"tokens": pyx.L{pyx.M{
				"id": id + ":0", "literal": r.Quantity, "unit": r.Unit,
				"bboxPt": pyx.L{0, 0, 0, 0},
			}},
		})
	}
	return out
}

func ParseBBoxNumberedRows(xhtml []byte) []NumberedRow {
	words := parseBBoxWords(xhtml)
	if len(words) < 10 {
		return nil
	}
	// Кандидаты в номера строк: отдельные целые числа 1..99.
	type anchor struct {
		num  int
		x, y float64
		w    bboxWord
	}
	var ints []anchor
	for _, w := range words {
		if intWordRe.MatchString(w.Text) {
			n, _ := strconv.Atoi(w.Text)
			ints = append(ints, anchor{num: n, x: w.X0, y: w.Y0, w: w})
		}
	}
	// Ищем самую длинную последовательность 1..N вдоль вертикали или горизонтали.
	best := []anchor{}
	for _, start := range ints {
		if start.num != 1 {
			continue
		}
		for _, axis := range []string{"y", "x"} {
			seq := []anchor{start}
			for n := 2; n <= 99; n++ {
				prev := seq[len(seq)-1]
				found := false
				for _, cand := range ints {
					if cand.num != n {
						continue
					}
					if axis == "y" && abs(cand.x-prev.x) <= 6 && cand.y-prev.y >= 8 && cand.y-prev.y <= 80 {
						seq = append(seq, cand)
						found = true
						break
					}
					if axis == "x" && abs(cand.y-prev.y) <= 6 && cand.x-prev.x >= 8 && cand.x-prev.x <= 120 {
						seq = append(seq, cand)
						found = true
						break
					}
				}
				if !found {
					break
				}
			}
			if len(seq) > len(best) {
				best = seq
			}
		}
	}
	if len(best) < 3 {
		return nil
	}
	vertical := true
	if len(best) >= 2 && abs(best[1].y-best[0].y) < 6 && abs(best[1].x-best[0].x) >= 8 {
		vertical = false
	}
	numCol := 0.0
	for _, a := range best {
		if vertical {
			numCol += a.x
		} else {
			numCol += a.y
		}
	}
	numCol /= float64(len(best))

	// Ищем колонку количеств: число + единица на той же строке (±3 pt).
	type qtyHit struct {
		x, y float64
		val  string
		unit string
	}
	hits := map[int]qtyHit{}
	qtyXSum := 0.0
	for i, a := range best {
		for j, w := range words {
			if !numWordRe.MatchString(w.Text) {
				continue
			}
			var cross float64
			var along float64
			if vertical {
				cross = abs(w.Y0 - a.y)
				along = w.X0 - a.x
			} else {
				cross = abs(w.X0 - a.x)
				along = w.Y0 - a.y
			}
			if cross > 3.5 || along < 30 || along > 600 {
				continue
			}
			// Справа от числа (вдоль колонки количества) должна быть единица.
			for _, u := range words[j+1:] {
				var uCross, uAlong float64
				if vertical {
					uCross = abs(u.Y0 - w.Y0)
					uAlong = u.X0 - w.X1
				} else {
					uCross = abs(u.X0 - w.X0)
					uAlong = u.Y0 - w.Y1
				}
				if uCross <= 3.5 && uAlong >= -6 && uAlong <= 12 {
					if unit := normalizeTableUnit(u.Text); unit != "" {
						rawNum := strings.ReplaceAll(strings.ReplaceAll(w.Text, "\u00a0", ""), ",", ".")
						f, err := strconv.ParseFloat(rawNum, 64)
						if err == nil && f >= 0 {
							hits[i] = qtyHit{x: w.X0, y: w.Y0, val: strconv.FormatFloat(f, 'f', -1, 64), unit: unit}
							qtyXSum += w.X0
						}
						break
					}
				}
				if uAlong > 20 {
					break
				}
			}
		}
	}
	if len(hits)*5 < len(best)*4 {
		return nil
	}
	qtyCol := qtyXSum / float64(len(hits))
	nameMin := numCol + 12
	nameMax := qtyCol - 12

	sort.Slice(best, func(i, j int) bool {
		if vertical {
			return best[i].y < best[j].y
		}
		return best[i].x < best[j].x
	})
	out := make([]NumberedRow, 0, len(best))
	for i, a := range best {
		h, ok := hits[i]
		if !ok {
			continue
		}
		// Ячейка наименования вертикально центрирована относительно номера
		// строки: граница между соседними строками — середина между номерами.
		var lo, hi float64
		if vertical {
			lo = a.y - 16
			if i > 0 {
				lo = (best[i-1].y + a.y) / 2
			}
			hi = a.y + 24
			if i+1 < len(best) {
				hi = (a.y + best[i+1].y) / 2
			}
		} else {
			lo = a.x - 16
			if i > 0 {
				lo = (best[i-1].x + a.x) / 2
			}
			hi = a.x + 40
			if i+1 < len(best) {
				hi = (a.x + best[i+1].x) / 2
			}
		}
		var nameWords []bboxWord
		for _, w := range words {
			var along, cross float64
			if vertical {
				along = w.Y0
				cross = (w.X0 + w.X1) / 2
			} else {
				along = w.X0
				cross = (w.Y0 + w.Y1) / 2
			}
			if along < lo || along >= hi || cross < nameMin || cross > nameMax {
				continue
			}
			if stampWords[w.Text] || intWordRe.MatchString(w.Text) && abs(cross-numCol) < 12 {
				continue
			}
			nameWords = append(nameWords, w)
		}
		sort.Slice(nameWords, func(i, j int) bool {
			var ai, aj, bi, bj float64
			if vertical {
				ai, aj, bi, bj = nameWords[i].Y0, nameWords[i].X0, nameWords[j].Y0, nameWords[j].X0
			} else {
				ai, aj, bi, bj = nameWords[i].X0, nameWords[i].Y0, nameWords[j].X0, nameWords[j].Y0
			}
			if abs(ai-bi) > 4 {
				return ai < bi
			}
			return aj < bj
		})
		var sb strings.Builder
		var prevY float64
		for k, w := range nameWords {
			cur := w.Y0
			if !vertical {
				cur = w.X0
			}
			if k > 0 && abs(cur-prevY) > 4 {
				sb.WriteString(" ")
			} else if k > 0 {
				sb.WriteString(" ")
			}
			sb.WriteString(w.Text)
			prevY = cur
		}
		name := cleanTableName(sb.String())
		if name == "" {
			continue
		}
		_ = h
		out = append(out, NumberedRow{
			Num: a.num, Name: name, Quantity: hits[i].val, Unit: hits[i].unit,
			Statement: name + ": " + hits[i].val + " " + hits[i].unit,
		})
	}
	if len(out) < 3 {
		return nil
	}
	return out
}

func parseBBoxWords(xhtml []byte) []bboxWord {
	dec := xml.NewDecoder(bytes.NewReader(xhtml))
	var out []bboxWord
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "word" {
			continue
		}
		w := bboxWord{}
		for _, attr := range se.Attr {
			f, _ := strconv.ParseFloat(attr.Value, 64)
			switch attr.Name.Local {
			case "xMin":
				w.X0 = f
			case "yMin":
				w.Y0 = f
			case "xMax":
				w.X1 = f
			case "yMax":
				w.Y1 = f
			}
		}
		var sb strings.Builder
		for {
			t, err := dec.Token()
			if err != nil {
				break
			}
			if ch, ok := t.(xml.CharData); ok {
				sb.Write(ch)
			} else if ee, ok := t.(xml.EndElement); ok && ee.Name.Local == "word" {
				break
			}
		}
		w.Text = strings.TrimSpace(sb.String())
		if w.Text != "" {
			out = append(out, w)
		}
	}
	return out
}

func normalizeTableUnit(u string) string {
	s := strings.ToLower(strings.TrimSpace(u))
	switch s {
	case "м²", "м2", "m2", "²м":
		return "м²"
	case "м³", "м3", "m3", "³м":
		return "м³"
	case "м.п", "м.п.", "п.м", "п.м.", "мп":
		return "м.п"
	case "шт", "шт.":
		return "шт"
	case "компл", "компл.":
		return "компл"
	case "кг":
		return "кг"
	case "л":
		return "л"
	case "м":
		return "м"
	}
	return ""
}

var materialNouns = []string{
	"кирпич", "раствор", "сетка", "труба", "поликарбонат", "щебень", "песок",
	"бетон", "бортовой камень", "геотекстиль", "анкер", "герметик", "плитка",
	"обойма", "гидроизоляц", "листовой металл", "штукатурный раствор",
	"сварной шов", "штукатурный слой", "уклонообразующий", "ж/б армированная плита",
}

// IsMaterialName — наименование похоже на материал/слоёвку узла, а не на
// самостоятельную строку работ ВОР.
func IsMaterialName(name string) bool {
	low := strings.ToLower(name)
	for _, noun := range materialNouns {
		if strings.Contains(low, noun) {
			return true
		}
	}
	return false
}

// LooksLikeMaterialRows — большинство строк таблицы являются материалами,
// а не самостоятельными работами ВОР (спецификация к узлу).
func LooksLikeMaterialRows(rows []NumberedRow) bool {
	if len(rows) == 0 {
		return false
	}
	hits := 0
	for _, r := range rows {
		low := strings.ToLower(r.Name)
		for _, noun := range materialNouns {
			if strings.Contains(low, noun) {
				hits++
				break
			}
		}
	}
	return hits*2 >= len(rows)
}

func cleanTableName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, " \t—–-:;")
	return s
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
