// Порт okn_autonomy.py: версионное расширение самостоятельной ВОР ОКН.
// Старые манифесты и оплаченные запросы неизменны.
package three

import (
	"regexp"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/assets"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/geometry"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// AutonomyBundle — порт _bundle (config/okn-autonomy-policy.json).
var AutonomyBundle = loadAutonomyBundle()

func loadAutonomyBundle() pyx.M {
	raw, err := assets.FS.ReadFile("config/okn-autonomy-policy.json")
	if err != nil {
		panic(rb("okn_autonomy_bundle_invalid"))
	}
	value, err := canonjson.ParseCanonical(raw)
	if err != nil {
		panic(rb("okn_autonomy_bundle_invalid"))
	}
	bundle, ok := value.(pyx.M)
	if !ok {
		panic(rb("okn_autonomy_bundle_invalid"))
	}
	rest := pyx.M{}
	for k, v := range bundle {
		if k != "bundleSha256" {
			rest[k] = v
		}
	}
	if canonjson.MustSha256(rest) != pyx.GetS(bundle, "bundleSha256") {
		panic(rb("okn_autonomy_bundle_invalid"))
	}
	return bundle
}

// AutonomyPolicy — порт POLICY.
var AutonomyPolicy = pyx.M{"version": pyx.Get(AutonomyBundle, "version"),
	"bundleSha256": pyx.Get(AutonomyBundle, "bundleSha256")}

// AutonomyInstructions — порт INSTRUCTIONS.
var AutonomyInstructions = "\nОбщая политика самостоятельной ВОР ОКН " + pyx.GetS(AutonomyBundle, "version") + "\n" +
	strings.Join(pyx.ToStrList(pyx.Get(AutonomyBundle, "rules")), "\n")

// AutonomyIssueClasses — порт ISSUE_CLASSES.
var AutonomyIssueClasses = []string{"parameter", "technology", "document_formality", "legal_status", "source_photo", "measurement", "other"}

var autonomyLegal = map[string]bool{"document_formality": true, "legal_status": true}

// AutonomyBases — порт BASES.
var AutonomyBases = []string{"per_application", "full_cycle", "per_unit", "geometry", "other_documented", "unknown"}

// AutonomyEnabled — порт enabled().
func AutonomyEnabled(manifest pyx.M) bool {
	value := pyx.Get(manifest, "oknAutonomyPolicy")
	if value == nil {
		return false
	}
	if canonjson.MustCanonical(value) != canonjson.MustCanonical(AutonomyPolicy) {
		panic(rb("okn_autonomy_policy_invalid"))
	}
	return true
}

// AutonomySchema — порт schema().
func AutonomySchema(base pyx.M, role string) pyx.M {
	result := pyx.DeepCopyM(base)
	defs := pyx.GetM(result, "$defs")
	if q := pyx.GetM(defs, "question"); q != nil {
		pyx.GetM(q, "properties")["issueClass"] = pyx.M{"type": "string", "enum": stringsToAnyIface(AutonomyIssueClasses)}
		q["required"] = append(pyx.GetL(q, "required"), "issueClass")
	}
	outputs := pyx.GetM(pyx.GetM(defs, role+"Response"), "properties")
	outputsObj := pyx.GetM(outputs, "outputs")
	if outputsObj == nil {
		return result
	}
	props := pyx.GetM(outputsObj, "properties")
	text := pyx.M{"type": "string", "minLength": int64(1)}
	ref := pyx.M{"$ref": "#/$defs/sourceRef"}
	objOf := func(keys []string, properties pyx.M) pyx.M {
		required := pyx.L{}
		for _, k := range keys {
			required = append(required, k)
		}
		return pyx.M{"type": "object", "properties": properties, "required": required, "additionalProperties": false}
	}
	arrOf := func(items pyx.M) pyx.M { return pyx.M{"type": "array", "items": items} }
	if role == "reader" {
		integer := pyx.M{"type": "integer", "minimum": int64(0)}
		anchor := objOf([]string{"literal", "unit", "axis", "baselinePath", "guidePaths"}, pyx.M{
			"literal":      text,
			"unit":         pyx.M{"type": "string", "enum": pyx.L{"mm", "мм", "cm", "см", "m", "м"}},
			"axis":         pyx.M{"type": "string", "enum": pyx.L{"x", "y"}},
			"baselinePath": integer,
			"guidePaths":   pyx.M{"type": "array", "items": integer, "minItems": int64(2), "maxItems": int64(2)},
		})
		plan := objOf([]string{"id", "name", "fileId", "page", "entityId", "surfaceId", "operationKeys",
			"measureKind", "pathIndices", "cutoutPathIndices", "calibration", "reason", "limitation"}, pyx.M{
			"id": text, "name": text, "fileId": text,
			"page":     pyx.M{"type": "integer", "minimum": int64(1)},
			"entityId": text, "surfaceId": text,
			"operationKeys":     arrOf(text),
			"measureKind":       pyx.M{"type": "string", "enum": pyx.L{"horizontal_projection", "linear"}},
			"pathIndices":       arrOf(integer),
			"cutoutPathIndices": arrOf(integer),
			"calibration": objOf([]string{"scaleCaption", "scaleDenominator", "anchors"}, pyx.M{
				"scaleCaption": text, "scaleDenominator": pyx.M{"type": "integer", "minimum": int64(1)},
				"anchors": arrOf(anchor)}),
			"reason": text, "limitation": text,
		})
		props["measurementPlans"] = arrOf(plan)
		outputsObj["required"] = append(pyx.GetL(outputsObj, "required"), "measurementPlans")
	}
	if role == "composer" {
		if rp := pyx.GetM(defs, "referencePlan"); rp != nil {
			pyx.GetM(pyx.GetM(rp, "properties"), "topic")["enum"] = pyx.L{"method", "norm", "technical_parameter", "requirement"}
		}
	}
	if role == "reviewer" {
		parameter := objOf([]string{"entityId", "field", "value", "unit"}, pyx.M{
			"entityId": text, "field": text, "value": text, "unit": text})
		check := objOf([]string{"questionId", "verdict", "objectId", "applicationBasis", "parameters",
			"sourceRefs", "findingIds", "technologyEntityId", "reason"}, pyx.M{
			"questionId":       text,
			"verdict":          pyx.M{"type": "string", "enum": pyx.L{"resolved", "needs_review"}},
			"objectId":         text,
			"applicationBasis": pyx.M{"type": "string", "enum": stringsToAnyIface(AutonomyBases)},
			"parameters":       arrOf(parameter), "sourceRefs": arrOf(ref), "findingIds": arrOf(text),
			"technologyEntityId": pyx.M{"type": pyx.L{"string", "null"}},
			"reason":             text,
		})
		geometry := objOf([]string{"measurementId", "verdict", "sourceRefs", "reason"}, pyx.M{
			"measurementId": text,
			"verdict":       pyx.M{"type": "string", "enum": pyx.L{"pass", "needs_review"}},
			"sourceRefs":    arrOf(ref), "reason": text,
		})
		props["questionChecks"] = arrOf(check)
		props["measurementChecks"] = arrOf(geometry)
		outputsObj["required"] = append(pyx.GetL(outputsObj, "required"), "questionChecks", "measurementChecks")
	}
	return result
}

// ValidateAutonomy — порт validate().
func ValidateAutonomy(role string, reply pyx.M, context pyx.M) {
	out := pyx.GetM(reply, "outputs")
	for _, qAny := range pyx.GetL(out, "unknowns") {
		q := qAny.(pyx.M)
		if autonomyLegal[pyx.GetS(q, "issueClass")] &&
			((pyx.GetS(q, "effect") != "information" && pyx.GetS(q, "effect") != "release") || len(pyx.GetL(q, "parameterBindings")) > 0) {
			panic(ce("autonomy_legal_numeric_scope", ""))
		}
		if pyx.GetS(q, "issueClass") == "source_photo" && pyx.GetS(q, "effect") != "information" && pyx.GetS(q, "effect") != "quantity" {
			panic(ce("autonomy_photo_effect", ""))
		}
	}
	if role == "reader" {
		if len(pyx.GetL(out, "measurementPlans")) > 100 {
			panic(ce("autonomy_measurement_plan_limit", ""))
		}
		evidence := map[pyx.RefKey]pyx.M{}
		for _, p := range pyx.GetL(context, "geometryEvidence") {
			pm, _ := p.(pyx.M)
			if pm != nil {
				evidence[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pm
			}
		}
		ids := map[string]bool{}
		workScopes := map[string]bool{}
		for _, e := range pyx.GetL(out, "entities") {
			em, _ := e.(pyx.M)
			if em != nil && pyx.GetS(em, "kind") == "work_scope" {
				workScopes[pyx.GetS(em, "id")] = true
			}
		}
		for _, pAny := range pyx.GetL(out, "measurementPlans") {
			p := pAny.(pyx.M)
			page := evidence[pyx.RefKey{FileID: pyx.GetS(p, "fileId"), Page: pyx.Num(pyx.Get(p, "page"))}]
			anchors := pyx.GetL(pyx.GetM(p, "calibration"), "anchors")
			if ids[pyx.GetS(p, "id")] || page == nil || len(pyx.GetL(p, "pathIndices")) == 0 ||
				len(anchors) < 2 || len(anchors) > 20 || len(pyx.GetL(p, "pathIndices")) > 60 ||
				len(pyx.GetL(p, "cutoutPathIndices")) > 60 {
				panic(ce("autonomy_measurement_plan_scope", ""))
			}
			ids[pyx.GetS(p, "id")] = true
			if !workScopes[pyx.GetS(p, "entityId")] {
				panic(ce("autonomy_measurement_entity", ""))
			}
			indices := map[int64]bool{}
			for _, i := range pyx.GetL(page, "pathIndices") {
				indices[pyx.Num(i)] = true
			}
			paths := append(append(pyx.L{}, pyx.GetL(p, "pathIndices")...), pyx.GetL(p, "cutoutPathIndices")...)
			for _, a := range anchors {
				am := a.(pyx.M)
				paths = append(paths, pyx.Get(am, "baselinePath"))
				paths = append(paths, pyx.GetL(am, "guidePaths")...)
			}
			for _, i := range paths {
				if !indices[pyx.Num(i)] {
					panic(ce("autonomy_measurement_path", ""))
				}
			}
		}
	}
	if role == "reviewer" {
		if len(pyx.GetL(out, "questionChecks")) > 2000 || len(pyx.GetL(out, "measurementChecks")) > 100 {
			panic(ce("autonomy_review_limit", ""))
		}
		originals := map[pyx.RefKey]bool{}
		for _, r := range pyx.GetL(context, "originalPages") {
			if rm, ok := r.(pyx.M); ok {
				originals[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
			}
		}
		questions := map[string]bool{}
		for _, q := range pyx.GetL(context, "questionsForResolution") {
			questions[pyx.GetS(q.(pyx.M), "id")] = true
		}
		measurements := map[string]bool{}
		for _, m := range pyx.GetL(context, "autonomousMeasurements") {
			measurements[pyx.GetS(m.(pyx.M), "id")] = true
		}
		for _, spec := range [][3]any{{"questionChecks", "questionId", questions}, {"measurementChecks", "measurementId", measurements}} {
			key, field, allowed := spec[0].(string), spec[1].(string), spec[2].(map[string]bool)
			ids := []string{}
			for _, c := range pyx.GetL(out, key) {
				ids = append(ids, pyx.GetS(c.(pyx.M), field))
			}
			seen := map[string]bool{}
			for _, id := range ids {
				if seen[id] || !allowed[id] {
					panic(ce("autonomy_review_identity", ""))
				}
				seen[id] = true
			}
			for _, cAny := range pyx.GetL(out, key) {
				c := cAny.(pyx.M)
				refs := pyx.GetL(c, "sourceRefs")
				if len(refs) == 0 {
					panic(ce("autonomy_review_original_missing", ""))
				}
				for _, r := range refs {
					rm, _ := r.(pyx.M)
					if rm == nil || !originals[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
						panic(ce("autonomy_review_original_missing", ""))
					}
				}
			}
		}
	}
}

var autonomyObjectIDRe = regexp.MustCompile(`(?:^|[;\s])objectId\s*=\s*([^;\s,]+)`)

// autonomyObjectID — порт dimension_inventory._object_id.
func autonomyObjectID(entity pyx.M, knownIDs map[string]bool) string {
	if value, ok := entity["objectId"].(string); ok && knownIDs[value] {
		return value
	}
	if match := autonomyObjectIDRe.FindStringSubmatch(pyx.GetS(entity, "note")); match != nil {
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

// ResolutionReview — порт resolution_review().
func ResolutionReview(questions []pyx.M, entities []pyx.M, reviews []pyx.M, coverage pyx.L, geometry pyx.M) pyx.M {
	covered := map[pyx.RefKey]bool{}
	for _, r := range coverage {
		if rm, ok := r.(pyx.M); ok && pyx.GetS(rm, "status") == "read" {
			covered[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	byID := map[string]pyx.M{}
	knownIDs := map[string]bool{}
	for _, e := range entities {
		byID[pyx.GetS(e, "id")] = e
		knownIDs[pyx.GetS(e, "id")] = true
	}
	resolutions := pyx.L{}
	checks := pyx.L{}
	findings := map[string]string{}
	for _, review := range reviews {
		for _, c := range pyx.GetL(review, "questionChecks") {
			checks = append(checks, pyx.DeepCopy(c))
		}
		for _, c := range pyx.GetL(review, "findingChecks") {
			cm, _ := c.(pyx.M)
			if cm != nil {
				findings[pyx.GetS(cm, "findingId")] = pyx.GetS(cm, "status")
			}
		}
	}
	refsCovered := func(refs pyx.L) bool {
		for _, r := range refs {
			rm, _ := r.(pyx.M)
			if rm == nil || !covered[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
				return false
			}
		}
		return true
	}
	for _, q := range questions {
		technicalRelease := pyx.GetS(q, "issueClass") == "technology" && pyx.GetS(q, "effect") == "release"
		if (pyx.GetS(q, "effect") == "release" || pyx.GetS(q, "effect") == "information") && !technicalRelease {
			continue
		}
		if autonomyLegal[pyx.GetS(q, "issueClass")] {
			continue
		}
		cause := pyx.GetS(q, "cause")
		if cause != "missing_parameter" && cause != "source_conflict" && cause != "scope_choice" {
			continue
		}
		selected := []pyx.M{}
		for _, c := range checks {
			if pyx.GetS(c.(pyx.M), "questionId") == pyx.GetS(q, "id") {
				selected = append(selected, c.(pyx.M))
			}
		}
		if len(selected) == 0 {
			continue
		}
		allResolved := true
		shas := map[string]bool{}
		for _, c := range selected {
			if pyx.GetS(c, "verdict") != "resolved" {
				allResolved = false
			}
			shas[Digest(c)] = true
		}
		if !allResolved || len(shas) != 1 {
			continue
		}
		c := selected[0]
		if strings.TrimSpace(pyx.GetS(c, "reason")) == "" || pyx.GetS(c, "objectId") != pyx.GetS(q, "objectId") ||
			pyx.GetS(c, "applicationBasis") == "unknown" || len(pyx.GetL(c, "sourceRefs")) == 0 {
			continue
		}
		if !refsCovered(pyx.GetL(c, "sourceRefs")) {
			continue
		}
		findingsOK := true
		for _, i := range pyx.GetL(c, "findingIds") {
			if findings[pyx.Str(i)] != "suitable" {
				findingsOK = false
			}
		}
		if !findingsOK {
			continue
		}
		if pyx.GetS(q, "effect") == "consumption" && pyx.GetS(c, "applicationBasis") == "geometry" {
			continue
		}
		if technicalRelease {
			technology := byID[pyx.GetS(c, "technologyEntityId")]
			if len(pyx.GetL(c, "parameters")) > 0 || pyx.GetS(c, "applicationBasis") != "other_documented" ||
				technology == nil || pyx.GetS(technology, "kind") != "technology" ||
				autonomyObjectID(technology, knownIDs) != pyx.GetS(q, "objectId") ||
				len(pyx.GetL(technology, "sourceRefs")) == 0 || !refsCovered(pyx.GetL(technology, "sourceRefs")) {
				continue
			}
			overlap := false
			for _, r := range pyx.GetL(technology, "sourceRefs") {
				rm, _ := r.(pyx.M)
				if rm == nil {
					continue
				}
				key := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
				for _, cr := range pyx.GetL(c, "sourceRefs") {
					crm, _ := cr.(pyx.M)
					if crm != nil && (pyx.RefKey{FileID: pyx.GetS(crm, "fileId"), Page: pyx.Num(pyx.Get(crm, "page"))} == key) {
						overlap = true
					}
				}
			}
			if !overlap {
				continue
			}
			resolutions = append(resolutions, pyx.M{"questionId": pyx.Get(q, "id"), "status": "found_in_project",
				"reason":     "Проектное назначение технологии и условия применения проверены по источникам независимым проверяющим; согласование или разрешение этим не подтверждается. " + pyx.GetS(c, "reason"),
				"sourceRefs": pyx.DeepCopy(pyx.Get(c, "sourceRefs")), "recordIds": pyx.L{pyx.Get(technology, "id")}})
			continue
		}
		required := map[[2]string]bool{}
		for _, b := range pyx.GetL(q, "parameterBindings") {
			bm, _ := b.(pyx.M)
			if bm != nil {
				required[[2]string{pyx.GetS(bm, "entityId"), pyx.GetS(bm, "field")}] = true
			}
		}
		parameters := map[[2]string]pyx.M{}
		for _, p := range pyx.GetL(c, "parameters") {
			pm, _ := p.(pyx.M)
			if pm != nil {
				parameters[[2]string{pyx.GetS(pm, "entityId"), pyx.GetS(pm, "field")}] = pm
			}
		}
		if len(required) == 0 || len(parameters) != len(required) {
			continue
		}
		for k := range required {
			if parameters[k] == nil {
				continue
			}
		}
		matched := true
		for k := range required {
			if _, ok := parameters[k]; !ok {
				matched = false
			}
		}
		if !matched {
			continue
		}
		valid := true
		for pair, p := range parameters {
			e := byID[pair[0]]
			if e == nil {
				valid = false
				break
			}
			values := pyx.GetM(e, "values")
			if values == nil {
				values = pyx.M{}
				for _, v := range pyx.GetL(e, "values") {
					vm, _ := v.(pyx.M)
					if vm != nil {
						values[pyx.GetS(vm, "field")] = pyx.Get(vm, "value")
					}
				}
			}
			role := pyx.GetS(pyx.GetM(e, "valueRoles"), pair[1])
			if role == "" {
				role = "source_value"
			}
			kind := pyx.GetS(e, "kind")
			if (role != "measured" && role != "design_selected" && role != "source_value") ||
				kind == "project_quantity" || kind == "control_estimate" || kind == "quotation" || kind == "metadata" || kind == "document" ||
				pyx.Get(values, pair[1]) == nil || pyx.Str(pyx.Get(values, pair[1])) != pyx.GetS(p, "value") ||
				strings.TrimSpace(pyx.GetS(p, "unit")) == "" || pyx.GetS(p, "unit") != pyx.GetS(e, "unit") {
				valid = false
				break
			}
			if len(pyx.GetL(e, "sourceRefs")) == 0 || !refsCovered(pyx.GetL(e, "sourceRefs")) {
				valid = false
				break
			}
			overlap := false
			for _, r := range pyx.GetL(e, "sourceRefs") {
				rm, _ := r.(pyx.M)
				if rm == nil {
					continue
				}
				key := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
				for _, cr := range pyx.GetL(c, "sourceRefs") {
					crm, _ := cr.(pyx.M)
					if crm != nil && (pyx.RefKey{FileID: pyx.GetS(crm, "fileId"), Page: pyx.Num(pyx.Get(crm, "page"))} == key) {
						overlap = true
					}
				}
			}
			if !overlap {
				valid = false
				break
			}
		}
		if valid {
			recordIDs := pyx.L{}
			for _, p := range pyx.GetL(c, "parameters") {
				pm := p.(pyx.M)
				recordIDs = append(recordIDs, pyx.GetS(pm, "entityId")+":"+pyx.GetS(pm, "field"))
			}
			resolutions = append(resolutions, pyx.M{"questionId": pyx.Get(q, "id"), "status": "found_in_project",
				"reason":     "Значение, единица, объект и условия применения проверены по источникам независимым проверяющим. " + pyx.GetS(c, "reason"),
				"sourceRefs": pyx.DeepCopy(pyx.Get(c, "sourceRefs")), "recordIds": recordIDs})
		}
	}
	coveredGeometry := pyx.L{}
	applications := map[string]string{}
	measurements := map[string]pyx.M{}
	for _, a := range pyx.GetL(geometry, "applications") {
		am, _ := a.(pyx.M)
		if am != nil {
			applications[pyx.GetS(am, "rowId")] = pyx.GetS(am, "measurementId")
		}
	}
	for _, m := range pyx.GetL(geometry, "measurements") {
		mm, _ := m.(pyx.M)
		if mm != nil {
			measurements[pyx.GetS(mm, "id")] = mm
		}
	}
	for _, q := range questions {
		if pyx.GetS(q, "effect") != "quantity" ||
			(pyx.GetS(q, "cause") != "missing_parameter" && pyx.GetS(q, "cause") != "measurement_not_performed") ||
			len(pyx.GetL(q, "rowIds")) == 0 {
			continue
		}
		all := true
		for _, r := range pyx.GetL(q, "rowIds") {
			mid, ok := applications[pyx.Str(r)]
			if !ok || measurements[mid] == nil || pyx.GetS(measurements[mid], "objectId") != pyx.GetS(q, "objectId") {
				all = false
			}
		}
		if all {
			coveredGeometry = append(coveredGeometry, pyx.Get(q, "id"))
		}
	}
	legal := pyx.L{}
	for _, q := range questions {
		if autonomyLegal[pyx.GetS(q, "issueClass")] {
			legal = append(legal, pyx.Get(q, "id"))
		}
	}
	return pyx.M{"policy": AutonomyPolicy, "checks": checks, "resolutions": resolutions,
		"geometryQuestionIds": coveredGeometry, "legalQuestionIds": legal}
}

// GeometryEvidence — порт geometry_evidence(): ограниченный векторный индекс.
func GeometryEvidence(page pyx.M) pyx.M {
	pathsMap := pyx.GetM(page, "paths")
	selected := []pyx.M{}
	for _, p := range pathsMap {
		if pm, ok := p.(pyx.M); ok {
			selected = append(selected, pm)
		}
	}
	sortSliceStable(selected, func(i, j int) bool {
		pi, pj := 1, 1
		if pyx.Get(selected[i], "polygon") != nil {
			pi = 0
		}
		if pyx.Get(selected[j], "polygon") != nil {
			pj = 0
		}
		if pi != pj {
			return pi < pj
		}
		return pyx.Num(pyx.Get(selected[i], "pathIndex")) < pyx.Num(pyx.Get(selected[j], "pathIndex"))
	})
	if len(selected) > 1200 {
		selected = selected[:1200]
	}
	paths := pyx.L{}
	for _, p := range selected {
		if len(pyx.GetL(p, "segments")) <= 80 {
			paths = append(paths, p)
		}
	}
	pathIndices := pyx.L{}
	for _, p := range paths {
		pathIndices = append(pathIndices, pyx.Get(p.(pyx.M), "pathIndex"))
	}
	words := pyx.GetL(page, "words")
	keptWords := words
	if len(keptWords) > 1800 {
		keptWords = keptWords[:1800]
	}
	omittedWords := len(words) - 1800
	if omittedWords < 0 {
		omittedWords = 0
	}
	return pyx.M{"fileId": pyx.Get(page, "fileId"), "page": pyx.Get(page, "page"),
		"pagePdfSha256": pyx.Get(page, "pagePdfSha256"), "widthPt": pyx.Get(page, "widthPt"),
		"heightPt": pyx.Get(page, "heightPt"), "rotation": pyx.Get(page, "rotation"),
		"paths": paths, "pathIndices": pathIndices, "words": keptWords,
		"omittedPaths": int64(len(pathsMap) - len(paths)), "omittedWords": int64(omittedWords)}
}

func sortSliceStable(items []pyx.M, less func(i, j int) bool) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && less(j, j-1); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// ApplyMeasurements — порт apply_measurements().
func ApplyMeasurements(result pyx.M, candidates pyx.M, reviews []pyx.M) {
	checks := pyx.L{}
	for _, r := range reviews {
		for _, c := range pyx.GetL(r, "measurementChecks") {
			checks = append(checks, pyx.DeepCopy(c))
		}
	}
	value := pyx.M{"policy": AutonomyPolicy, "measurements": pyx.DeepCopy(pyx.Get(candidates, "measurements")),
		"failures": pyx.DeepCopy(pyx.Get(candidates, "failures")), "evidence": pyx.DeepCopy(pyx.Get(candidates, "evidence")),
		"checks": checks, "applications": pyx.L{}}
	if value["measurements"] == nil {
		value["measurements"] = pyx.L{}
	}
	if value["failures"] == nil {
		value["failures"] = pyx.L{}
	}
	if value["evidence"] == nil {
		value["evidence"] = pyx.L{}
	}
	eligible := map[string][]string{}
	for _, mAny := range pyx.GetL(value, "measurements") {
		m := mAny.(pyx.M)
		verified := []pyx.M{}
		for _, c := range checks {
			if pyx.GetS(c.(pyx.M), "measurementId") == pyx.GetS(m, "id") {
				verified = append(verified, c.(pyx.M))
			}
		}
		allPass := len(verified) > 0
		for _, c := range verified {
			if pyx.GetS(c, "verdict") != "pass" {
				allPass = false
			}
		}
		if allPass {
			for _, rid := range pyx.GetL(m, "rowIds") {
				eligible[pyx.Str(rid)] = append(eligible[pyx.Str(rid)], pyx.GetS(m, "id"))
			}
		}
	}
	for _, mAny := range pyx.GetL(value, "measurements") {
		m := mAny.(pyx.M)
		selected := []pyx.M{}
		for _, c := range checks {
			if pyx.GetS(c.(pyx.M), "measurementId") == pyx.GetS(m, "id") {
				selected = append(selected, c.(pyx.M))
			}
		}
		mRefs := pyx.GetL(m, "sourceRefs")
		checked := len(selected) > 0
		for _, c := range selected {
			if pyx.GetS(c, "verdict") != "pass" || strings.TrimSpace(pyx.GetS(c, "reason")) == "" {
				checked = false
			}
			hit := false
			for _, r := range pyx.GetL(c, "sourceRefs") {
				rm, _ := r.(pyx.M)
				if rm == nil || len(mRefs) == 0 {
					continue
				}
				m0, _ := mRefs[0].(pyx.M)
				if m0 != nil && pyx.GetS(rm, "fileId") == pyx.GetS(m0, "fileId") &&
					pyx.Num(pyx.Get(rm, "page")) == pyx.Num(pyx.Get(m0, "page")) {
					hit = true
				}
			}
			if !hit {
				checked = false
			}
		}
		for _, rowAny := range pyx.GetL(result, "rows") {
			row := rowAny.(pyx.M)
			if !checked || len(eligible[pyx.GetS(row, "id")]) != 1 ||
				!containsStrL(pyx.ToStrList(pyx.Get(m, "rowIds")), pyx.GetS(row, "id")) ||
				pyx.GetS(row, "kind") != "work" || vor.Unit(pyx.Get(row, "unit")) != vor.Unit(pyx.Get(m, "unit")) ||
				pyx.Get(row, "quantity") != nil || pyx.Get(row, "programCalculatedQuantity") != nil ||
				pyx.GetS(pyx.GetM(row, "draftCalculation"), "status") == "assumed" {
				continue
			}
			row["quantity"] = nil
			row["programCalculatedQuantity"] = pyx.Get(m, "quantity")
			row["status"] = "preliminary"
			row["autonomousMeasurementId"] = pyx.Get(m, "id")
			value["applications"] = append(pyx.GetL(value, "applications"), pyx.M{"rowId": pyx.Get(row, "id"),
				"measurementId": pyx.Get(m, "id"), "quantity": pyx.Get(m, "quantity"), "unit": pyx.Get(row, "unit")})
		}
	}
	result["autonomousGeometry"] = value
}

// AutonomousMeasurements — порт measure() из okn_autonomy: обмер предложенных
// контуров. Без кэшированного векторного свидетельства страницы требуется
// извлечение векторов (fitz get_drawings) — честный per-plan failure.
func AutonomousMeasurements(e *RoleExecutor, state pyx.M, rows []pyx.M) pyx.M {
	measurements := pyx.L{}
	failures := pyx.L{}
	evidence := map[pyx.RefKey]pyx.M{}
	for _, planAny := range pyx.GetL(state, "measurementPlans") {
		plan, ok := planAny.(pyx.M)
		if !ok {
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					code := "geometry_measurement_failed"
					if ge, ok := r.(*geometry.Error); ok {
						code = ge.Code
					} else if rbErr, ok := r.(*contracts.RuleBlock); ok {
						code = rbErr.Code
					}
					failures = append(failures, pyx.M{"measurementId": pyx.Get(plan, "id"),
						"fileId": pyx.Get(plan, "fileId"), "page": pyx.Get(plan, "page"), "code": code})
				}
			}()
			key := pyx.RefKey{FileID: pyx.GetS(plan, "fileId"), Page: pyx.Num(pyx.Get(plan, "page"))}
			native := e.AutonomyVectorEvidence[key]
			var page pyx.M
			if native != nil {
				page = pyx.DeepCopyM(native)
				paths := pyx.M{}
				for _, p := range pyx.GetL(native, "paths") {
					pm, _ := p.(pyx.M)
					if pm != nil {
						paths[pyx.Str(pyx.Get(pm, "pathIndex"))] = pyx.DeepCopy(pm)
					}
				}
				page["paths"] = paths
			} else {
				ref := e.Pages[key]
				if ref == nil {
					panic(rb("three_agent_original_page_unknown"))
				}
				processing.Guard(e.Job)
				raw, err := e.Queue.PreparedBlob(e.Job, pyx.GetS(e.Prepared, "inputSha256"), pyx.GetS(ref, "id"))
				if err != nil {
					panic(err)
				}
				page, err = geometry.VectorPage(raw, ref)
				if err != nil {
					panic(err)
				}
			}
			spec := pyx.DeepCopyM(plan)
			spec["entitySuffix"] = pyx.Get(plan, "entityId")
			spec["region"] = pyx.Get(plan, "reason")
			spec["pending"] = pyx.L{}
			spec["workSurfaceVerified"] = false
			measurement := geometry.MeasureScope(page, spec, toMList(pyx.GetL(state, "entities")), rows)
			measurement["scopeSelection"] = "autonomous_vector_proposal"
			measurement["plan"] = pyx.DeepCopy(plan)
			delete(measurement, "sha256")
			measurement["sha256"] = Digest(measurement)
			if native == nil {
				native = GeometryEvidence(page)
			}
			native = geometry.Wire(native).(pyx.M)
			evidence[key] = native
			measurement["sourceEvidenceSha256"] = Digest(native)
			delete(measurement, "sha256")
			measurement["sha256"] = Digest(measurement)
			measurements = append(measurements, measurement)
		}()
	}
	evidenceList := pyx.L{}
	for _, k := range sortedRefKeys(evidence) {
		evidenceList = append(evidenceList, evidence[k])
	}
	return pyx.M{"measurements": measurements, "failures": failures, "evidence": evidenceList}
}

func sortedRefKeys(m map[pyx.RefKey]pyx.M) []pyx.RefKey {
	keys := []pyx.RefKey{}
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && (keys[j].FileID < keys[j-1].FileID ||
			(keys[j].FileID == keys[j-1].FileID && keys[j].Page < keys[j-1].Page)); j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
