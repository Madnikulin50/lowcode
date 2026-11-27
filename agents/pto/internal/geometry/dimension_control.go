// Порт geometry_dimension_control.py: закреплённые размеры чертежа как входы
// расчёта, без provider I/O. Профиль связывает native-подпись, физический
// объект и геометрическое свойство. Ни близость, ни равные числа, ни площадь
// застройки не идентифицируют площадь ремонта.
package geometry

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// DimensionControlVersion — порт VERSION.
const DimensionControlVersion = "INZH-GEOMETRY-DIMENSION-CONTROL-2026.10-31.1"

var factRoles = map[string]bool{"measured": true, "design_selected": true, "source_value": true}
var factExcluded = map[string]bool{"project_quantity": true, "control_estimate": true,
	"quotation": true, "metadata": true, "document": true}

// factUnits — порт FACT_UNITS (Decimal-точность через float64-факторы).
var factUnits = map[string]float64{"mm": .001, "мм": .001, "cm": .01, "см": .01, "m": 1, "м": 1}

// ControlInputs — порт control_inputs(): доказательство источника без
// upload/job идентификаторов.
func ControlInputs(report pyx.M) pyx.M {
	value := pyx.DeepCopyM(report)
	delete(value, "sha256")
	for _, key := range []string{"checks", "calculations"} {
		for _, itemAny := range pyx.GetL(value, key) {
			item := itemAny.(pyx.M)
			delete(item, "objectId")
			if fb := pyx.GetM(item, "factBinding"); fb != nil {
				delete(fb, "entityId")
			}
			for _, refAny := range pyx.GetL(item, "sourceRefs") {
				if rm, ok := refAny.(pyx.M); ok {
					delete(rm, "fileId")
				}
			}
		}
	}
	return value
}

// textNumber — порт text_number().
func textNumber(value any) (string, error) {
	s := strings.ReplaceAll(pyx.Str(value), ",", ".")
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 {
		return "", &Error{Code: "dimension_control_positive_value_required"}
	}
	return formatNormalized(f), nil
}

// formatNormalized — Decimal.normalize() в форме 'f'.
func formatNormalized(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	return s
}

// entityFor — порт entity_for().
func entityFor(suffix string, entities []pyx.M) (pyx.M, error) {
	values := []pyx.M{}
	for _, e := range entities {
		if pyx.GetS(e, "id") == suffix || strings.HasSuffix(pyx.GetS(e, "id"), ":"+suffix) {
			values = append(values, e)
		}
	}
	if len(values) != 1 || factExcluded[pyx.GetS(values[0], "kind")] {
		return nil, &Error{Code: "dimension_control_object_ambiguous"}
	}
	return values[0], nil
}

var dimensionTokenRe = regexp.MustCompile(`^\d+(?:[.,]\d+)?$`)

// labelValue — порт label_value().
func labelValue(page pyx.M, label pyx.M) (string, pyx.M, error) {
	box := pyx.GetL(label, "bboxPt")
	candidates := []pyx.M{}
	for _, w := range pyx.GetL(page, "words") {
		wm, _ := w.(pyx.M)
		if wm == nil || pyx.GetS(wm, "text") != pyx.GetS(label, "literal") {
			continue
		}
		wbox := pyx.GetL(wm, "bboxPt")
		match := len(wbox) == len(box)
		for i := 0; match && i < len(box); i++ {
			if math.Abs(numF2(wbox[i])-numF2(box[i])) >= .5 {
				match = false
			}
		}
		if match {
			candidates = append(candidates, wm)
		}
	}
	if len(candidates) != 1 {
		return "", nil, &Error{Code: "dimension_control_label_missing_or_ambiguous"}
	}
	tokens := strings.FieldsFunc(pyx.GetS(label, "literal"), func(r rune) bool {
		return r == 'x' || r == 'х' || r == 'Х' || r == 'X' || r == '×'
	})
	component := int(pyx.Num(pyx.Get(label, "component")))
	if component < 0 || component >= len(tokens) {
		return "", nil, &Error{Code: "dimension_control_label_not_dimension"}
	}
	for _, t := range tokens {
		if !dimensionTokenRe.MatchString(t) {
			return "", nil, &Error{Code: "dimension_control_label_not_dimension"}
		}
	}
	value, err := textNumber(tokens[component])
	if err != nil {
		return "", nil, err
	}
	return value, candidates[0], nil
}

// ControlDimensions — порт control_dimensions().
func ControlDimensions(page pyx.M, profile pyx.M, calibration pyx.M, entities []pyx.M) pyx.M {
	checks := pyx.L{}
	for _, specAny := range pyx.GetL(profile, "dimensionControls") {
		spec := specAny.(pyx.M)
		check := pyx.M{"id": pyx.Get(spec, "id"), "name": pyx.Get(spec, "name"),
			"parameter": pyx.Get(spec, "parameter"), "surfaceId": pyx.Get(spec, "surfaceId"),
			"selectedValue": nil, "unit": "m", "inputAllowed": false, "sourceRefs": pyx.L{}, "reason": ""}
		func() {
			defer func() {
				if r := recover(); r != nil {
					code := "dimension_control_failed"
					if ge, ok := r.(*Error); ok {
						code = ge.Code
					}
					check["status"] = "unresolved"
					check["reason"] = code
					check["inputAllowed"] = false
					check["selectedValue"] = nil
				}
			}()
			obj, err := entityFor(pyx.GetS(spec, "objectSuffix"), entities)
			if err != nil {
				panic(err)
			}
			check["objectId"] = pyx.Get(obj, "id")
			if (pyx.GetS(spec, "valueRole") != "measured" && pyx.GetS(spec, "valueRole") != "design_selected") ||
				factUnits[pyx.GetS(spec, "unit")] == 0 {
				panic(&Error{Code: "dimension_control_role_or_unit_unresolved"})
			}
			raw, label, err := labelValue(page, pyx.GetM(spec, "label"))
			if err != nil {
				panic(err)
			}
			rawFloat, _ := strconv.ParseFloat(raw, 64)
			value := rawFloat * factUnits[pyx.GetS(spec, "unit")]
			if binding := pyx.GetM(spec, "factBinding"); binding != nil {
				entity, err := entityFor(pyx.GetS(binding, "entitySuffix"), entities)
				if err != nil {
					panic(err)
				}
				field := pyx.GetS(binding, "field")
				role := pyx.GetS(pyx.GetM(entity, "valueRoles"), field)
				if role == "" {
					role = "source_value"
				}
				if !factRoles[role] {
					panic(&Error{Code: "dimension_control_range_not_selected"})
				}
				values := pyx.GetM(entity, "values")
				if values == nil {
					values = pyx.M{}
					for _, v := range pyx.GetL(entity, "values") {
						vm, _ := v.(pyx.M)
						if vm != nil {
							values[pyx.GetS(vm, "field")] = pyx.Get(vm, "value")
						}
					}
				}
				pageHit := false
				for _, r := range pyx.GetL(entity, "sourceRefs") {
					rm, _ := r.(pyx.M)
					if rm != nil && pyx.GetS(rm, "fileId") == pyx.GetS(page, "fileId") &&
						pyx.Num(pyx.Get(rm, "page")) == pyx.Num(pyx.Get(page, "page")) {
						pageHit = true
					}
				}
				if pyx.Str(pyx.Get(values, field)) != raw || !pageHit {
					panic(&Error{Code: "dimension_control_fact_conflict"})
				}
				unit := pyx.GetS(pyx.GetM(entity, "parameterUnits"), field)
				if unit == "" {
					unit = pyx.GetS(entity, "unit")
				}
				if unit != "" && (factUnits[unit] == 0 || factUnits[unit] != factUnits[pyx.GetS(spec, "unit")]) {
					panic(&Error{Code: "dimension_control_fact_unit_conflict"})
				}
				check["factBinding"] = pyx.M{"entityId": pyx.Get(entity, "id"), "field": field}
			}
			geometry := pyx.GetM(spec, "geometry")
			record := pyx.GetM(pyx.GetM(page, "paths"), pyx.Str(pyx.Get(geometry, "pathIndex")))
			if record == nil || pyx.GetM(record, "polygon") == nil {
				panic(&Error{Code: "dimension_control_contour_missing"})
			}
			axis := pyx.GetS(geometry, "axis")
			if axis != "x" && axis != "y" {
				panic(&Error{Code: "dimension_control_axis_invalid"})
			}
			coordinates := []float64{}
			for _, p := range pyx.GetL(pyx.GetM(record, "polygon"), "outer") {
				pt, ok := toPoint(p)
				if !ok {
					panic(&Error{Code: "dimension_control_contour_missing"})
				}
				if axis == "x" {
					coordinates = append(coordinates, pt[0])
				} else {
					coordinates = append(coordinates, pt[1])
				}
			}
			lo, hi := coordinates[0], coordinates[0]
			for _, c := range coordinates {
				lo = math.Min(lo, c)
				hi = math.Max(hi, c)
			}
			measured := (hi - lo) * numOf(pyx.Get(calibration, axis+"MetresPerPt"))
			errorPercent := (measured/value - 1) * 100
			if !pyx.GetB(spec, "explicitUnit") && math.Abs(errorPercent) > 10 {
				panic(&Error{Code: "dimension_control_scale_or_object_conflict"})
			}
			unitBasis := "checked_two_axis_scale"
			if pyx.GetB(spec, "explicitUnit") {
				unitBasis = "explicit_unit"
			}
			status := "document_dimension_selected"
			if math.Abs(errorPercent) <= .5 {
				status = "matches_graphic"
			}
			check["rawValue"] = raw
			check["sourceUnit"] = pyx.Get(spec, "unit")
			check["selectedValue"] = formatNormalized(value)
			check["graphicValue"] = measured
			check["differencePercent"] = round4f(errorPercent)
			check["inputAllowed"] = true
			check["sourceLabel"] = pyx.DeepCopy(label)
			check["valueRole"] = pyx.Get(spec, "valueRole")
			check["unitBasis"] = unitBasis
			check["status"] = status
			check["reason"] = "Размерная подпись выбрана для расчёта; графический обмер сохранён для сверки."
			check["sourceRefs"] = pyx.L{pyx.M{"fileId": pyx.Get(page, "fileId"), "page": pyx.Get(page, "page"),
				"region": pyx.Get(spec, "name")}}
		}()
		checks = append(checks, Wire(check).(pyx.M))
	}
	groups := map[string][]pyx.M{}
	for _, cAny := range checks {
		c := cAny.(pyx.M)
		if pyx.GetS(c, "objectId") != "" {
			key := pyx.GetS(c, "objectId") + "|" + pyx.GetS(c, "surfaceId") + "|" + pyx.GetS(c, "parameter")
			groups[key] = append(groups[key], c)
		}
	}
	for _, group := range groups {
		values := map[string]bool{}
		for _, c := range group {
			if pyx.GetB(c, "inputAllowed") {
				values[pyx.GetS(c, "selectedValue")] = true
			}
		}
		conflict := len(values) > 1
		if len(group) > 1 {
			for _, c := range group {
				if !pyx.GetB(c, "inputAllowed") {
					conflict = true
				}
			}
		}
		if conflict {
			for _, c := range group {
				c["status"] = "source_conflict"
				c["selectedValue"] = nil
				c["inputAllowed"] = false
				c["reason"] = "Подписи одного параметра противоречат друг другу. Автоподстановка остановлена только для зависимого расчёта."
			}
		}
	}
	calculations := pyx.L{}
	for _, specAny := range pyx.GetL(profile, "controlledCalculations") {
		spec := specAny.(pyx.M)
		record := pyx.M{"id": pyx.Get(spec, "id"), "name": pyx.Get(spec, "name"),
			"surfaceId": pyx.Get(spec, "surfaceId"), "purpose": pyx.Get(spec, "purpose"),
			"parameterIds": pyx.Get(spec, "parameterIds"), "quantity": nil, "unit": "м²",
			"status": "insufficient_data", "automatic": false, "sourceRefs": pyx.L{}}
		values := []pyx.M{}
		for _, key := range pyx.GetL(spec, "parameterIds") {
			for _, cAny := range checks {
				if pyx.GetS(cAny.(pyx.M), "id") == pyx.Str(key) {
					values = append(values, cAny.(pyx.M))
				}
			}
		}
		valid := len(values) == 2
		if valid {
			objectIDs := map[string]bool{}
			for _, c := range values {
				if c == nil || !pyx.GetB(c, "inputAllowed") || pyx.GetS(c, "surfaceId") != pyx.GetS(spec, "surfaceId") {
					valid = false
				}
				objectIDs[pyx.GetS(c, "objectId")] = true
			}
			if len(objectIDs) != 1 {
				valid = false
			}
		}
		if valid {
			v0, _ := strconv.ParseFloat(pyx.GetS(values[0], "selectedValue"), 64)
			v1, _ := strconv.ParseFloat(pyx.GetS(values[1], "selectedValue"), 64)
			refs := pyx.L{}
			seen := map[string]bool{}
			for _, c := range values {
				for _, r := range pyx.GetL(c, "sourceRefs") {
					rm := r.(pyx.M)
					key := pyx.GetS(rm, "fileId") + "|" + pyx.Str(pyx.Get(rm, "page")) + "|" + pyx.GetS(rm, "region")
					if !seen[key] {
						seen[key] = true
						refs = append(refs, r)
					}
				}
			}
			record["quantity"] = formatNormalized(v0 * v1)
			record["objectId"] = pyx.Get(values[0], "objectId")
			record["status"] = "calculated"
			record["automatic"] = true
			record["sourceRefs"] = refs
			if pyx.Get(spec, "targetCutoutPathIndex") != nil {
				record["targetCutoutPathIndex"] = pyx.Get(spec, "targetCutoutPathIndex")
			}
		} else {
			record["reason"] = "Не подтверждены размеры, единицы или принадлежность одной поверхности."
		}
		calculations = append(calculations, record)
	}
	report := Wire(pyx.M{"version": DimensionControlVersion, "checks": checks,
		"calculations": calculations, "applied": pyx.L{}, "sourceFactsModified": false,
		"newModelCalls": int64(0)}).(pyx.M)
	return report
}

// ApplyCutoutDimensions — порт apply_cutout_dimensions(): коррекция площади
// полностью включённого проёма, никогда его положения.
func ApplyCutoutDimensions(metrics pyx.M, polygons pyx.L, cutouts []Polygon, indices []int64, report pyx.M) pyx.M {
	result := pyx.DeepCopyM(metrics)
	for _, cAny := range pyx.GetL(report, "calculations") {
		c := cAny.(pyx.M)
		index := pyx.Num(pyx.Get(c, "targetCutoutPathIndex"))
		found := false
		for _, i := range indices {
			if i == index {
				found = true
			}
		}
		if pyx.GetS(c, "status") != "calculated" || pyx.GetS(c, "purpose") != "opening_cutout" || !found {
			continue
		}
		cut := cutouts[indexOfInt(indices, index)]
		area := ringArea(cut.Outer)
		contribution := numOf(pyx.Get(UnionArea(polygons, pyx.L{polygonToMap(cut)}), "cutoutArea"))
		others := []Polygon{}
		for i, v := range cutouts {
			if indices[i] != index {
				others = append(others, v)
			}
		}
		othersArea := 0.0
		for _, v := range others {
			othersArea += ringArea(v.Outer)
		}
		othersUnion := numOf(pyx.Get(UnionArea(pyx.L{polygonToMap(cut)}, cutoutsToMaps(others)), "area"))
		overlap := area + othersArea - othersUnion
		if math.Abs(area-contribution) > 1e-6 || overlap > 1e-6 {
			c["applicationStatus"] = "boundary_or_overlap_requires_review"
			continue
		}
		selected, _ := strconv.ParseFloat(pyx.GetS(c, "quantity"), 64)
		if math.Abs(selected/area-1) > .1 || numOf(pyx.Get(result, "area"))+area-selected < 0 {
			c["applicationStatus"] = "scope_difference_requires_review"
			continue
		}
		if pyx.Get(result, "graphicArea") == nil {
			result["graphicArea"] = pyx.Get(metrics, "area")
		}
		if pyx.Get(result, "graphicCutoutArea") == nil {
			result["graphicCutoutArea"] = pyx.Get(metrics, "cutoutArea")
		}
		result["area"] = numOf(pyx.Get(result, "area")) + area - selected
		result["cutoutArea"] = numOf(pyx.Get(result, "cutoutArea")) + selected - area
		result["dimensionAdjustmentArea"] = numOf(pyx.Get(result, "area")) - numOf(pyx.Get(metrics, "area"))
		c["applicationStatus"] = "applied_to_cutout"
		report["applied"] = append(pyx.GetL(report, "applied"), pyx.M{"calculationId": pyx.Get(c, "id"),
			"target": "cutout_area", "pathIndex": index, "previousValue": area, "value": selected, "unit": "м²"})
	}
	return result
}

func cutoutsToMaps(cutouts []Polygon) pyx.L {
	out := pyx.L{}
	for _, c := range cutouts {
		out = append(out, polygonToMap(c))
	}
	return out
}

func indexOfInt(indices []int64, target int64) int {
	for i, v := range indices {
		if v == target {
			return i
		}
	}
	return -1
}

// ApplyToDraft — порт apply_to_draft(): только проверенная рабочая поверхность
// профиля на точную связанную черновую строку.
func ApplyToDraft(report pyx.M, rows []pyx.M) pyx.L {
	applications := pyx.L{}
	for _, mAny := range pyx.GetL(report, "measurements") {
		m := mAny.(pyx.M)
		if !pyx.GetB(m, "quantityUseAllowed") {
			continue
		}
		for _, row := range rows {
			if !containsStr(pyx.ToStrList(pyx.Get(m, "rowIds")), pyx.GetS(row, "id")) ||
				pyx.GetS(row, "unit") != pyx.GetS(m, "unit") || pyx.GetS(row, "status") == "confirmed" {
				continue
			}
			previous := pyx.Get(row, "programCalculatedQuantity")
			if gc := pyx.GetM(row, "geometryCalculation"); gc != nil && pyx.GetS(gc, "measurementId") == pyx.GetS(m, "id") {
				previous = pyx.Get(gc, "previousValue")
			}
			row["programCalculatedQuantity"] = pyx.Get(m, "quantity")
			row["quantity"] = nil
			row["status"] = "preliminary"
			row["geometryCalculation"] = pyx.M{"measurementId": pyx.Get(m, "id"),
				"quantity": pyx.Get(m, "quantity"), "previousValue": previous,
				"sourceRefs": pyx.DeepCopy(pyx.Get(m, "sourceRefs"))}
			applications = append(applications, pyx.M{"rowId": pyx.Get(row, "id"),
				"measurementId": pyx.Get(m, "id"), "previousValue": previous,
				"value": pyx.Get(m, "quantity"), "unit": pyx.Get(m, "unit")})
		}
	}
	report["draftApplications"] = applications
	report["quantitiesChanged"] = len(applications) > 0
	delete(report, "sha256")
	report["sha256"] = canonjson.MustSha256(report)
	return applications
}
