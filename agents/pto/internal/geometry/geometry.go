// Порт geometry_measurement.py: source-bound векторный обмер. Без провайдера,
// записей в очередь и выведенного охвата работ.
//
// Прямые полигоны интегрируются вертикальными плитами, разрезанными по каждой
// вершине и пересечению рёбер. Внутри плиты все концы интервалов линейны,
// поэтому интеграл в середине точен (с точностью до float). Перекрытия
// считаются один раз. Растр, кривые, самопересечения и невыбранные физические
// грани остаются нерешёнными.
package geometry

import (
	"encoding/json"
	"math"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/assets"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Version — порт VERSION.
const Version = "INZH-GEOMETRY-MEASUREMENT-2026.10-31.2"

const eps = 1e-7

// MaxEdges — порт MAX_EDGES.
const MaxEdges = 600

// Units — порт UNITS.
var Units = map[string]float64{"mm": .001, "мм": .001, "cm": .01, "см": .01, "m": 1., "м": 1.}

func fail(code string) { panic(&Error{Code: code}) }

// Polygon — валидированный полигон с отверстиями.
type Polygon struct {
	Outer []point
	Holes [][]point
}

// Error — порт ValueError с кодом.
type Error struct{ Code string }

func (e *Error) Error() string { return e.Code }

// Wire — порт wire(): стабильные конечные JSON-числа.
func Wire(value any) any {
	switch v := value.(type) {
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			fail("geometry_coordinate_invalid")
		}
		rounded, _ := strconv.ParseFloat(formatG(v), 64)
		if rounded == math.Trunc(rounded) {
			return int64(rounded)
		}
		return rounded
	case pyx.L:
		out := pyx.L{}
		for _, item := range v {
			out = append(out, Wire(item))
		}
		return out
	case pyx.M:
		out := pyx.M{}
		for k, item := range v {
			out[k] = Wire(item)
		}
		return out
	default:
		return value
	}
}

func formatG(v float64) string {
	s := formatFloat(v)
	if strings.Contains(s, ".") && !strings.ContainsAny(s, "eE") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

func formatFloat(v float64) string {
	// Python format(v, '.12g')
	s := pyx.Str(v)
	if !strings.ContainsAny(s, ".eE") {
		return s
	}
	// 12 значащих цифр
	out := ""
	digits := 0
	seenDot := false
	for _, c := range s {
		if c == '.' {
			seenDot = true
			out += string(c)
			continue
		}
		if c == 'e' || c == 'E' {
			out += string(c)
			out += s[len(out):]
			break
		}
		if digits < 12 {
			out += string(c)
			digits++
		}
		_ = seenDot
	}
	return out
}

type point = [2]float64

func cross(a, b point) float64 { return a[0]*b[1] - a[1]*b[0] }
func sub(a, b point) point     { return point{a[0] - b[0], a[1] - b[1]} }
func dist(a, b point) float64  { return math.Hypot(a[0]-b[0], a[1]-b[1]) }

func edges(ring []point) [][2]point {
	out := [][2]point{}
	for i, a := range ring {
		out = append(out, [2]point{a, ring[(i+1)%len(ring)]})
	}
	return out
}

func intersection(a, b, c, d point) *point {
	r, s := sub(b, a), sub(d, c)
	determinant := cross(r, s)
	if math.Abs(determinant) < eps {
		return nil
	}
	t := cross(sub(c, a), s) / determinant
	u := cross(sub(c, a), r) / determinant
	if -eps <= t && t <= 1+eps && -eps <= u && u <= 1+eps {
		return &point{a[0] + t*r[0], a[1] + t*r[1]}
	}
	return nil
}

func onSegment(p, a, b point, tolerance float64) bool {
	length := dist(a, b)
	return length > eps && math.Abs(cross(sub(p, a), sub(b, a)))/length <= tolerance &&
		dist(a, p)+dist(p, b) <= length+2*tolerance
}

func inside(p point, ring []point) bool {
	x, y := p[0], p[1]
	result := false
	for _, e := range edges(ring) {
		a, b := e[0], e[1]
		if (a[1] > y) != (b[1] > y) && x < (b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0] {
			result = !result
		}
	}
	return result
}

func ringArea(ring []point) float64 {
	sum := 0.0
	for _, e := range edges(ring) {
		sum += cross(e[0], e[1])
	}
	return math.Abs(sum) / 2
}

func toPoint(v any) (point, bool) {
	l, ok := v.(pyx.L)
	if !ok || len(l) != 2 {
		return point{}, false
	}
	out := point{}
	for i, item := range l {
		switch n := item.(type) {
		case int64:
			out[i] = float64(n)
		case float64:
			out[i] = n
		case json.Number:
			f, err := n.Float64()
			if err != nil {
				return point{}, false
			}
			out[i] = f
		default:
			return point{}, false
		}
		if math.IsNaN(out[i]) || math.IsInf(out[i], 0) || math.Abs(out[i]) > 1e7 {
			return point{}, false
		}
	}
	return out, true
}

func validatedRing(value any) []point {
	list, ok := value.(pyx.L)
	if !ok || len(list) < 3 || len(list) > MaxEdges+1 {
		fail("geometry_ring_size")
	}
	points := []point{}
	for _, pAny := range list {
		p, ok := toPoint(pAny)
		if !ok {
			fail("geometry_coordinate_invalid")
		}
		if len(points) > 0 && dist(points[len(points)-1], p) < eps {
			fail("geometry_zero_edge")
		}
		points = append(points, p)
	}
	if dist(points[0], points[len(points)-1]) < eps {
		points = points[:len(points)-1]
	}
	es := edges(points)
	for i, e1 := range es {
		for j := i + 1; j < len(es); j++ {
			e2 := es[j]
			if j == i+1 || (i == 0 && j == len(es)-1) {
				continue
			}
			a, b, c, d := e1[0], e1[1], e2[0], e2[1]
			if intersection(a, b, c, d) != nil ||
				onSegment(a, c, d, eps) || onSegment(b, c, d, eps) || onSegment(c, a, b, eps) || onSegment(d, a, b, eps) {
				fail("geometry_self_intersection")
			}
		}
	}
	if ringArea(points) <= eps {
		fail("geometry_zero_area")
	}
	return points
}

// ValidatedPolygon — порт validated_polygon().
func ValidatedPolygon(value pyx.M) Polygon {
	outer := validatedRing(pyx.Get(value, "outer"))
	holes := [][]point{}
	for _, h := range pyx.GetL(value, "holes") {
		holes = append(holes, validatedRing(h))
	}
	rings := append([][]point{outer}, holes...)
	for i, hole := range holes {
		for _, p := range hole {
			if !inside(p, outer) {
				fail("geometry_hole_outside")
			}
		}
		for _, other := range rings[:i+1] {
			for _, he := range edges(hole) {
				for _, oe := range edges(other) {
					if intersection(he[0], he[1], oe[0], oe[1]) != nil ||
						onSegment(he[0], oe[0], oe[1], eps) || onSegment(oe[0], he[0], he[1], eps) {
						fail("geometry_hole_intersection")
					}
				}
			}
		}
		for _, h := range holes[:i] {
			if inside(hole[0], h) || inside(h[0], hole) {
				fail("geometry_holes_overlap")
			}
		}
	}
	return Polygon{Outer: outer, Holes: holes}
}

func mergeIntervals(intervals [][2]float64) [][2]float64 {
	sort.Slice(intervals, func(i, j int) bool {
		if intervals[i][0] != intervals[j][0] {
			return intervals[i][0] < intervals[j][0]
		}
		return intervals[i][1] < intervals[j][1]
	})
	merged := [][2]float64{}
	for _, iv := range intervals {
		a, b := iv[0], iv[1]
		if b-a <= eps {
			continue
		}
		if len(merged) > 0 && a <= merged[len(merged)-1][1]+eps {
			if b > merged[len(merged)-1][1] {
				merged[len(merged)-1][1] = b
			}
		} else {
			merged = append(merged, [2]float64{a, b})
		}
	}
	return merged
}

func ringSlice(ring []point, x float64) [][2]float64 {
	ys := []float64{}
	for _, e := range edges(ring) {
		a, b := e[0], e[1]
		if math.Min(a[0], b[0]) < x && x < math.Max(a[0], b[0]) {
			ys = append(ys, a[1]+(x-a[0])*(b[1]-a[1])/(b[0]-a[0]))
		}
	}
	sort.Float64s(ys)
	if len(ys)%2 == 1 {
		fail("geometry_slice_invalid")
	}
	out := [][2]float64{}
	for i := 0; i < len(ys); i += 2 {
		out = append(out, [2]float64{ys[i], ys[i+1]})
	}
	return out
}

func polygonSlice(polygon Polygon, x float64) [][2]float64 {
	result := ringSlice(polygon.Outer, x)
	for _, hole := range polygon.Holes {
		for _, lo := range ringSlice(hole, x) {
			next := [][2]float64{}
			for _, ab := range result {
				for _, part := range [][2]float64{{ab[0], math.Min(ab[1], lo[0])}, {math.Max(ab[0], lo[1]), ab[1]}} {
					if part[1]-part[0] > eps {
						next = append(next, part)
					}
				}
			}
			result = next
		}
	}
	return result
}

// UnionArea — порт union_area().
func UnionArea(values pyx.L, cutouts pyx.L) pyx.M {
	polygons := []Polygon{}
	for _, p := range values {
		pm, _ := p.(pyx.M)
		if pm == nil {
			fail("geometry_ring_size")
		}
		polygons = append(polygons, ValidatedPolygon(pm))
	}
	cuts := []Polygon{}
	for _, p := range cutouts {
		pm, _ := p.(pyx.M)
		if pm == nil {
			fail("geometry_ring_size")
		}
		cuts = append(cuts, ValidatedPolygon(pm))
	}
	es := [][2]point{}
	for _, p := range append(append([]Polygon{}, polygons...), cuts...) {
		for _, ring := range append([][]point{p.Outer}, p.Holes...) {
			es = append(es, edges(ring)...)
		}
	}
	if len(es) > MaxEdges {
		fail("geometry_edge_limit")
	}
	critical := map[float64]bool{}
	for _, e := range es {
		critical[e[0][0]] = true
		critical[e[1][0]] = true
	}
	for i, e1 := range es {
		for _, e2 := range es[i+1:] {
			if point := intersection(e1[0], e1[1], e2[0], e2[1]); point != nil {
				critical[point[0]] = true
			}
		}
	}
	xs := []float64{}
	for x := range critical {
		xs = append(xs, x)
	}
	sort.Float64s(xs)
	area, beforeCuts := 0.0, 0.0
	for i := 0; i+1 < len(xs); i++ {
		a, b := xs[i], xs[i+1]
		if b-a <= eps {
			continue
		}
		intervals := [][2]float64{}
		for _, p := range polygons {
			intervals = append(intervals, polygonSlice(p, (a+b)/2)...)
		}
		intervals = mergeIntervals(intervals)
		for _, iv := range intervals {
			beforeCuts += (b - a) * (iv[1] - iv[0])
		}
		cutIntervals := [][2]float64{}
		for _, p := range cuts {
			cutIntervals = append(cutIntervals, polygonSlice(p, (a+b)/2)...)
		}
		for _, lo := range mergeIntervals(cutIntervals) {
			next := [][2]float64{}
			for _, ab := range intervals {
				for _, part := range [][2]float64{{ab[0], math.Min(ab[1], lo[0])}, {math.Max(ab[0], lo[1]), ab[1]}} {
					if part[1]-part[0] > eps {
						next = append(next, part)
					}
				}
			}
			intervals = next
		}
		for _, iv := range intervals {
			area += (b - a) * (iv[1] - iv[0])
		}
	}
	gross := 0.0
	individual := 0.0
	for _, p := range polygons {
		gross += ringArea(p.Outer)
		holesArea := 0.0
		for _, h := range p.Holes {
			holesArea += ringArea(h)
		}
		individual += ringArea(p.Outer) - holesArea
	}
	return pyx.M{"area": area, "grossArea": gross, "holeArea": gross - individual,
		"overlapArea": math.Max(0, individual-beforeCuts), "cutoutArea": math.Max(0, beforeCuts-area)}
}

// UniqueLineLength — порт unique_line_length(): объединение коллинеарных
// сегментов; пересечения не создают дополнительной длины.
func UniqueLineLength(segments [][2]point) float64 {
	type group struct {
		direction point
		origin    point
		intervals [][2]float64
	}
	groups := []*group{}
	for _, s := range segments {
		a, b := s[0], s[1]
		for _, p := range []point{a, b} {
			if math.IsNaN(p[0]) || math.IsInf(p[0], 0) || math.IsNaN(p[1]) || math.IsInf(p[1], 0) ||
				math.Abs(p[0]) > 1e7 || math.Abs(p[1]) > 1e7 {
				fail("geometry_coordinate_invalid")
			}
		}
		if dist(a, b) < eps {
			fail("geometry_zero_edge")
		}
		length := dist(a, b)
		direction := point{(b[0] - a[0]) / length, (b[1] - a[1]) / length}
		if direction[0] < -eps || (math.Abs(direction[0]) < eps && direction[1] < 0) {
			direction = point{-direction[0], -direction[1]}
		}
		var found *group
		for _, g := range groups {
			if math.Abs(cross(direction, g.direction)) < eps && math.Abs(cross(sub(a, g.origin), g.direction)) < eps {
				found = g
				break
			}
		}
		if found == nil {
			found = &group{direction: direction, origin: a}
			groups = append(groups, found)
		}
		positions := []float64{}
		for _, p := range []point{a, b} {
			positions = append(positions, p[0]*found.direction[0]+p[1]*found.direction[1])
		}
		sort.Float64s(positions)
		found.intervals = append(found.intervals, [2]float64{positions[0], positions[1]})
	}
	total := 0.0
	for _, g := range groups {
		for _, iv := range mergeIntervals(g.intervals) {
			total += iv[1] - iv[0]
		}
	}
	return total
}

// MeasuredVolume — порт measured_volume().
func MeasuredVolume(area float64, thickness any, unit string, sameFootprint bool) float64 {
	if math.IsNaN(area) || math.IsInf(area, 0) || area < 0 {
		fail("geometry_area_invalid")
	}
	if !sameFootprint {
		fail("geometry_layer_scope_unverified")
	}
	if thickness == nil {
		fail("geometry_thickness_missing")
	}
	factor, ok := Units[unit]
	if !ok {
		fail("geometry_thickness_unit_missing")
	}
	t, ok := thickness.(float64)
	if !ok || math.IsNaN(t) || math.IsInf(t, 0) || t <= 0 {
		fail("geometry_thickness_invalid")
	}
	return area * t * factor
}

var objectIDRe = regexp.MustCompile(`(?:^|[;\s])objectId\s*=\s*([^;\s,]+)`)

// objectID — порт dimension_inventory._object_id.
func objectID(entity pyx.M, knownIDs map[string]bool) string {
	if value, ok := entity["objectId"].(string); ok && knownIDs[value] {
		return value
	}
	if match := objectIDRe.FindStringSubmatch(pyx.GetS(entity, "note")); match != nil {
		value := strings.TrimRight(match[1], ".")
		matches := []string{}
		for key := range knownIDs {
			if key == value || strings.HasSuffix(key, ":"+value) {
				matches = append(matches, key)
			}
		}
		if len(matches) == 1 {
			return matches[0]
		}
	}
	return pyx.GetS(entity, "id")
}

// Calibration — порт calibration().
func Calibration(page pyx.M, spec pyx.M) pyx.M {
	anchors := pyx.L{}
	ratios := map[string][]float64{}
	caption := pyx.GetS(spec, "scaleCaption")
	scale := pyx.Num(pyx.Get(spec, "scaleDenominator"))
	found := false
	for _, w := range pyx.GetL(page, "words") {
		if strings.Contains(pyx.GetS(w.(pyx.M), "text"), caption) {
			found = true
		}
	}
	if !found {
		fail("geometry_scale_caption_missing")
	}
	physical := float64(scale) * .0254 / 72
	for _, aAny := range pyx.GetL(spec, "anchors") {
		a := aAny.(pyx.M)
		if _, ok := Units[pyx.GetS(a, "unit")]; !ok || (pyx.GetS(a, "axis") != "x" && pyx.GetS(a, "axis") != "y") {
			fail("geometry_calibration_unit")
		}
		labelFound := false
		for _, w := range pyx.GetL(page, "words") {
			if pyx.GetS(w.(pyx.M), "text") == pyx.GetS(a, "literal") {
				labelFound = true
			}
		}
		if !labelFound {
			fail("geometry_dimension_label_missing")
		}
		baselinePath := pyx.GetM(pyx.GetM(page, "paths"), pyx.Str(pyx.Get(a, "baselinePath")))
		if baselinePath == nil {
			fail("geometry_dimension_guides_invalid")
		}
		baseline := firstSegment(baselinePath)
		pts := []point{}
		for _, g := range pyx.GetL(a, "guidePaths") {
			guide := pyx.GetM(pyx.GetM(page, "paths"), pyx.Str(g))
			if guide == nil {
				fail("geometry_dimension_guides_invalid")
			}
			guideSeg := firstSegment(guide)
			point := intersection(baseline[0], baseline[1], guideSeg[0], guideSeg[1])
			if point == nil {
				fail("geometry_dimension_guides_invalid")
			}
			pts = append(pts, *point)
		}
		distance := dist(pts[0], pts[1])
		metres, _ := strconv.ParseFloat(strings.ReplaceAll(pyx.GetS(a, "literal"), ",", "."), 64)
		metres *= Units[pyx.GetS(a, "unit")]
		ratio := metres / distance
		if math.Abs(ratio/physical-1) > .005 {
			fail("geometry_scale_conflict")
		}
		axisIdx := 0
		if pyx.GetS(a, "axis") == "x" {
			axisIdx = 1
		}
		if math.Abs(pts[0][axisIdx]-pts[1][axisIdx]) > .01 {
			fail("geometry_calibration_axis")
		}
		ratios[pyx.GetS(a, "axis")] = append(ratios[pyx.GetS(a, "axis")], ratio)
		entry := pyx.DeepCopyM(a)
		entry["pointsPt"] = pyx.L{pyx.L{pts[0][0], pts[0][1]}, pyx.L{pts[1][0], pts[1][1]}}
		entry["drawingDistancePt"] = distance
		entry["lengthM"] = metres
		entry["metresPerPt"] = ratio
		anchors = append(anchors, entry)
	}
	if len(ratios) != 2 || len(ratios["x"]) == 0 || len(ratios["y"]) == 0 {
		fail("geometry_two_axis_calibration_required")
	}
	mean := func(values []float64) float64 {
		sum := 0.0
		for _, v := range values {
			sum += v
		}
		return sum / float64(len(values))
	}
	sx, sy := mean(ratios["x"]), mean(ratios["y"])
	if math.Abs(sx/sy-1) > .005 {
		fail("geometry_scale_anisotropy")
	}
	return pyx.M{"status": "checked_two_axes", "xMetresPerPt": sx, "yMetresPerPt": sy,
		"scaleCaption": caption, "scaleDenominator": scale,
		"unitBasis": "Размеры без единицы согласованы с мм по печатному масштабу и двум ортогональным цепям.",
		"anchors":   anchors}
}

func firstSegment(record pyx.M) [2]point {
	segments := pyx.GetL(record, "segments")
	if len(segments) == 0 {
		fail("geometry_dimension_guides_invalid")
	}
	seg, ok := segments[0].(pyx.L)
	if !ok || len(seg) != 2 {
		fail("geometry_dimension_guides_invalid")
	}
	a, ok1 := toPoint(seg[0])
	b, ok2 := toPoint(seg[1])
	if !ok1 || !ok2 {
		fail("geometry_dimension_guides_invalid")
	}
	return [2]point{a, b}
}

// MeasureScope — порт measure_scope().
func MeasureScope(page pyx.M, spec pyx.M, entities []pyx.M, rows []pyx.M) pyx.M {
	if pyx.GetS(spec, "surfaceId") == "" {
		fail("geometry_surface_missing")
	}
	pathIndices := pyx.GetL(spec, "pathIndices")
	seen := map[int64]bool{}
	for _, i := range pathIndices {
		if seen[pyx.Num(i)] {
			fail("geometry_contours_missing_or_repeated")
		}
		seen[pyx.Num(i)] = true
	}
	if len(pathIndices) == 0 {
		fail("geometry_contours_missing_or_repeated")
	}
	matched := []pyx.M{}
	knownIDs := map[string]bool{}
	for _, e := range entities {
		knownIDs[pyx.GetS(e, "id")] = true
		id := pyx.GetS(e, "id")
		if (id == pyx.GetS(spec, "entitySuffix") || strings.HasSuffix(id, ":"+pyx.GetS(spec, "entitySuffix"))) &&
			pyx.GetS(e, "kind") == "work_scope" {
			for _, r := range pyx.GetL(e, "sourceRefs") {
				rm, _ := r.(pyx.M)
				if rm != nil && pyx.GetS(rm, "fileId") == pyx.GetS(page, "fileId") &&
					pyx.Num(pyx.Get(rm, "page")) == pyx.Num(pyx.Get(page, "page")) {
					matched = append(matched, e)
				}
			}
		}
	}
	if len(matched) != 1 {
		fail("geometry_object_scope_missing")
	}
	kind := pyx.GetS(spec, "measureKind")
	if kind == "" {
		kind = "horizontal_projection"
	}
	if kind != "horizontal_projection" && kind != "linear" {
		fail("geometry_measure_kind_invalid")
	}
	cal := Calibration(page, pyx.GetM(spec, "calibration"))
	xScale := numOf(pyx.Get(cal, "xMetresPerPt"))
	yScale := numOf(pyx.Get(cal, "yMetresPerPt"))
	polygons := pyx.L{}
	cutouts := pyx.L{}
	traces := pyx.L{}
	lineTraces := pyx.L{}
	segments := [][2]point{}
	transformed := func(polygon Polygon) pyx.M {
		scaleRing := func(ring []point) pyx.L {
			out := pyx.L{}
			for _, p := range ring {
				out = append(out, pyx.L{p[0] * xScale, p[1] * yScale})
			}
			return out
		}
		holes := pyx.L{}
		for _, h := range polygon.Holes {
			holes = append(holes, scaleRing(h))
		}
		return pyx.M{"outer": scaleRing(polygon.Outer), "holes": holes}
	}
	paths := pyx.GetM(page, "paths")
	for _, indexAny := range pathIndices {
		index := pyx.Num(indexAny)
		record := pyx.GetM(paths, pyx.Str(index))
		if record == nil {
			fail("geometry_selected_contour_invalid")
		}
		if kind == "linear" {
			recordSegments := pyx.GetL(record, "segments")
			if len(recordSegments) == 0 {
				fail("geometry_selected_line_invalid")
			}
			lineTraces = append(lineTraces, pyx.M{"pathIndex": index, "segments": pyx.DeepCopy(pyx.Get(record, "segments"))})
			for _, sAny := range recordSegments {
				seg, ok := sAny.(pyx.L)
				if !ok || len(seg) != 2 {
					fail("geometry_selected_line_invalid")
				}
				a, ok1 := toPoint(seg[0])
				b, ok2 := toPoint(seg[1])
				if !ok1 || !ok2 {
					fail("geometry_selected_line_invalid")
				}
				segments = append(segments, [2]point{{a[0] * xScale, a[1] * yScale}, {b[0] * xScale, b[1] * yScale}})
			}
			continue
		}
		if pyx.GetM(record, "polygon") == nil {
			fail("geometry_selected_contour_invalid")
		}
		polygon := polygonFromRecord(pyx.GetM(record, "polygon"))
		trace := pyx.M{"pathIndex": index, "role": "include"}
		for k, v := range pyx.DeepCopyM(pyx.GetM(record, "polygon")) {
			trace[k] = v
		}
		traces = append(traces, trace)
		polygons = append(polygons, transformed(polygon))
	}
	if kind == "linear" && len(pyx.GetL(spec, "cutoutPathIndices")) > 0 {
		fail("geometry_linear_cutout_not_allowed")
	}
	for _, indexAny := range pyx.GetL(spec, "cutoutPathIndices") {
		index := pyx.Num(indexAny)
		record := pyx.GetM(paths, pyx.Str(index))
		if record == nil || pyx.GetM(record, "polygon") == nil {
			fail("geometry_cutout_contour_invalid")
		}
		polygon := polygonFromRecord(pyx.GetM(record, "polygon"))
		trace := pyx.M{"pathIndex": index, "role": "exclude"}
		for k, v := range pyx.DeepCopyM(pyx.GetM(record, "polygon")) {
			trace[k] = v
		}
		traces = append(traces, trace)
		cutouts = append(cutouts, transformed(polygon))
	}
	var metrics pyx.M
	var value float64
	unit := "м²"
	if kind == "linear" {
		value = UniqueLineLength(segments)
		gross := 0.0
		for _, s := range segments {
			gross += dist(s[0], s[1])
		}
		metrics = pyx.M{"length": value, "grossLength": gross, "overlapLength": math.Max(0, gross-value)}
		unit = "м"
	} else {
		metrics = UnionArea(polygons, cutouts)
		value = numOf(pyx.Get(metrics, "area"))
	}
	var control pyx.M
	if len(pyx.GetL(spec, "dimensionControls")) > 0 {
		control = ControlDimensions(page, spec, cal, entities)
		if kind != "linear" {
			cutoutPolys := []Polygon{}
			for _, c := range cutouts {
				cutoutPolys = append(cutoutPolys, polygonFromRecord(c.(pyx.M)))
			}
			indices := []int64{}
			for _, i := range pyx.GetL(spec, "cutoutPathIndices") {
				indices = append(indices, pyx.Num(i))
			}
			metrics = ApplyCutoutDimensions(metrics, polygons, cutoutPolys, indices, control)
			value = numOf(pyx.Get(metrics, "area"))
		}
		control = Wire(control).(pyx.M)
		delete(control, "sha256")
		control["sha256"] = DigestOf(control)
	}
	objectIDValue := objectID(matched[0], knownIDs)
	rowIDs := pyx.L{}
	for _, r := range rows {
		if containsStr(pyx.ToStrList(pyx.Get(spec, "operationKeys")), pyx.GetS(r, "operationKey")) &&
			(pyx.GetS(r, "objectId") == objectIDValue || containsStr(pyx.ToStrList(pyx.Get(r, "entityIds")), pyx.GetS(matched[0], "id"))) {
			rowIDs = append(rowIDs, pyx.Get(r, "id"))
		}
	}
	roundedMetrics := pyx.M{}
	for k, v := range metrics {
		roundedMetrics[k] = round8(numOf(v))
	}
	result := pyx.M{"id": pyx.Get(spec, "id"), "name": pyx.Get(spec, "name"), "objectId": objectIDValue,
		"scopeEntityId": pyx.Get(matched[0], "id"), "surfaceId": pyx.Get(spec, "surfaceId"),
		"operationKeys": pyx.Get(spec, "operationKeys"), "rowIds": rowIDs,
		"status": "measured_preliminary", "quantity": formatShort(value, 6), "displayQuantity": formatShort(value, 1),
		"unit": unit, "measureKind": kind, "calibration": cal, "contours": traces, "lines": lineTraces,
		"metrics": roundedMetrics,
		"sourceRefs": pyx.L{pyx.M{"fileId": pyx.Get(page, "fileId"), "page": pyx.Get(page, "page"),
			"region": pyx.Get(spec, "region")}},
		"pagePdfSha256": pyx.Get(page, "pagePdfSha256"),
		"sourceBounds": pyx.M{"widthPt": pyx.Get(page, "widthPt"), "heightPt": pyx.Get(page, "heightPt"),
			"rotation": pyx.Get(page, "rotation")},
		"quantityUseAllowed": pyx.GetB(spec, "workSurfaceVerified") && controlAllowsUse(control),
		"releaseReady":       false, "scopeSelection": "pinned_contours_overlay_checked",
		"limitation": pyx.Get(spec, "limitation"), "pending": pyx.Get(spec, "pending"),
		"profileSha256": DigestOf(spec)}
	if control != nil {
		result["dimensionControl"] = control
	}
	result = Wire(result).(pyx.M)
	inputs := pyx.M{}
	for _, k := range []string{"pagePdfSha256", "calibration", "contours", "lines"} {
		inputs[k] = pyx.Get(result, k)
	}
	if control != nil {
		inputs["dimensionControl"] = ControlInputs(pyx.GetM(result, "dimensionControl"))
	}
	result["geometryInputSha256"] = DigestOf(inputs)
	if expected := pyx.GetS(spec, "expectedInputsSha256"); expected != "" &&
		pyx.GetS(result, "geometryInputSha256") != expected {
		fail("geometry_profile_input_mismatch")
	}
	result["sha256"] = DigestOf(result)
	return result
}

func polygonFromRecord(record pyx.M) Polygon {
	outer := []point{}
	for _, p := range pyx.GetL(record, "outer") {
		pt, ok := toPoint(p)
		if !ok {
			fail("geometry_coordinate_invalid")
		}
		outer = append(outer, pt)
	}
	holes := [][]point{}
	for _, h := range pyx.GetL(record, "holes") {
		ring := []point{}
		for _, p := range pyx.GetL(h.(pyx.M), "outer") {
			pt, ok := toPoint(p)
			if !ok {
				fail("geometry_coordinate_invalid")
			}
			ring = append(ring, pt)
		}
		holes = append(holes, ring)
	}
	return Polygon{Outer: outer, Holes: holes}
}

func numOf(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	case json.Number:
		f, _ := n.Float64()
		return f
	}
	return 0
}

func round8(v float64) any {
	rounded := math.Round(v*1e8) / 1e8
	if rounded == math.Trunc(rounded) {
		return int64(rounded)
	}
	return rounded
}

func formatShort(v float64, digits int) string {
	pow := math.Pow(10, float64(digits))
	rounded := math.Round(v*pow) / pow
	s := pyx.Str(rounded)
	if !strings.Contains(s, ".") && !strings.Contains(s, "e") {
		return s
	}
	// Python str(round(v, n)) — минимальная запись
	for strings.HasSuffix(s, "0") && strings.Contains(s, ".") {
		s = s[:len(s)-1]
	}
	s = strings.TrimSuffix(s, ".")
	return s
}

func containsStr(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

// DigestOf — sha256 канонического JSON.
func DigestOf(v any) string {
	return canonjson.MustSha256(v)
}

// controlAllowsUse — порт условия quantityUseAllowed для opening_cutout.
func controlAllowsUse(control pyx.M) bool {
	if control == nil {
		return true
	}
	for _, cAny := range pyx.GetL(control, "calculations") {
		c := cAny.(pyx.M)
		if pyx.GetS(c, "purpose") == "opening_cutout" &&
			(pyx.GetS(c, "status") != "calculated" || pyx.GetS(c, "applicationStatus") != "applied_to_cutout") {
			return false
		}
	}
	return true
}

// GeometryProfiles — порт profiles(): приватные привязки чертежей проекта.
// INZH_GEOMETRY_PROFILES_JSON или встроенный снимок.
func GeometryProfiles() pyx.L {
	raw := os.Getenv("INZH_GEOMETRY_PROFILES_JSON")
	var data []byte
	if raw != "" {
		data = []byte(raw)
	} else {
		var err error
		data, err = assets.FS.ReadFile("config/geometry-profiles.json")
		if err != nil {
			fail("geometry_profiles_config_invalid")
		}
	}
	if len(data) > 200000 {
		fail("geometry_profiles_config_too_large")
	}
	value, err := canonjson.ParseCanonical(data)
	if err != nil {
		fail("geometry_profiles_config_invalid")
	}
	vm, ok := value.(pyx.M)
	if !ok {
		fail("geometry_profiles_config_invalid")
	}
	profiles, ok := pyx.Get(vm, "profiles").(pyx.L)
	if !ok || len(profiles) > 100 {
		fail("geometry_profiles_config_invalid")
	}
	return profiles
}

// GeometryPageRecord — (raw, prepared) страница для BuildReport.
type GeometryPageRecord struct {
	Raw      []byte
	Prepared pyx.M
}

// BuildReport — порт build_report().
func BuildReport(pageRecords []GeometryPageRecord, entities []pyx.M, rows []pyx.M, plans pyx.L) pyx.M {
	if plans == nil {
		plans = GeometryProfiles()
	}
	results := pyx.L{}
	checks := pyx.L{}
	for _, record := range pageRecords {
		raw, prepared := record.Raw, record.Prepared
		selected := []pyx.M{}
		for _, p := range plans {
			pm, _ := p.(pyx.M)
			if pm != nil && pyx.GetS(pm, "pagePdfSha256") == pyx.GetS(prepared, "pagePdfSha256") {
				selected = append(selected, pm)
			}
		}
		if len(selected) == 0 {
			checks = append(checks, pyx.M{"fileId": pyx.Get(prepared, "fileId"), "page": pyx.Get(prepared, "page"),
				"status": "scope_not_selected"})
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					code := "geometry_measurement_failed"
					if ge, ok := r.(*Error); ok {
						code = ge.Code
					}
					checks = append(checks, pyx.M{"fileId": pyx.Get(prepared, "fileId"),
						"page": pyx.Get(prepared, "page"), "status": "internal_check", "code": code})
				}
			}()
			var page pyx.M
			if len(raw) > 0 {
				var err error
				page, err = VectorPage(raw, prepared)
				if err != nil {
					panic(err)
				}
			}
			for _, plan := range selected {
				results = append(results, MeasureScope(page, plan, entities, rows))
			}
			checks = append(checks, pyx.M{"fileId": pyx.Get(prepared, "fileId"), "page": pyx.Get(prepared, "page"),
				"status": "measured", "candidateContourCount": int64(len(pyx.GetL(page, "candidates")))})
		}()
	}
	report := Wire(pyx.M{"version": Version, "mode": "local_only", "newModelCalls": int64(0),
		"newModelInputTokens": int64(0), "quantitiesChanged": false,
		"geometryMeasured": len(results) > 0, "sourceFactsModified": false,
		"measurements": results, "pageChecks": checks, "draftApplications": pyx.L{},
		"note": "Проверенные размерные подписи автоматически используются в связанных геометрических расчётах. Площадь проекции, ремонта и слоя различаются. Применение в черновой строке требует подтверждённого контура именно её операции. Сохранённые ответы не изменены."}).(pyx.M)
	delete(report, "sha256")
	report["sha256"] = DigestOf(report)
	return report
}
