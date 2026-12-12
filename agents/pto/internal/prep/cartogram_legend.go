package prep

import (
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

var (
	joinedQtyRe = regexp.MustCompile(`(?i)^(\d+(?:[.,]\d+)?)(м²|м2|²м|м³|м3|³м|п\.?м\.?|м\.?п\.?|мп|шт\.?)$`)
	unitOnlyRe  = regexp.MustCompile(`(?i)^(м²|м2|²м|м³|м3|³м|п\.?м\.?|м\.?п\.?|мп|шт\.?)$`)
)

func bboxWordsOfPage(pagePDF []byte) []bboxWord {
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
	return parseBBoxWords(out)
}

// ExtractCartogramLegendRows — геометрический разбор условных обозначений
// картограммы дефектов: «- наименование <число><единица>». На двухколоночных
// легендах САПР порядок чтения — сначала левая колонка сверху вниз, затем правая.
func ExtractCartogramLegendRows(pagePDF []byte) []NumberedRow {
	return ParseBBoxCartogramLegend(bboxWordsOfPage(pagePDF))
}

type cartogramHit struct {
	bulletX, bulletY float64
	qtyX             float64
	name             string
	quantity         string
	unit             string
}

func ParseBBoxCartogramLegend(words []bboxWord) []NumberedRow {
	if len(words) < 5 {
		return nil
	}
	type qtyWord struct {
		x0, x1, y0 float64
		val, unit  string
	}
	var quantities []qtyWord
	for _, w := range words {
		if m := joinedQtyRe.FindStringSubmatch(w.Text); m != nil {
			u := normalizeTableUnit(m[2])
			if u == "" {
				continue
			}
			raw := strings.ReplaceAll(m[1], ",", ".")
			if f, err := strconv.ParseFloat(raw, 64); err == nil && f >= 0 {
				quantities = append(quantities, qtyWord{x0: w.X0, x1: w.X1, y0: w.Y0, val: strconv.FormatFloat(f, 'f', -1, 64), unit: u})
			}
			continue
		}
		if !numWordRe.MatchString(w.Text) {
			continue
		}
		for _, u := range words {
			if u.X0 < w.X1 || u.X0-w.X1 > 20 || abs(u.Y0-w.Y0) > 3.0 {
				continue
			}
			if un := normalizeTableUnit(u.Text); un != "" && unitOnlyRe.MatchString(u.Text) {
				if f, err := strconv.ParseFloat(strings.ReplaceAll(w.Text, ",", "."), 64); err == nil && f >= 0 {
					quantities = append(quantities, qtyWord{x0: w.X0, x1: u.X1, y0: w.Y0, val: strconv.FormatFloat(f, 'f', -1, 64), unit: un})
				}
				break
			}
		}
	}
	if len(quantities) == 0 {
		return nil
	}
	isStamp := func(t string) bool {
		if stampWords[t] || t == "-" || t == "–" || t == "—" || t == "*" || strings.HasPrefix(t, "Примечание") {
			return true
		}
		return joinedQtyRe.MatchString(t) || unitOnlyRe.MatchString(t)
	}
	var hits []cartogramHit
	for _, b := range words {
		if b.Text != "-" && b.Text != "–" {
			continue
		}
		var best *qtyWord
		for i := range quantities {
			q := &quantities[i]
			if q.x0 <= b.X0+30 || q.x0-b.X0 > 900 || abs(q.y0-b.Y0) > 3.5 {
				continue
			}
			if best == nil || q.x0 < best.x0 {
				best = q
			}
		}
		if best == nil {
			continue
		}
		var nameWords []bboxWord
		for _, w := range words {
			if w.X0 <= b.X0+5 || w.X0 >= best.x0-5 || abs(w.Y0-b.Y0) > 4.0 || isStamp(w.Text) {
				continue
			}
			nameWords = append(nameWords, w)
		}
		sort.Slice(nameWords, func(i, j int) bool { return nameWords[i].X0 < nameWords[j].X0 })
		var parts []string
		for _, w := range nameWords {
			parts = append(parts, w.Text)
		}
		name := cleanTableName(strings.Join(parts, " "))
		if utf8Len(name) < 6 {
			continue
		}
		// Перенос наименования на следующую строку той же колонки (без маркера и числа).
		var cont []bboxWord
		for _, w := range words {
			if w.Y0 <= b.Y0+8 || w.Y0 > b.Y0+22 || w.X0 < b.X0+40 || w.X0 >= best.x0-5 || isStamp(w.Text) || numWordRe.MatchString(w.Text) {
				continue
			}
			anotherBullet := false
			for _, b2 := range words {
				if (b2.Text == "-" || b2.Text == "–") && abs(b2.Y0-w.Y0) <= 4 && b2.X0 < w.X0 {
					anotherBullet = true
					break
				}
			}
			if !anotherBullet {
				cont = append(cont, w)
			}
		}
		if len(cont) > 0 {
			sort.Slice(cont, func(i, j int) bool {
				if abs(cont[i].Y0-cont[j].Y0) > 4 {
					return cont[i].Y0 < cont[j].Y0
				}
				return cont[i].X0 < cont[j].X0
			})
			var cp []string
			for _, w := range cont {
				cp = append(cp, w.Text)
			}
			if extra := cleanTableName(strings.Join(cp, " ")); extra != "" {
				name += " " + extra
			}
		}
		hits = append(hits, cartogramHit{bulletX: b.X0, bulletY: b.Y0, qtyX: best.x0, name: name, quantity: best.val, unit: best.unit})
	}
	if len(hits) == 0 {
		return nil
	}
	sort.Slice(hits, func(i, j int) bool {
		ci, cj := hits[i].bulletX >= 500, hits[j].bulletX >= 500
		if ci != cj {
			return !ci
		}
		if abs(hits[i].bulletY-hits[j].bulletY) > 4 {
			return hits[i].bulletY < hits[j].bulletY
		}
		return hits[i].bulletX < hits[j].bulletX
	})
	out := make([]NumberedRow, 0, len(hits))
	for i, h := range hits {
		out = append(out, NumberedRow{
			Num: i + 1, Name: h.name, Quantity: h.quantity, Unit: h.unit,
			Statement: h.name + ": " + h.quantity + " " + h.unit,
		})
	}
	return out
}

// CartogramLegendEvidenceLines — точные строки и токены легенды картограммы
// для numericSourceReview и текста страницы в промпте.
func CartogramLegendEvidenceLines(pagePDF []byte) pyx.L {
	rows := ExtractCartogramLegendRows(pagePDF)
	if len(rows) == 0 {
		return nil
	}
	out := make(pyx.L, 0, len(rows))
	for _, r := range rows {
		id := "c" + strconv.Itoa(r.Num)
		out = append(out, pyx.M{
			"id":     id,
			"text":   "- " + r.Name + " " + r.Quantity + " " + r.Unit,
			"bboxPt": pyx.L{0, 0, 0, 0},
			"tokens": pyx.L{pyx.M{
				"id": id + ":0", "literal": r.Quantity, "unit": r.Unit,
				"bboxPt": pyx.L{0, 0, 0, 0},
			}},
		})
	}
	return out
}

func utf8Len(s string) int { return len([]rune(s)) }
