// Порт geometry_measurement.vector_page: извлечение векторных контуров из
// content-stream PDF (только stroked пути; заливки и глифы — не границы работ).
package geometry

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/ledongthuc/pdf"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// contentStream — декодированный поток содержимого страницы (все Contents).
func contentStream(page pdf.Page) ([]byte, error) {
	contents := page.V.Key("Contents")
	if contents.IsNull() {
		return nil, nil
	}
	read := func(v pdf.Value) ([]byte, error) {
		rc := v.Reader()
		if rc == nil {
			return nil, nil
		}
		defer rc.Close()
		return io.ReadAll(rc)
	}
	if contents.Kind() == pdf.Array {
		out := []byte{}
		for i := 0; i < contents.Len(); i++ {
			data, err := read(contents.Index(i))
			if err != nil {
				return nil, err
			}
			out = append(out, data...)
			out = append(out, '\n')
		}
		return out, nil
	}
	return read(contents)
}

// gs — графическое состояние парсера.
type gs struct {
	ctm   [6]float64
	width float64
}

func identityCTM() [6]float64 { return [6]float64{1, 0, 0, 1, 0, 0} }

func mulCTM(a, b [6]float64) [6]float64 {
	return [6]float64{
		a[0]*b[0] + a[1]*b[2], a[0]*b[1] + a[1]*b[3],
		a[2]*b[0] + a[3]*b[2], a[2]*b[1] + a[3]*b[3],
		a[4]*b[0] + a[5]*b[2] + b[4], a[4]*b[1] + a[5]*b[3] + b[5],
	}
}

func applyCTM(m [6]float64, x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// pathBuilder — текущий путь.
type pathBuilder struct {
	items      []pyx.L // ['l', [x0,y0], [x1,y1]] или ['re', [x0,y0,x1,y1]]
	curves     bool
	startX     float64
	startY     float64
	lastX      float64
	lastY      float64
	hasCurrent bool
}

// vectorParser — токенизатор content-stream.
type vectorParser struct {
	data      []byte
	pos       int
	stack     []float64
	state     gs
	stackG    []gs
	path      pathBuilder
	paths     []pyx.M
	height    float64
	pageWidth float64
	rotate    int
}

func (p *vectorParser) skipWS() {
	for p.pos < len(p.data) {
		c := p.data[p.pos]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == 0 || c == 12 {
			p.pos++
			continue
		}
		if c == '%' {
			for p.pos < len(p.data) && p.data[p.pos] != '\n' {
				p.pos++
			}
			continue
		}
		break
	}
}

func (p *vectorParser) token() string {
	p.skipWS()
	if p.pos >= len(p.data) {
		return ""
	}
	start := p.pos
	c := p.data[p.pos]
	if c == '/' {
		p.pos++
		for p.pos < len(p.data) && isRegular(p.data[p.pos]) {
			p.pos++
		}
		return string(p.data[start:p.pos])
	}
	if c == '(' {
		depth := 0
		for p.pos < len(p.data) {
			if p.data[p.pos] == '\\' {
				p.pos += 2
				continue
			}
			if p.data[p.pos] == '(' {
				depth++
			}
			if p.data[p.pos] == ')' {
				depth--
				if depth == 0 {
					p.pos++
					break
				}
			}
			p.pos++
		}
		return string(p.data[start:p.pos])
	}
	if c == '<' {
		for p.pos < len(p.data) && p.data[p.pos] != '>' {
			p.pos++
		}
		p.pos++
		return string(p.data[start:p.pos])
	}
	if c == '[' || c == ']' || c == '{' || c == '}' {
		p.pos++
		return string(c)
	}
	for p.pos < len(p.data) && isRegular(p.data[p.pos]) {
		p.pos++
	}
	return string(p.data[start:p.pos])
}

func isRegular(c byte) bool {
	return c > ' ' && c != '(' && c != ')' && c != '<' && c != '>' && c != '[' && c != ']' && c != '{' && c != '}' && c != '/' && c != '%'
}

func (p *vectorParser) popFloats(n int) []float64 {
	if len(p.stack) < n {
		p.stack = p.stack[:0]
		return nil
	}
	out := append([]float64{}, p.stack[len(p.stack)-n:]...)
	p.stack = p.stack[:len(p.stack)-n]
	return out
}

func (p *vectorParser) transform(x, y float64) (float64, float64) {
	x, y = applyCTM(p.state.ctm, x, y)
	// PDF bottom-left → fitz top-left.
	switch p.rotate {
	case 90:
		return y, x
	case 180:
		return p.width() - x, y
	case 270:
		return p.height - y, p.width() - x
	default:
		return x, p.height - y
	}
}

func (p *vectorParser) width() float64 {
	return p.pageWidth
}

var _ = sort.Float64s

func (p *vectorParser) emitPath(stroke bool) {
	if !stroke || len(p.path.items) == 0 {
		p.path = pathBuilder{}
		return
	}
	record := pyx.M{"pathIndex": int64(len(p.paths)), "segments": pyx.L{}, "widthPt": p.state.width}
	segments := pyx.L{}
	allLines := !p.path.curves
	if allLines {
		for _, item := range p.path.items {
			if item[0] != "l" {
				allLines = false
				break
			}
		}
	}
	if allLines {
		for _, item := range p.path.items {
			segments = append(segments, pyx.L{item[1], item[2]})
		}
		record["segments"] = segments
		// Замкнутая цепочка → полигон.
		if len(segments) > 0 {
			pts := []pyx.L{}
			closed := true
			for i, segAny := range segments {
				seg := segAny.(pyx.L)
				a := seg[0].(pyx.L)
				b := seg[1].(pyx.L)
				if i > 0 {
					prev := segments[i-1].(pyx.L)[1].(pyx.L)
					if math.Abs(numF2(prev[0])-numF2(a[0])) >= .001 || math.Abs(numF2(prev[1])-numF2(a[1])) >= .001 {
						closed = false
					}
				}
				if i == 0 {
					pts = append(pts, a)
				}
				pts = append(pts, b)
			}
			first := segments[0].(pyx.L)[0].(pyx.L)
			last := segments[len(segments)-1].(pyx.L)[1].(pyx.L)
			if math.Abs(numF2(first[0])-numF2(last[0])) >= .001 || math.Abs(numF2(first[1])-numF2(last[1])) >= .001 {
				closed = false
			}
			if closed && len(pts) > 1 {
				pts = pts[:len(pts)-1]
				ring := pyx.L{}
				for _, pt := range pts {
					ring = append(ring, pt)
				}
				func() {
					defer func() { _ = recover() }()
					polygon := ValidatedPolygon(pyx.M{"outer": ring})
					record["polygon"] = polygonToMap(polygon)
				}()
			}
		}
	}
	p.paths = append(p.paths, record)
	p.path = pathBuilder{}
}

func polygonToMap(p Polygon) pyx.M {
	outer := pyx.L{}
	for _, pt := range p.Outer {
		outer = append(outer, pyx.L{pt[0], pt[1]})
	}
	holes := pyx.L{}
	for _, h := range p.Holes {
		ring := pyx.L{}
		for _, pt := range h {
			ring = append(ring, pyx.L{pt[0], pt[1]})
		}
		holes = append(holes, pyx.M{"outer": ring})
	}
	return pyx.M{"outer": outer, "holes": holes}
}

func numF2(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

// parseContent — разбор операторов пути.
func (p *vectorParser) parseContent() {
	for {
		tok := p.token()
		if tok == "" {
			return
		}
		if f, err := strconv.ParseFloat(tok, 64); err == nil {
			p.stack = append(p.stack, f)
			continue
		}
		switch tok {
		case "q":
			p.stackG = append(p.stackG, p.state)
			p.stack = p.stack[:0]
		case "Q":
			if len(p.stackG) > 0 {
				p.state = p.stackG[len(p.stackG)-1]
				p.stackG = p.stackG[:len(p.stackG)-1]
			}
			p.stack = p.stack[:0]
		case "cm":
			if v := p.popFloats(6); v != nil {
				p.state.ctm = mulCTM(p.state.ctm, [6]float64{v[0], v[1], v[2], v[3], v[4], v[5]})
			}
		case "w":
			if v := p.popFloats(1); v != nil {
				p.state.width = v[0]
			}
		case "m":
			if v := p.popFloats(2); v != nil {
				x, y := p.transform(v[0], v[1])
				p.path.startX, p.path.startY = x, y
				p.path.lastX, p.path.lastY = x, y
				p.path.hasCurrent = true
			}
		case "l":
			if v := p.popFloats(2); v != nil && p.path.hasCurrent {
				x, y := p.transform(v[0], v[1])
				p.path.items = append(p.path.items, pyx.L{"l",
					pyx.L{round4f(p.path.lastX), round4f(p.path.lastY)}, pyx.L{round4f(x), round4f(y)}})
				p.path.lastX, p.path.lastY = x, y
			}
		case "c", "v", "y":
			p.path.curves = true
			if v := p.popFloats(map[string]int{"c": 6, "v": 4, "y": 4}[tok]); v != nil {
				x, y := p.transform(v[len(v)-2], v[len(v)-1])
				p.path.lastX, p.path.lastY = x, y
			}
		case "re":
			if v := p.popFloats(4); v != nil {
				x0, y0 := p.transform(v[0], v[1])
				x1, y1 := p.transform(v[0]+v[2], v[1]+v[3])
				if x1 < x0 {
					x0, x1 = x1, x0
				}
				if y1 < y0 {
					y0, y1 = y1, y0
				}
				p.path.items = append(p.path.items,
					pyx.L{"l", pyx.L{round4f(x0), round4f(y0)}, pyx.L{round4f(x1), round4f(y0)}},
					pyx.L{"l", pyx.L{round4f(x1), round4f(y0)}, pyx.L{round4f(x1), round4f(y1)}},
					pyx.L{"l", pyx.L{round4f(x1), round4f(y1)}, pyx.L{round4f(x0), round4f(y1)}},
					pyx.L{"l", pyx.L{round4f(x0), round4f(y1)}, pyx.L{round4f(x0), round4f(y0)}})
				p.path.startX, p.path.startY = x0, y0
				p.path.lastX, p.path.lastY = x0, y0
				p.path.hasCurrent = true
			}
		case "h":
			if p.path.hasCurrent {
				p.path.items = append(p.path.items, pyx.L{"l",
					pyx.L{round4f(p.path.lastX), round4f(p.path.lastY)}, pyx.L{round4f(p.path.startX), round4f(p.path.startY)}})
				p.path.lastX, p.path.lastY = p.path.startX, p.path.startY
			}
		case "S":
			p.emitPath(true)
		case "s":
			if p.path.hasCurrent {
				p.path.items = append(p.path.items, pyx.L{"l",
					pyx.L{round4f(p.path.lastX), round4f(p.path.lastY)}, pyx.L{round4f(p.path.startX), round4f(p.path.startY)}})
			}
			p.emitPath(true)
		case "f", "F", "f*", "B", "B*", "b", "b*", "n":
			p.emitPath(false)
		case "W", "W*":
			p.stack = p.stack[:0]
		default:
			// Прочие операторы (текст, цвет, шрифты) — стек очищаем.
			if len(tok) <= 3 && !strings.HasPrefix(tok, "/") && !strings.HasPrefix(tok, "(") && !strings.HasPrefix(tok, "<") {
				p.stack = p.stack[:0]
			}
		}
	}
}

func round4f(v float64) float64 {
	return math.Round(v*10000) / 10000
}

// VectorPage — порт vector_page(): векторные контуры страницы.
func VectorPage(raw []byte, prepared pyx.M) (result pyx.M, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ge, ok := r.(*Error); ok {
				err = ge
				return
			}
			panic(r)
		}
	}()
	digest := DigestBytes(raw)
	if digest != pyx.GetS(prepared, "pagePdfSha256") {
		fail("geometry_page_hash_mismatch")
	}
	reader, rerr := pdf.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if rerr != nil || reader.NumPage() != 1 {
		fail("geometry_single_page_required")
	}
	page := reader.Page(1)
	widthPt, heightPt := pageMediaBox(page)
	rotation := 0
	if r := page.V.Key("Rotate"); !r.IsNull() {
		rotation = int(r.Int64())
	}
	parser := &vectorParser{state: gs{ctm: identityCTM()}, height: heightPt, pageWidth: widthPt, rotate: rotation}
	stream, serr := contentStream(page)
	if serr != nil {
		fail("geometry_content_stream_invalid")
	}
	parser.data = stream
	parser.parseContent()
	paths := pyx.M{}
	segmentsCount := 0
	candidates := pyx.L{}
	for _, record := range parser.paths {
		idx := pyx.Str(pyx.Get(record, "pathIndex"))
		paths[idx] = record
		segmentsCount += len(pyx.GetL(record, "segments"))
		if segmentsCount > 30000 {
			fail("geometry_vector_limit")
		}
		if polygon := pyx.GetM(record, "polygon"); polygon != nil {
			area := ringAreaOf(polygon)
			rect := pathBBox(record)
			if area > 25 && math.Min(rect[2]-rect[0], rect[3]-rect[1]) > 3 {
				candidates = append(candidates, pyx.M{"pathIndex": pyx.Get(record, "pathIndex"),
					"bboxPt": pyx.L{rect[0], rect[1], rect[2], rect[3]}, "areaPt2": round4f(area)})
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return numF2(candidates[i].(pyx.M)["areaPt2"]) > numF2(candidates[j].(pyx.M)["areaPt2"])
	})
	if len(candidates) > 30 {
		candidates = candidates[:30]
	}
	words := pageWords(page, widthPt, heightPt)
	return pyx.M{"fileId": pyx.Get(prepared, "fileId"), "page": pyx.Get(prepared, "page"),
		"pagePdfSha256": digest, "widthPt": widthPt, "heightPt": heightPt, "rotation": int64(rotation),
		"paths": paths, "words": words, "candidates": candidates}, nil
}

func ringAreaOf(polygon pyx.M) float64 {
	ring := []point{}
	for _, p := range pyx.GetL(polygon, "outer") {
		if pt, ok := toPoint(p); ok {
			ring = append(ring, pt)
		}
	}
	return ringArea(ring)
}

func pathBBox(record pyx.M) [4]float64 {
	out := [4]float64{math.MaxFloat64, math.MaxFloat64, 0, 0}
	for _, s := range pyx.GetL(record, "segments") {
		seg := s.(pyx.L)
		for _, p := range []pyx.L{seg[0].(pyx.L), seg[1].(pyx.L)} {
			x, y := numF2(p[0]), numF2(p[1])
			out[0] = math.Min(out[0], x)
			out[1] = math.Min(out[1], y)
			out[2] = math.Max(out[2], x)
			out[3] = math.Max(out[3], y)
		}
	}
	return out
}

// pageWords — слова страницы из glyph-спанов (группировка по строкам и пробелам).
func pageWords(page pdf.Page, widthPt, heightPt float64) pyx.L {
	type glyph struct {
		x, y, w, size float64
		s             string
	}
	lines := []struct {
		y      float64
		glyphs []glyph
	}{}
	for _, t := range page.Content().Text {
		if t.S == "" {
			continue
		}
		placed := false
		for i := range lines {
			if math.Abs(lines[i].y-t.Y) <= 2 {
				lines[i].glyphs = append(lines[i].glyphs, glyph{t.X, t.Y, t.W, t.FontSize, t.S})
				placed = true
				break
			}
		}
		if !placed {
			lines = append(lines, struct {
				y      float64
				glyphs []glyph
			}{t.Y, []glyph{{t.X, t.Y, t.W, t.FontSize, t.S}}})
		}
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].y > lines[j].y })
	words := pyx.L{}
	for _, line := range lines {
		sort.Slice(line.glyphs, func(i, j int) bool { return line.glyphs[i].x < line.glyphs[j].x })
		text := ""
		x0, x1 := math.MaxFloat64, 0.0
		y0, y1 := math.MaxFloat64, 0.0
		for _, g := range line.glyphs {
			text += g.s
			if g.x < x0 {
				x0 = g.x
			}
			if g.x+g.w > x1 {
				x1 = g.x + g.w
			}
			if g.y < y0 {
				y0 = g.y
			}
			if g.y+g.size > y1 {
				y1 = g.y + g.size
			}
		}
		if x1 <= x0 {
			x1 = x0 + float64(len(text))*6
		}
		// Разбиение на слова с пропорциональными bbox.
		offset := 0
		for _, word := range strings.Fields(text) {
			idx := strings.Index(text[offset:], word)
			start := offset + idx
			end := start + len(word)
			wx0 := x0 + (x1-x0)*float64(start)/float64(len(text))
			wx1 := x0 + (x1-x0)*float64(end)/float64(len(text))
			words = append(words, pyx.M{"text": word,
				"bboxPt": pyx.L{round4f(wx0), round4f(heightPt - y1), round4f(wx1), round4f(heightPt - y0)}})
			offset = end
		}
	}
	return words
}

// DigestBytes — sha256 байтов.
func DigestBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// pageMediaBox — MediaBox с обходом Parent.
func pageMediaBox(p pdf.Page) (float64, float64) {
	for v := p.V; !v.IsNull(); v = v.Key("Parent") {
		if r := v.Key("MediaBox"); !r.IsNull() && r.Len() == 4 {
			return r.Index(2).Float64() - r.Index(0).Float64(), r.Index(3).Float64() - r.Index(1).Float64()
		}
	}
	return 0, 0
}
