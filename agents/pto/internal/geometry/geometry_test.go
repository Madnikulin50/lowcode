// Порты tests/test_geometry_measurement.py (pure-уровень): union_area,
// unique_line_length, measured_volume, wire, calibration, measure_scope.
package geometry

import (
	"math"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func rect(x0, y0, x1, y1 float64) pyx.M {
	return pyx.M{"outer": pyx.L{pyx.L{x0, y0}, pyx.L{x1, y0}, pyx.L{x1, y1}, pyx.L{x0, y1}}}
}

func almostEq(t *testing.T, got, want float64) {
	t.Helper()
	if d := got - want; d > 1e-6 || d < -1e-6 {
		t.Fatalf("got %v want %v", got, want)
	}
}

func mustFail(t *testing.T, code string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		ge, ok := r.(*Error)
		if !ok || ge.Code != code {
			t.Fatalf("panic=%v, want %s", r, code)
		}
	}()
	fn()
}

func TestWireLineCoordinateTuplesStable(t *testing.T) {
	got := Wire(pyx.L{pyx.L{pyx.L{30.0, 40.0}, pyx.L{60.0, 40.0}}})
	want := pyx.L{pyx.L{pyx.L{int64(30), int64(40)}, pyx.L{int64(60), int64(40)}}}
	if canonjson.MustCanonical(got) != canonjson.MustCanonical(want) {
		t.Fatalf("wire=%v", got)
	}
}

func TestUnionOverlapHoleAndDisjoint(t *testing.T) {
	triangle := func(pts ...float64) pyx.M {
		outer := pyx.L{}
		for i := 0; i < len(pts); i += 2 {
			outer = append(outer, pyx.L{pts[i], pts[i+1]})
		}
		return pyx.M{"outer": outer}
	}
	cases := []struct {
		polygons pyx.L
		expected float64
	}{
		{pyx.L{rect(0, 0, 2, 2)}, 4},
		{pyx.L{rect(0, 0, 2, 2), rect(1, 0, 3, 2)}, 6},
		{pyx.L{rect(0, 0, 2, 2), rect(0, 0, 2, 2)}, 4},
		{pyx.L{rect(0, 0, 1, 1), rect(2, 0, 3, 1)}, 2},
		{pyx.L{pyx.M{"outer": pyx.Get(rect(0, 0, 4, 4), "outer"), "holes": pyx.L{pyx.Get(rect(1, 1, 3, 3), "outer")}}}, 12},
		{pyx.L{pyx.M{"outer": pyx.Get(rect(0, 0, 4, 4), "outer"), "holes": pyx.L{pyx.Get(rect(1, 1, 3, 3), "outer")}}, rect(1, 1, 3, 3)}, 16},
		{pyx.L{triangle(0, 0, 2, 0, 1, 2), triangle(0, 1, 2, 1, 1, -1)}, 2.75},
	}
	for _, tc := range cases {
		got := UnionArea(tc.polygons, pyx.L{})
		almostEq(t, numOf(pyx.Get(got, "area")), tc.expected)
	}
}

func TestConcaveAndClockwiseShapes(t *testing.T) {
	outer := pyx.L{pyx.L{0.0, 0.0}, pyx.L{3.0, 0.0}, pyx.L{3.0, 1.0}, pyx.L{1.0, 1.0}, pyx.L{1.0, 3.0}, pyx.L{0.0, 3.0}}
	poly := pyx.M{"outer": outer}
	almostEq(t, numOf(pyx.Get(UnionArea(pyx.L{poly}, pyx.L{}), "area")), 5)
	// По часовой — та же площадь.
	reversed := pyx.L{}
	for i := len(outer) - 1; i >= 0; i-- {
		reversed = append(reversed, outer[i])
	}
	poly["outer"] = reversed
	almostEq(t, numOf(pyx.Get(UnionArea(pyx.L{poly}, pyx.L{}), "area")), 5)
}

func TestCutoutTouchingBoundaryAndOverlappingCutoutsCountOnce(t *testing.T) {
	r := UnionArea(pyx.L{rect(0, 0, 4, 4)}, pyx.L{rect(3, 1, 5, 3), rect(3, 1, 5, 3)})
	almostEq(t, numOf(pyx.Get(r, "area")), 14)
	almostEq(t, numOf(pyx.Get(r, "cutoutArea")), 2)
	almostEq(t, numOf(pyx.Get(UnionArea(pyx.L{rect(0, 0, 4, 4)}, pyx.L{rect(1, 1, 3, 3)}), "area")), 12)
}

func TestInvalidShapesAreNotZero(t *testing.T) {
	for _, poly := range []pyx.M{
		{"outer": pyx.L{pyx.L{0.0, 0.0}, pyx.L{2.0, 2.0}, pyx.L{0.0, 2.0}, pyx.L{2.0, 0.0}}},
		{"outer": pyx.L{pyx.L{0.0, 0.0}, pyx.L{1.0, 0.0}, pyx.L{2.0, 0.0}}},
		{"outer": pyx.L{pyx.L{0.0, 0.0}, pyx.L{1.0, math.NaN()}, pyx.L{0.0, 1.0}}},
		{"outer": pyx.Get(rect(0, 0, 2, 2), "outer"), "holes": pyx.L{pyx.Get(rect(3, 3, 4, 4), "outer")}},
		{"outer": pyx.Get(rect(0, 0, 4, 4), "outer"), "holes": pyx.L{pyx.Get(rect(1, 1, 3, 3), "outer"), pyx.Get(rect(2, 2, 3.5, 3.5), "outer")}},
	} {
		func() {
			defer func() {
				if r := recover(); r == nil {
					t.Fatalf("poly %v must fail", poly)
				}
			}()
			UnionArea(pyx.L{poly}, pyx.L{})
		}()
	}
}

func TestLineUnionReversedAndCrossing(t *testing.T) {
	almostEq(t, UniqueLineLength([][2]point{{{0, 0}, {3, 0}}, {{4, 0}, {2, 0}}, {{1, -1}, {1, 1}}}), 6)
	almostEq(t, UniqueLineLength([][2]point{{{0, 0}, {3, 4}}, {{3, 4}, {0, 0}}}), 5)
	mustFail(t, "geometry_coordinate_invalid", func() {
		UniqueLineLength([][2]point{{{0, 0}, {math.NaN(), 1}}})
	})
}

func TestVolumesNeedKnownThicknessUnitAndLayerScope(t *testing.T) {
	almostEq(t, MeasuredVolume(10, 80.0, "mm", true), .8)
	mustFail(t, "geometry_thickness_missing", func() { MeasuredVolume(10, nil, "m", true) })
	mustFail(t, "geometry_thickness_unit_missing", func() { MeasuredVolume(10, .08, "", true) })
	mustFail(t, "geometry_layer_scope_unverified", func() { MeasuredVolume(10, .08, "m", false) })
	mustFail(t, "geometry_thickness_invalid", func() { MeasuredVolume(10, -1.0, "m", true) })
}

// measurePage — синтетическая страница с калибровочными линиями и прямоугольником
// (аналог fixture() без fitz): масштаб 1:10, 1000мм по x, 500мм по y.
func measurePage() (pyx.M, pyx.M, []pyx.M) {
	sx := 10 * .0254 / 72
	paths := pyx.M{}
	line := func(i int, x0, y0, x1, y1 float64) {
		paths[pyx.Str(int64(i))] = pyx.M{"pathIndex": int64(i),
			"segments": pyx.L{pyx.L{pyx.L{x0, y0}, pyx.L{x1, y1}}}}
	}
	line(0, 30, 40, 30+1/sx, 40)
	line(1, 30, 35, 30, 45)
	line(2, 30+1/sx, 35, 30+1/sx, 45)
	line(3, 20, 80, 20, 80+.5/sx)
	line(4, 15, 80, 25, 80)
	line(5, 15, 80+.5/sx, 25, 80+.5/sx)
	paths["6"] = pyx.M{"pathIndex": int64(6),
		"segments": pyx.L{
			pyx.L{pyx.L{50.0, 100.0}, pyx.L{50 + 1/sx, 100.0}},
			pyx.L{pyx.L{50 + 1/sx, 100.0}, pyx.L{50 + 1/sx, 100 + .5/sx}},
			pyx.L{pyx.L{50 + 1/sx, 100 + .5/sx}, pyx.L{50.0, 100 + .5/sx}},
			pyx.L{pyx.L{50.0, 100 + .5/sx}, pyx.L{50.0, 100.0}},
		},
		"polygon": pyx.M{"outer": pyx.L{
			pyx.L{50.0, 100.0}, pyx.L{50 + 1/sx, 100.0}, pyx.L{50 + 1/sx, 100 + .5/sx}, pyx.L{50.0, 100 + .5/sx}}}}
	page := pyx.M{"fileId": "f", "page": int64(1), "pagePdfSha256": "abc",
		"widthPt": 500.0, "heightPt": 500.0, "rotation": int64(0),
		"paths": paths,
		"words": pyx.L{
			pyx.M{"text": "Scale 1:10", "bboxPt": pyx.L{30.0, 20.0, 80.0, 30.0}},
			pyx.M{"text": "1000", "bboxPt": pyx.L{30.0, 60.0, 60.0, 70.0}},
			pyx.M{"text": "500", "bboxPt": pyx.L{30.0, 250.0, 55.0, 260.0}},
		}}
	spec := pyx.M{"id": "takeoff", "name": "Synthetic surface", "entitySuffix": "scope",
		"surfaceId": "surface-A", "operationKeys": pyx.L{"tile"}, "pathIndices": pyx.L{int64(6)},
		"region": "Selected surface", "limitation": "Preliminary", "pending": pyx.L{},
		"calibration": pyx.M{"scaleCaption": "1:10", "scaleDenominator": int64(10),
			"anchors": pyx.L{
				pyx.M{"axis": "x", "literal": "1000", "unit": "mm", "baselinePath": int64(0), "guidePaths": pyx.L{int64(1), int64(2)}},
				pyx.M{"axis": "y", "literal": "500", "unit": "mm", "baselinePath": int64(3), "guidePaths": pyx.L{int64(4), int64(5)}},
			}}}
	entities := []pyx.M{{"id": "scope", "kind": "work_scope",
		"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1)}}}}
	return page, spec, entities
}

func TestCalibrationAndMeasureScope(t *testing.T) {
	page, spec, entities := measurePage()
	cal := Calibration(page, pyx.GetM(spec, "calibration"))
	if pyx.GetS(cal, "status") != "checked_two_axes" {
		t.Fatalf("calibration=%v", cal)
	}
	sx := 10 * .0254 / 72
	almostEq(t, numOf(pyx.Get(cal, "xMetresPerPt")), sx)
	almostEq(t, numOf(pyx.Get(cal, "yMetresPerPt")), sx)
	rows := []pyx.M{{"id": "operation", "kind": "work", "objectId": "scope", "operationKey": "tile",
		"entityIds": pyx.L{"scope"}}}
	result := MeasureScope(page, spec, entities, rows)
	if pyx.GetS(result, "status") != "measured_preliminary" {
		t.Fatalf("result=%v", result)
	}
	almostEq(t, numOf(pyx.Get(result, "metrics").(pyx.M)["area"]), .5)
	if pyx.GetS(result, "quantity") != "0.5" {
		t.Fatalf("quantity=%v", pyx.Get(result, "quantity"))
	}
	if got := pyx.ToStrList(pyx.Get(result, "rowIds")); len(got) != 1 || got[0] != "operation" {
		t.Fatalf("rowIds=%v", got)
	}
	if pyx.GetS(result, "unit") != "м²" {
		t.Fatalf("unit=%v", pyx.Get(result, "unit"))
	}
	// Линейный обмер.
	spec2 := pyx.DeepCopyM(spec)
	spec2["measureKind"] = "linear"
	spec2["pathIndices"] = pyx.L{int64(0)}
	spec2["id"] = "line-takeoff"
	result = MeasureScope(page, spec2, entities, rows)
	almostEq(t, numOf(pyx.Get(result, "metrics").(pyx.M)["length"]), 1.0)
	if pyx.GetS(result, "unit") != "м" {
		t.Fatalf("unit=%v", pyx.Get(result, "unit"))
	}
}

func TestCalibrationGuards(t *testing.T) {
	page, spec, _ := measurePage()
	mustFail(t, "geometry_scale_caption_missing", func() {
		bad := pyx.DeepCopyM(spec)
		pyx.GetM(bad, "calibration")["scaleCaption"] = "1:50"
		Calibration(page, pyx.GetM(bad, "calibration"))
	})
	mustFail(t, "geometry_dimension_label_missing", func() {
		bad := pyx.DeepCopyM(spec)
		pyx.GetL(pyx.GetM(bad, "calibration"), "anchors")[0].(pyx.M)["literal"] = "2000"
		Calibration(page, pyx.GetM(bad, "calibration"))
	})
	mustFail(t, "geometry_scale_conflict", func() {
		bad := pyx.DeepCopyM(spec)
		pyx.GetM(bad, "calibration")["scaleDenominator"] = int64(20)
		Calibration(page, pyx.GetM(bad, "calibration"))
	})
	mustFail(t, "geometry_two_axis_calibration_required", func() {
		bad := pyx.DeepCopyM(spec)
		anchors := pyx.GetL(pyx.GetM(bad, "calibration"), "anchors")
		pyx.GetM(bad, "calibration")["anchors"] = pyx.L{anchors[0]}
		Calibration(page, pyx.GetM(bad, "calibration"))
	})
}

func TestMeasureScopeGuards(t *testing.T) {
	page, spec, entities := measurePage()
	mustFail(t, "geometry_object_scope_missing", func() {
		MeasureScope(page, spec, nil, nil)
	})
	mustFail(t, "geometry_contours_missing_or_repeated", func() {
		bad := pyx.DeepCopyM(spec)
		bad["pathIndices"] = pyx.L{int64(6), int64(6)}
		MeasureScope(page, bad, entities, nil)
	})
	mustFail(t, "geometry_selected_contour_invalid", func() {
		bad := pyx.DeepCopyM(spec)
		bad["pathIndices"] = pyx.L{int64(99)}
		MeasureScope(page, bad, entities, nil)
	})
	// dimensionControls: размерные подписи выбираются из native-источника.
	bad := pyx.DeepCopyM(spec)
	bad["dimensionControls"] = pyx.L{
		pyx.M{"id": "width", "name": "width", "objectSuffix": "scope", "surfaceId": "surface-A",
			"parameter": "width", "unit": "mm", "valueRole": "measured",
			"label":    pyx.M{"literal": "1000", "bboxPt": pyx.L{30.0, 60.0, 60.0, 70.0}},
			"geometry": pyx.M{"pathIndex": int64(6), "axis": "x"}},
		pyx.M{"id": "length", "name": "length", "objectSuffix": "scope", "surfaceId": "surface-A",
			"parameter": "length", "unit": "mm", "valueRole": "measured",
			"label":    pyx.M{"literal": "500", "bboxPt": pyx.L{30.0, 250.0, 55.0, 260.0}},
			"geometry": pyx.M{"pathIndex": int64(6), "axis": "y"}},
	}
	bad["controlledCalculations"] = pyx.L{pyx.M{"id": "area", "name": "Footprint",
		"surfaceId": "surface-A", "purpose": "plan_footprint", "parameterIds": pyx.L{"width", "length"}}}
	result := MeasureScope(page, bad, entities, nil)
	control := pyx.GetM(result, "dimensionControl")
	if control == nil {
		t.Fatal("dimensionControl missing")
	}
	checks := pyx.GetL(control, "checks")
	if len(checks) != 2 || pyx.GetS(checks[0].(pyx.M), "selectedValue") != "1" ||
		pyx.GetS(checks[1].(pyx.M), "selectedValue") != "0.5" {
		t.Fatalf("checks=%v", checks)
	}
	calcs := pyx.GetL(control, "calculations")
	if len(calcs) != 1 || pyx.GetS(calcs[0].(pyx.M), "quantity") != "0.5" ||
		!pyx.GetB(calcs[0].(pyx.M), "automatic") {
		t.Fatalf("calculations=%v", calcs)
	}
	// График 2% больше подписи → document_dimension_selected (не matches_graphic).
	wrongPage := pyx.DeepCopyM(page)
	ring := pyx.GetL(pyx.GetM(pyx.GetM(pyx.GetM(wrongPage, "paths"), "6"), "polygon"), "outer")
	left := numF2(ring[0].(pyx.L)[0])
	for _, p := range ring {
		pl := p.(pyx.L)
		pl[0] = left + (numF2(pl[0])-left)*1.02
	}
	control = pyx.GetM(MeasureScope(wrongPage, bad, entities, nil), "dimensionControl")
	if pyx.GetS(pyx.GetL(control, "checks")[0].(pyx.M), "status") != "document_dimension_selected" {
		t.Fatalf("status=%v", pyx.GetS(pyx.GetL(control, "checks")[0].(pyx.M), "status"))
	}
}

func TestFullOpeningControlledArea(t *testing.T) {
	report := func() pyx.M {
		return pyx.M{"calculations": pyx.L{pyx.M{"id": "opening", "status": "calculated",
			"purpose": "opening_cutout", "targetCutoutPathIndex": int64(9), "quantity": "1"}}, "applied": pyx.L{}}
	}
	outer := pyx.L{rect(0, 0, 4, 4)}
	cuts := []Polygon{polygonFromRecord(rect(1, 1, 2.01, 2))}
	c := report()
	m := ApplyCutoutDimensions(UnionArea(outer, cutoutsToMaps(cuts)), outer, cuts, []int64{9}, c)
	almostEq(t, numOf(pyx.Get(m, "area")), 15)
	if len(pyx.GetL(c, "applied")) != 1 || pyx.Num(pyx.Get(pyx.GetL(c, "applied")[0].(pyx.M), "value")) != 1 {
		t.Fatalf("applied=%v", pyx.GetL(c, "applied"))
	}
	// Обрезанный или перекрытый проём — без замены.
	for _, tc := range []struct {
		cuts    []Polygon
		indices []int64
	}{
		{[]Polygon{polygonFromRecord(rect(3.5, 1, 4.5, 2))}, []int64{9}},
		{[]Polygon{polygonFromRecord(rect(1, 1, 2, 2)), polygonFromRecord(rect(1.5, 1, 2.5, 2))}, []int64{9, 10}},
	} {
		c = report()
		before := UnionArea(outer, cutoutsToMaps(tc.cuts))
		after := ApplyCutoutDimensions(before, outer, tc.cuts, tc.indices, c)
		if canonjson.MustCanonical(after) != canonjson.MustCanonical(before) {
			t.Fatalf("clipped/overlapping cutout must not change metrics: %v", after)
		}
		if len(pyx.GetL(c, "applied")) != 0 {
			t.Fatalf("applied=%v", pyx.GetL(c, "applied"))
		}
	}
}

func TestApplyToDraftRequiresVerifiedSurfaceAndExactRow(t *testing.T) {
	raw := vectorFixturePDF()
	prepared := pyx.M{"fileId": "f", "page": int64(1), "pagePdfSha256": DigestBytes(raw)}
	page, err := VectorPage(raw, prepared)
	if err != nil {
		t.Fatal(err)
	}
	_, spec, entities := measurePage()
	spec["workSurfaceVerified"] = true
	spec["calibration"] = pyx.M{"scaleCaption": "1:10", "scaleDenominator": int64(10),
		"anchors": pyx.L{
			pyx.M{"axis": "x", "literal": "1000", "unit": "mm", "baselinePath": int64(0), "guidePaths": pyx.L{int64(1), int64(2)}},
			pyx.M{"axis": "y", "literal": "500", "unit": "mm", "baselinePath": int64(3), "guidePaths": pyx.L{int64(4), int64(5)}},
		}}
	rows := []pyx.M{
		{"id": "row", "unit": "м²", "status": "insufficient_data", "quantity": nil, "programCalculatedQuantity": nil},
		{"id": "other", "unit": "м²", "status": "preliminary", "quantity": nil, "programCalculatedQuantity": nil},
	}
	measurement := MeasureScope(page, spec, entities, []pyx.M{{"id": "row", "operationKey": "tile", "objectId": "scope"}})
	report := pyx.M{"measurements": pyx.L{measurement}}
	ApplyToDraft(report, rows)
	if pyx.Str(pyx.Get(rows[0], "programCalculatedQuantity")) != "0.5" || pyx.Get(rows[0], "quantity") != nil ||
		pyx.GetS(rows[0], "status") != "preliminary" {
		t.Fatalf("row=%v", rows[0])
	}
	if pyx.Get(rows[1], "programCalculatedQuantity") != nil {
		t.Fatal("unlinked row must stay empty")
	}
	first := canonjson.MustCanonical(report)
	ApplyToDraft(report, rows)
	if canonjson.MustCanonical(report) != first {
		t.Fatal("repeated apply must be idempotent")
	}
	// Без verified work surface — нет применения.
	spec["workSurfaceVerified"] = false
	measurement = MeasureScope(page, spec, entities, []pyx.M{{"id": "row", "operationKey": "tile", "objectId": "scope"}})
	report = pyx.M{"measurements": pyx.L{measurement}}
	if got := ApplyToDraft(report, rows); len(got) != 0 {
		t.Fatalf("applications=%v", got)
	}
}
