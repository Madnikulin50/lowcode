// Порт page_reading.py: source-bound подсказки страниц (числа с привязкой к
// месту), никогда не инженерные факты и не вызовы провайдера.
package prep

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ledongthuc/pdf"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// ReadingNumber — порт NUMBER. RE2 не поддерживает lookbehind — граница
// задана явной группой (Unicode-aware, как в Python).
var ReadingNumber = regexp.MustCompile(`(^|[^0-9A-Za-zА-Яа-яЁё_])([+\-−]?\d+(?:[.,]\d+)?)`)

// ReadingUnit — порт UNIT (lookahead заменён явной группой).
var ReadingUnit = regexp.MustCompile(`(?i)^\s*(л/м[²2]|l/m[²2]|мм|см|mm|cm|м[²³23]|m[²³23]|м\.?\s*п\.?|п\.?\s*м\.?|м|m|%|шт)([^а-яa-zА-ЯA-Z]|$)`)

// findNumbers — индексы числовых токенов (группа 2).
func findNumbers(text string) [][2]int {
	out := [][2]int{}
	for _, m := range ReadingNumber.FindAllStringSubmatchIndex(text, -1) {
		out = append(out, [2]int{m[4], m[5]})
	}
	return out
}

// wireNumbers — порт wire_numbers(): округление координат до 4 знаков.
func wireNumbers(value any) any {
	switch v := value.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			panic(prepErr("reading_coordinate_invalid"))
		}
		rounded := math.Round(v*10000) / 10000
		if rounded == math.Trunc(rounded) {
			return int64(rounded)
		}
		return rounded
	case pyx.L:
		out := pyx.L{}
		for _, item := range v {
			out = append(out, wireNumbers(item))
		}
		return out
	case pyx.M:
		out := pyx.M{}
		for k, item := range v {
			out[k] = wireNumbers(item)
		}
		return out
	default:
		return value
	}
}

func box4(x0, y0, x1, y1 float64) pyx.L {
	return pyx.L{round4(x0), round4(y0), round4(x1), round4(y1)}
}

func round4(v float64) any {
	rounded := math.Round(v*10000) / 10000
	if rounded == math.Trunc(rounded) {
		return int64(rounded)
	}
	return rounded
}

// rescuePrepText — текст подготовки как спасение при битых native-строках:
// включается только при replacement-символе в извлечённых строках (битая
// шрифтовая кодировка), иначе пусто — без дублирования контекста.
func rescuePrepText(text string, native pyx.L) string {
	garbled := false
	for _, lAny := range native {
		if lm, ok := lAny.(pyx.M); ok && strings.Contains(pyx.GetS(lm, "text"), "\uFFFD") {
			garbled = true
			break
		}
	}
	if !garbled || strings.TrimSpace(text) == "" {
		return ""
	}
	// 32 КБ ≈ 8–10 тыс. токенов кириллицы — полная таблица КП на одной
	// странице (7+ КБ) помещается без обрезки; раньше 6 КБ резали таблицу
	// на строке 22 и композитор останавливался с missing_source.
	const budget = 32 * 1024
	if len(text) > budget {
		text = text[:budget] + "\n… [текст страницы обрезан]"
	}
	return text
}

// readingLine — native/ocr строка с токенами.
func readingTokens(prefix string, lineIdx int, text string, x0, y0, x1, y1 float64) pyx.L {
	tokens := pyx.L{}
	for i, match := range findNumbers(text) {
		literal := text[match[0]:match[1]]
		// Позиция токена — пропорционально внутри строки (span-level precision).
		start := x0 + (x1-x0)*float64(match[0])/float64(len(text))
		end := x0 + (x1-x0)*float64(match[1])/float64(len(text))
		var unit any
		if u := ReadingUnit.FindStringSubmatch(text[match[1]:]); u != nil {
			unit = u[1]
		}
		tokens = append(tokens, pyx.M{"id": prefix + itoa(lineIdx) + ":" + itoa(i), "literal": literal,
			"unit": unit, "bboxPt": box4(start, y0, end, y1)})
	}
	return tokens
}

type readingSpan struct {
	x, y, w, size float64
	s             string
}

// safeLedongthucPage — ledongthuc/pdf паникует ("pred") на неподдерживаемых
// фильтрах потоков САПР; перехватываем панику, чтобы сработал fallback на
// pdftotext/nativeText вместо остановки всего задания (page_reading_failed).
func safeLedongthucPage(page pdf.Page) (spans []readingSpan, plain string) {
	defer func() { _ = recover() }()
	for _, t := range page.Content().Text {
		spans = append(spans, readingSpan{t.X, t.Y, t.W, t.FontSize, t.S})
	}
	plain, _ = page.GetPlainText(nil)
	return spans, plain
}

func safePageMediaBox(page pdf.Page) (w, h float64) {
	defer func() { _ = recover() }()
	return pageMediaBox(page)
}

// ExtractReadingPage — порт extract_page(): пересборка из точного одностраничного PDF.
func ExtractReadingPage(raw []byte, preparedPage pyx.M, runOcr bool) pyx.M {
	digest := sha256.Sum256(raw)
	digestHex := hex.EncodeToString(digest[:])
	reader, err := pdf.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		panic(prepErr("reading_page_not_single"))
	}
	if reader.NumPage() != 1 {
		panic(prepErr("reading_page_not_single"))
	}
	page := reader.Page(1)
	native := pyx.L{}
	{
		spans, plain := safeLedongthucPage(page)
		if strings.TrimSpace(plain) == "" {
			// ledongthuc паникует ("pred") на части фильтров потоков САПР —
			// извлекаем текст poppler'ом либо используем уже готовый nativeText.
			if pt, err := pdftotextExtract(raw); err == nil {
				plain = pt
			}
		}
		if strings.TrimSpace(plain) == "" {
			plain = pyx.GetS(preparedPage, "nativeText")
		}
		textLines := []string{}
		for _, l := range strings.Split(plain, "\n") {
			if strings.TrimSpace(l) != "" {
				textLines = append(textLines, l)
			}
		}
		widthPt, heightPt := safePageMediaBox(page)
		// Группировка glyph-спанов в строки по Y (допуск 2pt).
		type glyphLine struct {
			y      float64
			glyphs []readingSpan
		}
		glyphLines := []glyphLine{}
		for _, t := range spans {
			if strings.TrimSpace(t.s) == "" {
				continue
			}
			placed := false
			for i := range glyphLines {
				if math.Abs(glyphLines[i].y-t.y) <= 2 {
					glyphLines[i].glyphs = append(glyphLines[i].glyphs, t)
					placed = true
					break
				}
			}
			if !placed {
				glyphLines = append(glyphLines, glyphLine{t.y, []readingSpan{t}})
			}
		}
		sort.Slice(glyphLines, func(i, j int) bool { return glyphLines[i].y > glyphLines[j].y })
		usable := len(glyphLines) > 0
		for _, gl := range glyphLines {
			x0, x1 := math.MaxFloat64, 0.0
			for _, g := range gl.glyphs {
				if g.x < x0 {
					x0 = g.x
				}
				if g.x+g.w > x1 {
					x1 = g.x + g.w
				}
			}
			if x1-x0 <= 0 {
				usable = false
			}
		}
		if usable {
			for li, gl := range glyphLines {
				sort.Slice(gl.glyphs, func(i, j int) bool { return gl.glyphs[i].x < gl.glyphs[j].x })
				text := ""
				x0, y0, x1, y1 := math.MaxFloat64, math.MaxFloat64, 0.0, 0.0
				for _, g := range gl.glyphs {
					text += g.s
					if g.x < x0 {
						x0 = g.x
					}
					if g.x+g.w > x1 {
						x1 = g.x + g.w
					}
					top := g.y + g.size
					if g.y < y0 {
						y0 = g.y
					}
					if top > y1 {
						y1 = top
					}
				}
				if strings.TrimSpace(text) == "" || isNoiseLine(normalizeLine(text)) {
					continue
				}
				native = append(native, pyx.M{"id": "n" + itoa(li), "text": text,
					"bboxPt": box4(x0, y0, x1, y1), "tokens": readingTokens("n", li, text, x0, y0, x1, y1)})
			}
		} else {
			// Синтетические строки: top-down, полная ширина страницы.
			lineHeight := 14.0
			filtered := make([]string, 0, len(textLines))
			for _, t := range textLines {
				if !isNoiseLine(normalizeLine(t)) {
					filtered = append(filtered, t)
				}
			}
			for li, text := range filtered {
				y1 := heightPt - 72 + float64(li)*lineHeight
				y0 := y1 - lineHeight + 2
				if y0 < 0 {
					y0 = 0
				}
				native = append(native, pyx.M{"id": "n" + itoa(li), "text": text,
					"bboxPt": box4(0, y0, widthPt, y1), "tokens": readingTokens("n", li, text, 0, y0, widthPt, y1)})
			}
		}
	}
	scan := pyx.GetM(preparedPage, "ocr")
	if scan == nil {
		scan = pyx.M{"status": "not_required", "text": "", "words": pyx.L{}, "error": nil}
	}
	decision := pyx.GetM(preparedPage, "ocrDecision")
	if decision == nil {
		decision = OcrDecision(pyx.GetS(preparedPage, "nativeText"))
	}
	if pyx.GetB(decision, "required") && pyx.GetS(scan, "status") != "recognized" && pyx.GetS(scan, "status") != "empty" {
		if runOcr {
			scan = rasterizePageAndOCR(raw, DefaultLimits())
		} else {
			scan = pyx.M{"status": "disabled", "text": "", "words": pyx.L{}, "error": nil}
		}
	}
	ocr := pyx.L{}
	if pyx.GetS(scan, "status") == "recognized" {
		scale := pyx.Num(pyx.Get(scan, "dpi"))
		if scale == 0 {
			scale = 180
		}
		fscale := float64(scale) / 72
		for i, w := range pyx.GetL(scan, "words") {
			wm, _ := w.(pyx.M)
			if wm == nil {
				continue
			}
			bbox := pyx.GetL(wm, "bboxPixels")
			if len(bbox) != 4 {
				continue
			}
			x, y := float64(pyx.Num(bbox[0]))/fscale, float64(pyx.Num(bbox[1]))/fscale
			w2, h2 := float64(pyx.Num(bbox[2]))/fscale, float64(pyx.Num(bbox[3]))/fscale
			text := pyx.GetS(wm, "text")
			ocr = append(ocr, pyx.M{"id": "o" + itoa(i), "text": text,
				"bboxPt":     box4(x, y, x+w2, y+h2),
				"confidence": pyx.Get(wm, "confidence"), "tokens": readingTokens("o", i, text, x, y, x+w2, y+h2)})
		}
	}
	width, height := safePageMediaBox(page)
	prepText := rescuePrepText(pyx.GetS(preparedPage, "nativeText"), native)
	if prepText != "" {
		native = dropGarbledNativeLines(native)
	}
	result := pyx.M{"version": pyx.GetS(PageReadingPolicy, "version"), "pagePdfSha256": digestHex,
		"widthPt": round4(width), "heightPt": round4(height),
		"rotation": int64(0), "nativeLines": native, "ocrLines": ocr,
		// Битая шрифтовая кодировка (replacement-символ в строках): повреждённые
		// ledongthuc-строки ЗАМЕНЯЮТСЯ чистым текстом подготовки, а целые строки
		// с числами остаются для программной привязки sourceTokens.
		"prepText":        prepText,
		"nativeRowGroups": NativeRowGroups(native),
		"ocrDecision":     decision, "ocrStatus": pyx.GetS(scan, "status"), "ocrError": pyx.Get(scan, "error")}
	return wireNumbers(result).(pyx.M)
}

func dropGarbledNativeLines(native pyx.L) pyx.L {
	clean := make(pyx.L, 0, len(native))
	for _, lAny := range native {
		if lm, ok := lAny.(pyx.M); ok && !strings.Contains(pyx.GetS(lm, "text"), "\uFFFD") {
			clean = append(clean, lm)
		}
	}
	return clean
}

// NativeRowGroups — порт native_row_groups(): компактные соседние строки
// «название + количество», никогда не выведенное содержимое таблиц.
func NativeRowGroups(lines pyx.L) pyx.L {
	type lineBox struct {
		id             string
		x0, y0, x1, y1 float64
		text           string
	}
	boxes := map[string]lineBox{}
	ordered := []lineBox{}
	for _, l := range lines {
		lm, _ := l.(pyx.M)
		if lm == nil {
			continue
		}
		bbox := pyx.GetL(lm, "bboxPt")
		if len(bbox) != 4 {
			continue
		}
		lb := lineBox{pyx.GetS(lm, "id"),
			numF(bbox[0]), numF(bbox[1]), numF(bbox[2]), numF(bbox[3]), pyx.GetS(lm, "text")}
		boxes[lb.id] = lb
		if lb.y1-lb.y0 > 0 && lb.y1-lb.y0 <= 72 {
			ordered = append(ordered, lb)
		}
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].y0 < ordered[j].y0 })
	groups := pyx.L{}
	for i := 0; i+1 < len(ordered); i++ {
		a, b := ordered[i], ordered[i+1]
		// Соседние строки: вертикальный зазор до 1.5 высоты, горизонтальное
		// разделение (имя слева, количество справа).
		gap := b.y0 - a.y1
		if gap < -2 || gap > (a.y1-a.y0)*1.5 {
			continue
		}
		if b.x0 <= a.x1 {
			continue
		}
		if !ReadingNumber.MatchString(b.text) || ReadingNumber.MatchString(a.text) {
			continue
		}
		groups = append(groups, pyx.M{"nameLineId": a.id, "quantityLineId": b.id})
	}
	return groups
}

func numF(v any) float64 {
	switch n := v.(type) {
	case int64:
		return float64(n)
	case float64:
		return n
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

// CachedReadingPage — порт cached_page(): атомарный локальный кэш; попадание
// никогда не меняет отпечаток платного запроса.
func CachedReadingPage(raw []byte, preparedPage pyx.M, directory string) pyx.M {
	executable := "missing"
	if binary, err := exec.LookPath("tesseract"); err == nil {
		if st, err := os.Stat(binary); err == nil {
			executable = itoa64(st.ModTime().UnixNano())
		}
	}
	sum := sha256.Sum256(raw)
	ocrPart := pyx.Get(preparedPage, "ocr")
	if ocrPart == nil {
		ocrPart = pyx.M{}
	}
	key := DigestValue(pyx.L{PageReadingPolicy, "ledongthuc-20261020+preptext+noise2+lazyocr2", hex.EncodeToString(sum[:]), executable, ocrPart})
	root := directory
	if root == "" {
		root = filepath.Join(os.TempDir(), "inzh-page-reading-v1")
	}
	path := filepath.Join(root, key+".json")
	if st, err := os.Stat(path); err == nil && st.Size() <= 8*1024*1024 && !st.IsDir() {
		if data, err := os.ReadFile(path); err == nil {
			var record struct {
				Key    string          `json:"key"`
				Sha256 string          `json:"sha256"`
				Value  json.RawMessage `json:"value"`
			}
			if json.Unmarshal(data, &record) == nil && record.Key == key {
				if value, err := canonjson.ParseCanonical(record.Value); err == nil {
					if canonjson.MustSha256(value) == record.Sha256 {
						_ = os.Chtimes(path, time.Now(), time.Now())
						return value.(pyx.M)
					}
				}
			}
		}
	}
	result := ExtractReadingPage(raw, preparedPage, true)
	if st := pyx.GetS(result, "ocrStatus"); st != "failed" && st != "unavailable" && st != "disabled" {
		if err := os.MkdirAll(root, 0o700); err == nil {
			entries, _ := filepath.Glob(filepath.Join(root, "*.json"))
			sort.Slice(entries, func(i, j int) bool {
				si, _ := os.Stat(entries[i])
				sj, _ := os.Stat(entries[j])
				return si.ModTime().Before(sj.ModTime())
			})
			total := int64(0)
			for _, e := range entries {
				if st, err := os.Stat(e); err == nil {
					total += st.Size()
				}
			}
			for len(entries) > 0 && (len(entries) >= 256 || total > 128*1024*1024 ||
				func() bool {
					st, err := os.Stat(entries[0])
					return err == nil && st.ModTime().Before(time.Now().Add(-7*24*time.Hour))
				}()) {
				if st, err := os.Stat(entries[0]); err == nil {
					total -= st.Size()
				}
				_ = os.Remove(entries[0])
				entries = entries[1:]
			}
			record := pyx.M{"key": key, "sha256": canonjson.MustSha256(result), "value": result}
			if data, err := json.Marshal(record); err == nil {
				if tmp, err := os.CreateTemp(root, "*.tmp"); err == nil {
					_, _ = tmp.Write(data)
					_ = tmp.Close()
					_ = os.Rename(tmp.Name(), path)
				}
			}
		}
	}
	return result
}

// BoundedPage — порт bounded_page(): явная ограниченная подсказка; опущенный
// текст никогда не считается прочитанным.
func BoundedPage(value pyx.M, fileID string, pageNumber int64, byteLimit int) pyx.M {
	out := pyx.M{}
	for k, v := range value {
		if k != "nativeLines" && k != "ocrLines" && k != "nativeRowGroups" && k != "sha256" {
			out[k] = v
		}
	}
	if decision, ok := pyx.Get(value, "ocrDecision").(pyx.M); ok {
		if regions := pyx.GetL(decision, "rasterRegions"); regions != nil {
			trimmed := pyx.M{}
			for _, k := range []string{"version", "required", "reason"} {
				trimmed[k] = pyx.Get(decision, k)
			}
			trimmed["rasterRegionCount"] = int64(len(regions))
			unsearchable := 0
			for _, r := range regions {
				if !pyx.GetB(r.(pyx.M), "searchable") {
					unsearchable++
				}
			}
			trimmed["unsearchableRegions"] = int64(unsearchable)
			out["ocrDecision"] = trimmed
		}
	}
	out["fileId"] = fileID
	out["page"] = pageNumber
	out["nativeLines"] = pyx.L{}
	out["ocrLines"] = pyx.L{}
	out["nativeRowGroups"] = pyx.L{}
	out["omittedNativeLines"] = pyx.Get(value, "omittedNativeLines")
	out["omittedOcrLines"] = pyx.Get(value, "omittedOcrLines")
	if out["omittedNativeLines"] == nil {
		out["omittedNativeLines"] = int64(0)
	}
	if out["omittedOcrLines"] == nil {
		out["omittedOcrLines"] = int64(0)
	}
	out["advisoryOnly"] = true
	out["engineeringVerified"] = false
	retained := map[string]map[string]bool{"nativeLines": {}, "ocrLines": {}}
	size := len(canonjson.MustCanonical(out)) + 200
	nativeByID := map[string]pyx.M{}
	for _, l := range pyx.GetL(value, "nativeLines") {
		lm := l.(pyx.M)
		nativeByID[pyx.GetS(lm, "id")] = lm
	}
	for _, g := range pyx.GetL(value, "nativeRowGroups") {
		gm, _ := g.(pyx.M)
		if gm == nil {
			continue
		}
		ids := []string{pyx.GetS(gm, "nameLineId"), pyx.GetS(gm, "quantityLineId")}
		if nativeByID[ids[0]] == nil || nativeByID[ids[1]] == nil {
			continue
		}
		cost := 0
		newIDs := []string{}
		for _, id := range ids {
			if !retained["nativeLines"][id] {
				newIDs = append(newIDs, id)
				cost += len(canonjson.MustCanonical(nativeByID[id])) + 1
			}
		}
		cost += len(canonjson.MustCanonical(gm)) + 1
		if size+cost <= byteLimit {
			out["nativeRowGroups"] = append(pyx.GetL(out, "nativeRowGroups"), gm)
			for _, id := range newIDs {
				retained["nativeLines"][id] = true
			}
			size += cost
		}
	}
	type candidate struct {
		key  string
		line pyx.M
	}
	candidates := []candidate{}
	for _, key := range []string{"nativeLines", "ocrLines"} {
		for _, l := range pyx.GetL(value, key) {
			candidates = append(candidates, candidate{key, l.(pyx.M)})
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return len(pyx.GetL(candidates[i].line, "tokens")) > 0 && len(pyx.GetL(candidates[j].line, "tokens")) == 0
	})
	for _, c := range candidates {
		id := pyx.GetS(c.line, "id")
		if retained[c.key][id] {
			continue
		}
		cost := len(canonjson.MustCanonical(c.line)) + 1
		if size+cost <= byteLimit {
			retained[c.key][id] = true
			size += cost
		}
	}
	for _, key := range []string{"nativeLines", "ocrLines"} {
		omittedKey := "omittedNativeLines"
		if key == "ocrLines" {
			omittedKey = "omittedOcrLines"
		}
		kept := pyx.L{}
		for _, l := range pyx.GetL(value, key) {
			if retained[key][pyx.GetS(l.(pyx.M), "id")] {
				kept = append(kept, l)
			}
		}
		out[key] = kept
		out[omittedKey] = pyx.Num(out[omittedKey]) + int64(len(pyx.GetL(value, key))-len(kept))
	}
	omittedGroups := len(pyx.GetL(value, "nativeRowGroups")) - len(pyx.GetL(out, "nativeRowGroups"))
	out["omittedNativeRowGroups"] = pyx.Num(pyx.Get(value, "omittedNativeRowGroups")) + int64(omittedGroups)
	out["sha256"] = DigestValue(out)
	return out
}

// DigestValue — sha256 канонического JSON (локальный helper prep).
func DigestValue(v any) string {
	sum := sha256.Sum256([]byte(canonjson.MustCanonical(v)))
	return hex.EncodeToString(sum[:])
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}
	if neg {
		return "-" + out
	}
	return out
}

// pageMediaBox — MediaBox с обходом Parent (в апстриме метод закомментирован).
func pageMediaBox(p pdf.Page) (float64, float64) {
	for v := p.V; !v.IsNull(); v = v.Key("Parent") {
		if r := v.Key("MediaBox"); !r.IsNull() && r.Len() == 4 {
			return r.Index(2).Float64() - r.Index(0).Float64(), r.Index(3).Float64() - r.Index(1).Float64()
		}
	}
	return 0, 0
}
