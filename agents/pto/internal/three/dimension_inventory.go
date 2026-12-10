// Порт dimension_inventory.py: локальная проверка покрытия подписей чертежа и
// явных связей между видами. Без provider I/O. Аудит-наложение, никогда не
// замена ответа модели и не обмер.
package three

import (
	"regexp"
	"sort"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/shopspring/decimal"
)

// DimensionInventoryVersion — порт VERSION.
const DimensionInventoryVersion = "INZH-DIMENSION-INVENTORY-2026.10-31.1"

// LabelControlVersion — порт LABEL_CONTROL_VERSION.
const LabelControlVersion = "INZH-DRAWING-LABEL-CONTROL-2026.10-31.1"

const dimensionMaxItems = 600

var dimensionDecimal = `[+\-−]?\d+(?:[.,]\d+)?`

// RE2 не поддерживает lookaround — границы заданы явными группами.
var compoundRe = regexp.MustCompile(`(^|[^\w.,])(` + dimensionDecimal + `(?:\s*[×xхХX]\s*` + dimensionDecimal + `){1,3})\s*(мм|см|mm|cm|м|m)?($|[^\w])`)
var scaleRe = regexp.MustCompile(`(?i)(?:масштаб|\bм)\s*1\s*:\s*\d+`)
var plainRe = regexp.MustCompile(`^(?:[hH]\s*=\s*)?(` + dimensionDecimal + `)$`)
var frameRe = regexp.MustCompile(`(?i)^(?:разраб\.?|гип\b|гап\b|изм\.|стадия\b)`)
var specRe = regexp.MustCompile(`кирпич|труб[аы]|сетка|доск[ауи]|плитк|поликарбонат|гост`)
var cyrillicWordRe = regexp.MustCompile(`[а-я]{5,}`)
var letterRe = regexp.MustCompile(`[а-яА-Яa-zA-Z]{3}`)

// dimensionNormal — порт normal().
func dimensionNormal(text string) string {
	text = strings.ToLower(strings.ReplaceAll(text, "ё", "е"))
	return strings.Join(strings.Fields(text), " ")
}

// dimensionDecimalValue — порт decimal().
func dimensionDecimalValue(text string) any {
	s := strings.ReplaceAll(strings.ReplaceAll(text, "−", "-"), ",", ".")
	d, err := decimal.NewFromString(s)
	if err != nil {
		return nil
	}
	if d.IsZero() {
		return "0"
	}
	out := d.String()
	// Decimal.normalize(): хвостовые нули после точки.
	if strings.Contains(out, ".") {
		out = strings.TrimRight(out, "0")
		out = strings.TrimSuffix(out, ".")
	}
	return out
}

// dimensionValues — порт _values().
func dimensionValues(entity pyx.M) map[string]any {
	out := map[string]any{}
	if l, ok := pyx.Get(entity, "values").([]any); ok {
		for _, v := range l {
			vm, _ := v.(pyx.M)
			if vm != nil {
				out[pyx.GetS(vm, "field")] = pyx.Get(vm, "value")
			}
		}
	} else if m, ok := pyx.Get(entity, "values").(pyx.M); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// dimensionAnchors — порт _anchors().
func dimensionAnchors(entity pyx.M) map[string]pyx.L {
	out := map[string]pyx.L{}
	if l, ok := pyx.Get(entity, "values").([]any); ok {
		for _, v := range l {
			vm, _ := v.(pyx.M)
			if vm != nil {
				anchors, _ := pyx.Get(vm, "sourceTokens").(pyx.L)
				out[pyx.GetS(vm, "field")] = anchors
			}
		}
		return out
	}
	if m, ok := pyx.Get(entity, "sourceTokens").(pyx.M); ok {
		for k, v := range m {
			anchors, _ := v.(pyx.L)
			out[k] = anchors
		}
	}
	return out
}

// nearbyLabel — порт _nearby_label().
func nearbyLabel(line pyx.M, lines pyx.L) string {
	box := pyx.GetL(line, "bboxPt")
	height := numF2(box[3]) - numF2(box[1])
	if height < 1 {
		height = 1
	}
	type candidate struct {
		gap  float64
		text string
	}
	candidates := []candidate{}
	for _, otherAny := range lines {
		other, _ := otherAny.(pyx.M)
		if other == nil || canonjson.MustCanonical(other) == canonjson.MustCanonical(line) ||
			!letterRe.MatchString(pyx.GetS(other, "text")) {
			continue
		}
		b := pyx.GetL(other, "bboxPt")
		gap := numF2(box[1]) - numF2(b[3])
		if -height*.3 <= gap && gap <= height*2 && absF(numF2(b[0])-numF2(box[0])) <= maxF(50, numF2(box[2])-numF2(box[0])) {
			candidates = append(candidates, candidate{absF(gap), pyx.GetS(other, "text")})
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.gap < best.gap {
			best = c
		}
	}
	return best.text
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}

// questionCandidates — порт _question_candidates().
func questionCandidates(candidate pyx.M, fileID string, page int64, questions []pyx.M) pyx.M {
	words := func(text string) map[string]bool {
		out := map[string]bool{}
		for _, w := range cyrillicWordRe.FindAllString(dimensionNormal(text), -1) {
			out[w[:minInt(5, len(w))]] = true
		}
		return out
	}
	label := words(pyx.GetS(candidate, "nearbyLabel") + " " + pyx.GetS(candidate, "text"))
	matched := []pyx.M{}
	for _, q := range questions {
		if pyx.GetS(q, "objectId") == "" {
			continue
		}
		pageHit := false
		for _, r := range pyx.GetL(q, "checkedSourceRefs") {
			rm, _ := r.(pyx.M)
			if rm != nil && pyx.GetS(rm, "fileId") == fileID && pyx.Num(pyx.Get(rm, "page")) == page {
				pageHit = true
			}
		}
		if !pageHit {
			continue
		}
		shared := 0
		for w := range words(pyx.GetS(q, "missingItem")) {
			if label[w] {
				shared++
			}
		}
		if shared >= 2 {
			matched = append(matched, q)
		}
	}
	questionIDs := map[string]bool{}
	objectIDs := map[string]bool{}
	for _, q := range matched {
		questionIDs[pyx.GetS(q, "id")] = true
		objectIDs[pyx.GetS(q, "objectId")] = true
	}
	status := "unassigned"
	if len(matched) > 0 {
		status = "candidate_only"
	}
	return pyx.M{"relatedQuestionIds": sortedStrings(mapKeys(questionIDs)),
		"suggestedObjectIds": sortedStrings(mapKeys(objectIDs)), "relationshipStatus": status}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// annotations — порт _annotations().
func annotations(page pyx.M) (pyx.L, string) {
	lines := pyx.GetL(page, "nativeLines")
	ocrLines := pyx.GetL(page, "ocrLines")
	texts := []string{}
	for _, l := range append(append(pyx.L{}, lines...), ocrLines...) {
		texts = append(texts, pyx.GetS(l.(pyx.M), "text"))
	}
	if !scaleRe.MatchString(strings.Join(texts, "\n")) {
		return pyx.L{}, "not_identified_as_drawing"
	}
	frame := []float64{}
	for _, l := range lines {
		lm := l.(pyx.M)
		if frameRe.MatchString(pyx.GetS(lm, "text")) && numF2(pyx.GetL(lm, "bboxPt")[1]) > numF2(pyx.Get(page, "heightPt"))*.5 {
			frame = append(frame, numF2(pyx.GetL(lm, "bboxPt")[1]))
		}
	}
	lower := numF2(pyx.Get(page, "heightPt")) * .93
	if len(frame) > 0 {
		lower = frame[0]
		for _, f := range frame {
			if f < lower {
				lower = f
			}
		}
	}
	found := pyx.L{}
	for _, origin := range [][2]any{{"native", lines}, {"ocr", ocrLines}} {
		source := origin[1].(pyx.L)
		for _, lineAny := range source {
			line := lineAny.(pyx.M)
			text := pyx.GetS(line, "text")
			bbox := pyx.GetL(line, "bboxPt")
			if numF2(bbox[1]) >= lower || scaleRe.MatchString(text) {
				continue
			}
			if numF2(bbox[0]) > numF2(pyx.Get(page, "widthPt"))*.85 &&
				numF2(bbox[1]) < numF2(pyx.Get(page, "heightPt"))*.08 && isDigits(strings.TrimSpace(text)) {
				continue
			}
			compound := compoundRe.FindAllStringSubmatchIndex(text, -1)
			if len(compound) > 0 {
				for _, match := range compound {
					literal := text[match[4]:match[5]]
					numbers := regexp.MustCompile(dimensionDecimal).FindAllString(literal, -1)
					values := pyx.L{}
					for _, n := range numbers {
						values = append(values, dimensionDecimalValue(n))
					}
					tokenIDs := pyx.L{}
					tokenMatches := prep.ReadingNumber.FindAllStringSubmatchIndex(text, -1)
					lineTokens := pyx.GetL(line, "tokens")
					for i, tm := range tokenMatches {
						if i >= len(lineTokens) {
							break
						}
						start, end := tm[4], tm[5]
						if match[4] <= start && end <= match[5] {
							tokenIDs = append(tokenIDs, pyx.Get(lineTokens[i].(pyx.M), "id"))
						}
					}
					kind := "dimension_pair"
					if specRe.MatchString(text) {
						kind = "section_or_material_size"
					}
					var unit any
					if match[6] >= 0 {
						unit = text[match[6]:match[7]]
					}
					found = append(found, pyx.M{"kind": kind, "literal": literal, "values": values,
						"unit": unit, "lineId": pyx.Get(line, "id"), "tokenIds": tokenIDs,
						"bboxPt": pyx.Get(line, "bboxPt"), "text": text,
						"nearbyLabel": nearbyLabel(line, source), "origin": origin[0],
						"confidence": pyx.Get(line, "confidence")})
				}
				continue
			}
			pure := plainRe.FindStringSubmatch(strings.TrimSpace(text))
			if pure != nil {
				literal := pure[1]
				hasSep := strings.ContainsAny(literal, ".,+-−")
				dv := dimensionDecimalValue(literal)
				if !hasSep && dv != nil {
					f, _ := decimal.NewFromString(pyx.Str(dv))
					if f.Abs().LessThan(decimal.NewFromInt(100)) {
						continue
					}
				}
				kind := "dimension_label"
				if regexp.MustCompile(`^(?:[hH]\s*=\s*)?[+\-−]`).MatchString(text) {
					kind = "level"
				}
				tokenIDs := pyx.L{}
				for _, t := range pyx.GetL(line, "tokens") {
					tokenIDs = append(tokenIDs, pyx.Get(t.(pyx.M), "id"))
				}
				found = append(found, pyx.M{"kind": kind, "literal": literal,
					"values": pyx.L{dimensionDecimalValue(literal)}, "unit": nil,
					"lineId": pyx.Get(line, "id"), "tokenIds": tokenIDs,
					"bboxPt": pyx.Get(line, "bboxPt"), "text": text,
					"nearbyLabel": nearbyLabel(line, source), "origin": origin[0],
					"confidence": pyx.Get(line, "confidence")})
				continue
			}
			for _, t := range pyx.GetL(line, "tokens") {
				tm, _ := t.(pyx.M)
				if tm == nil {
					continue
				}
				unit := pyx.GetS(tm, "unit")
				if !containsStrL([]string{"мм", "см", "mm", "cm", "м", "m", "м²", "м2", "m2", "м³", "м3", "m3", "м.п", "п.м"}, unit) {
					continue
				}
				found = append(found, pyx.M{"kind": "quantity_annotation", "literal": pyx.Get(tm, "literal"),
					"values": pyx.L{dimensionDecimalValue(pyx.GetS(tm, "literal"))}, "unit": unit,
					"lineId": pyx.Get(line, "id"), "tokenIds": pyx.L{pyx.Get(tm, "id")},
					"bboxPt": pyx.Get(tm, "bboxPt"), "text": text,
					"nearbyLabel": nearbyLabel(line, source), "origin": origin[0],
					"confidence": pyx.Get(line, "confidence")})
			}
		}
	}
	return found, "native_drawing_audited"
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// componentControl — порт _component_control().
func componentControl(candidate pyx.M, page pyx.M, tokenFields map[[3]string][]pyx.M) pyx.M {
	lineKey := "nativeLines"
	if pyx.GetS(candidate, "origin") == "ocr" {
		lineKey = "ocrLines"
	}
	var line pyx.M
	for _, l := range pyx.GetL(page, lineKey) {
		lm, _ := l.(pyx.M)
		if lm != nil && pyx.GetS(lm, "id") == pyx.GetS(candidate, "lineId") {
			line = lm
		}
	}
	text := pyx.GetS(line, "text")
	type legacyToken struct {
		start, end int
		token      pyx.M
	}
	legacy := []legacyToken{}
	tokenMatches := prep.ReadingNumber.FindAllStringSubmatchIndex(text, -1)
	lineTokens := pyx.GetL(line, "tokens")
	for i, tm := range tokenMatches {
		if i >= len(lineTokens) {
			break
		}
		legacy = append(legacy, legacyToken{tm[4], tm[5], lineTokens[i].(pyx.M)})
	}
	candidateTokenIDs := pyx.ToStrList(pyx.Get(candidate, "tokenIds"))
	var compound *struct{ start, end int }
	for _, m := range compoundRe.FindAllStringSubmatchIndex(text, -1) {
		if text[m[4]:m[5]] != pyx.GetS(candidate, "literal") {
			continue
		}
		ids := []string{}
		for _, lt := range legacy {
			if m[4] <= lt.start && lt.end <= m[5] {
				ids = append(ids, pyx.GetS(lt.token, "id"))
			}
		}
		if canonjson.MustCanonical(ids) == canonjson.MustCanonical(candidateTokenIDs) {
			compound = &struct{ start, end int }{m[4], m[5]}
		}
	}
	type span struct {
		start, end int
		literal    string
	}
	spans := []span{}
	if compound != nil {
		for _, m := range regexp.MustCompile(dimensionDecimal).FindAllStringIndex(text[compound.start:compound.end], -1) {
			spans = append(spans, span{compound.start + m[0], compound.start + m[1], text[compound.start+m[0] : compound.start+m[1]]})
		}
	} else {
		for _, lt := range legacy {
			if containsStrL(candidateTokenIDs, pyx.GetS(lt.token, "id")) {
				spans = append(spans, span{lt.start, lt.end, pyx.GetS(lt.token, "literal")})
			}
		}
	}
	components := pyx.L{}
	options := [][]string{}
	for index, sp := range spans {
		value := dimensionDecimalValue(sp.literal)
		tokenIDs := []string{}
		for _, lt := range legacy {
			if lt.start == sp.start && lt.end == sp.end {
				tokenIDs = append(tokenIDs, pyx.GetS(lt.token, "id"))
			}
		}
		bindings := []pyx.M{}
		seenBindings := map[[2]string]bool{}
		for _, token := range tokenIDs {
			for _, b := range tokenFields[[3]string{pyx.GetS(page, "fileId"), pyx.Str(pyx.Get(page, "page")), token}] {
				key := [2]string{pyx.GetS(b, "entityId"), pyx.GetS(b, "field")}
				if !seenBindings[key] {
					seenBindings[key] = true
					bindings = append(bindings, b)
				}
			}
		}
		exact := []pyx.M{}
		conflicts := []pyx.M{}
		for _, b := range bindings {
			if pyx.Str(dimensionDecimalValue(pyx.GetS(b, "value"))) == pyx.Str(value) {
				exact = append(exact, b)
			} else {
				conflicts = append(conflicts, b)
			}
		}
		status := "missing_from_reader"
		if len(conflicts) > 0 {
			status = "value_mismatch"
		}
		refKind := "native_label_span"
		if pyx.GetS(candidate, "origin") == "ocr" {
			refKind = "ocr_label_span"
		}
		components = append(components, pyx.M{"index": int64(index), "literal": sp.literal, "value": value,
			"unit": pyx.Get(candidate, "unit"), "lineId": pyx.Get(line, "id"),
			"characterSpan": pyx.L{int64(sp.start), int64(sp.end)}, "sourceTokenIds": stringsToAnyIface(tokenIDs),
			"status": status, "fieldBindings": mListToL(exact), "conflictingBindings": mListToL(conflicts),
			"quantityUseAllowed": false, "sourceReferenceKind": refKind})
		opts := []string{}
		for _, b := range exact {
			opts = append(opts, pyx.GetS(b, "entityId")+"\x00"+pyx.GetS(b, "field"))
		}
		options = append(options, opts)
	}
	// Двудольное сопоставление (augmenting paths).
	assigned := map[string]int{}
	var match func(index int, seen map[string]bool) bool
	match = func(index int, seen map[string]bool) bool {
		for _, key := range options[index] {
			if seen[key] {
				continue
			}
			seen[key] = true
			if _, ok := assigned[key]; !ok || match(assigned[key], seen) {
				assigned[key] = index
				return true
			}
		}
		return false
	}
	for index := range components {
		match(index, map[string]bool{})
	}
	allocated := map[int]bool{}
	for _, index := range assigned {
		allocated[index] = true
	}
	for index, cAny := range components {
		component := cAny.(pyx.M)
		component["id"] = "label-component:" + Digest(pyx.L{pyx.Get(page, "fileId"), pyx.Get(page, "page"),
			pyx.Get(page, "pagePdfSha256"), pyx.Get(candidate, "lineId"),
			pyx.Get(component, "characterSpan"), pyx.Get(component, "literal")})[:24]
		if len(pyx.GetL(component, "conflictingBindings")) == 0 && allocated[index] {
			component["status"] = "linked"
		} else if len(pyx.GetL(component, "conflictingBindings")) == 0 && len(options[index]) > 0 {
			component["status"] = "shared_field_requires_check"
		}
	}
	linked := 0
	hasConflicts := false
	for _, cAny := range components {
		c := cAny.(pyx.M)
		if pyx.GetS(c, "status") == "linked" {
			linked++
		}
		if len(pyx.GetL(c, "conflictingBindings")) > 0 {
			hasConflicts = true
		}
	}
	uncertain := pyx.GetS(candidate, "origin") == "ocr" &&
		(pyx.Get(candidate, "confidence") == nil || numF2(pyx.Get(candidate, "confidence")) < 80 || numF2(pyx.Get(candidate, "confidence")) > 100)
	status := "missing"
	switch {
	case uncertain:
		status = "ocr_requires_check"
	case hasConflicts:
		status = "conflict"
	case len(components) > 0 && linked == len(components):
		status = "covered"
	case linked > 0:
		status = "partial"
	}
	priority := map[string]int{"conflict": 0, "partial": 10, "missing": 20, "ocr_requires_check": 30, "covered": 40}[status]
	priority += map[string]int{"dimension_pair": 0, "dimension_label": 1, "level": 2,
		"quantity_annotation": 3, "section_or_material_size": 4}[pyx.GetS(candidate, "kind")]
	missing := []string{}
	for _, cAny := range components {
		c := cAny.(pyx.M)
		if pyx.GetS(c, "status") != "linked" {
			missing = append(missing, pyx.GetS(c, "literal"))
		}
	}
	problem := "Компоненты подписи связаны с сохранёнными полями."
	switch {
	case status == "conflict":
		problem = "Значение чтения не совпадает с исходной подписью."
	case uncertain:
		problem = "Подпись OCR требует проверки по изображению."
	case len(missing) > 0:
		problem = "В чтении не подтверждены компоненты подписи: " + strings.Join(missing, ", ") + "."
	}
	action := "Проверить применимость сохранённых размеров к рассчитываемой операции."
	switch {
	case status == "conflict":
		action = "Сверить и исправить извлечение внутри системы по исходной подписи."
	case uncertain:
		action = "Проверить подпись на изображении до использования в расчёте."
	case len(missing) > 0:
		action = "Дополнить извлечение найденными размерами; проверить объект и единицы перед расчётом."
	}
	unitStatus := "unresolved"
	if pyx.Get(candidate, "unit") != nil {
		unitStatus = "explicit"
	}
	return pyx.M{"components": components, "labelControlStatus": status, "controlPriority": int64(priority),
		"problem": problem, "proposedAction": action, "issueOwner": "internal",
		"requiresEngineerResponse": false, "blocksContinuation": false,
		"supplementalEvidence": status != "covered", "unitStatus": unitStatus}
}

// BuildDimensionInventory — порт build_inventory().
func BuildDimensionInventory(pages []pyx.M, entities []pyx.M, questions []pyx.M, rows []pyx.M,
	coverage pyx.L, documents []pyx.M, facts []pyx.M, compositionCompleted bool,
	pageCache map[string]pyx.M, pageLoader func(refs pyx.L) pyx.L, pageStats pyx.M) pyx.M {
	processed := map[pyx.RefKey]string{}
	for _, r := range coverage {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		if s := pyx.GetS(rm, "status"); s == "read" || s == "no_work" || s == "unreadable" {
			processed[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = s
		}
	}
	ids := map[string]bool{}
	byID := map[string]pyx.M{}
	for _, e := range entities {
		ids[pyx.GetS(e, "id")] = true
		byID[pyx.GetS(e, "id")] = e
	}
	tokenFields := map[[3]string][]pyx.M{}
	for _, entity := range entities {
		if ControlKinds[pyx.GetS(entity, "kind")] {
			continue
		}
		values := dimensionValues(entity)
		for field, anchors := range dimensionAnchors(entity) {
			if values[field] == nil {
				continue
			}
			for _, anchorAny := range anchors {
				anchor, _ := anchorAny.(pyx.M)
				if anchor == nil {
					continue
				}
				key := [3]string{pyx.GetS(anchor, "fileId"), pyx.Str(pyx.Get(anchor, "page")), pyx.GetS(anchor, "tokenId")}
				tokenFields[key] = append(tokenFields[key], pyx.M{"entityId": pyx.Get(entity, "id"),
					"field": field, "value": pyx.Str(values[field])})
			}
		}
	}
	type objectGroup struct {
		entityIDs  []string
		sourceRefs pyx.L
		rowIDs     []string
	}
	groups := map[string]*objectGroup{}
	groupOrder := []string{}
	for _, entity := range entities {
		obj := autonomyObjectID(entity, ids)
		if groups[obj] == nil {
			groups[obj] = &objectGroup{}
			groupOrder = append(groupOrder, obj)
		}
		groups[obj].entityIDs = append(groups[obj].entityIDs, pyx.GetS(entity, "id"))
		groups[obj].sourceRefs = append(groups[obj].sourceRefs, pyx.DeepCopyL(pyx.GetL(entity, "sourceRefs"))...)
	}
	for _, row := range rows {
		if groups[pyx.GetS(row, "objectId")] != nil {
			groups[pyx.GetS(row, "objectId")].rowIDs = append(groups[pyx.GetS(row, "objectId")].rowIDs, pyx.GetS(row, "id"))
		} else {
			for _, group := range groups {
				hit := false
				for _, id := range pyx.GetL(row, "entityIds") {
					if containsStrL(group.entityIDs, pyx.Str(id)) {
						hit = true
					}
				}
				if hit {
					group.rowIDs = append(group.rowIDs, pyx.GetS(row, "id"))
				}
			}
		}
	}
	links := pyx.L{}
	sort.Strings(groupOrder)
	for _, obj := range groupOrder {
		group := groups[obj]
		refs := pyx.L{}
		seenRefs := map[string]bool{}
		for _, r := range group.sourceRefs {
			h := Digest(r)
			if !seenRefs[h] {
				seenRefs[h] = true
				refs = append(refs, r)
			}
		}
		pageKeys := map[pyx.RefKey]bool{}
		for _, r := range refs {
			rm, _ := r.(pyx.M)
			if rm != nil {
				pageKeys[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
			}
		}
		if len(group.entityIDs) > 1 && len(pageKeys) > 1 {
			links = append(links, pyx.M{"objectId": obj, "entityIds": sortedStrings(uniqueStrings(group.entityIDs)),
				"rowIds": sortedStrings(uniqueStrings(group.rowIDs)), "sourceRefs": refs,
				"status": "declared_link", "quantityUseAllowed": false,
				"reason": "Общая идентичность явно указана в сохранённых данных. Грани и повторные проекции требуют отдельной проверки."})
		}
	}
	for _, question := range questions {
		members := []string{}
		seenMembers := map[string]bool{}
		for _, b := range pyx.GetL(question, "parameterBindings") {
			bm, _ := b.(pyx.M)
			if bm != nil && byID[pyx.GetS(bm, "entityId")] != nil && !seenMembers[pyx.GetS(bm, "entityId")] {
				seenMembers[pyx.GetS(bm, "entityId")] = true
				members = append(members, pyx.GetS(bm, "entityId"))
			}
		}
		if pyx.GetS(question, "cause") != "measurement_not_performed" || len(members) < 2 {
			continue
		}
		refs := pyx.L{}
		refs = append(refs, pyx.GetL(question, "checkedSourceRefs")...)
		for _, eid := range members {
			refs = append(refs, pyx.GetL(byID[eid], "sourceRefs")...)
		}
		pageKeys := map[pyx.RefKey]bool{}
		uniqueRefs := pyx.L{}
		seenRefs := map[string]bool{}
		for _, r := range refs {
			rm, _ := r.(pyx.M)
			if rm == nil {
				continue
			}
			pageKeys[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
			h := Digest(r)
			if !seenRefs[h] {
				seenRefs[h] = true
				uniqueRefs = append(uniqueRefs, r)
			}
		}
		if len(pageKeys) < 2 {
			continue
		}
		links = append(links, pyx.M{"objectId": pyx.Get(question, "objectId"),
			"entityIds": sortedStrings(members), "rowIds": sortedStrings(pyx.ToStrList(pyx.Get(question, "rowIds"))),
			"questionId": pyx.Get(question, "id"), "sourceRefs": uniqueRefs,
			"status": "cross_view_scope_pending", "quantityUseAllowed": false,
			"reason": "Связанные виды явно перечислены в сохранённом вопросе. Проверить грани и охват; складывать площади пока нельзя."})
	}
	items := pyx.L{}
	pageChecks := pyx.L{}
	for _, page := range pages {
		fileID := pyx.GetS(page, "fileId")
		number := pyx.Num(pyx.Get(page, "page"))
		key := pyx.RefKey{FileID: fileID, Page: number}
		if _, ok := processed[key]; !ok {
			continue
		}
		pageKey := Digest(pyx.L{fileID, number})
		pageInputParts := pyx.L{}
		partKeys := [][3]string{}
		for k := range tokenFields {
			if k[0] == fileID && k[1] == pyx.Str(number) {
				partKeys = append(partKeys, k)
			}
		}
		sort.Slice(partKeys, func(i, j int) bool {
			if partKeys[i][0] != partKeys[j][0] {
				return partKeys[i][0] < partKeys[j][0]
			}
			if partKeys[i][1] != partKeys[j][1] {
				return partKeys[i][1] < partKeys[j][1]
			}
			return partKeys[i][2] < partKeys[j][2]
		})
		for _, k := range partKeys {
			pageInputParts = append(pageInputParts, pyx.L{pyx.L{k[0], k[1], k[2]}, mListToL(tokenFields[k])})
		}
		questionParts := pyx.L{}
		for _, q := range questions {
			for _, r := range pyx.GetL(q, "checkedSourceRefs") {
				rm, _ := r.(pyx.M)
				if rm != nil && pyx.GetS(rm, "fileId") == fileID && pyx.Num(pyx.Get(rm, "page")) == number {
					questionParts = append(questionParts, q)
					break
				}
			}
		}
		pageInput := Digest(pyx.L{DimensionInventoryVersion, LabelControlVersion, prep.PageReadingPolicy,
			pyx.Get(page, "pagePdfSha256"), processed[key], pageInputParts, questionParts})
		if saved := pageCache[pageKey]; saved != nil {
			rest := pyx.M{}
			for k, v := range saved {
				if k != "sha256" {
					rest[k] = v
				}
			}
			if pyx.GetS(saved, "inputSha256") == pageInput && pyx.GetS(saved, "sha256") == Digest(rest) {
				items = append(items, pyx.DeepCopyL(pyx.GetL(saved, "annotations"))...)
				pageChecks = append(pageChecks, pyx.DeepCopy(pyx.Get(saved, "pageCheck")))
				if pageStats != nil {
					pageStats["reusedPages"] = pyx.Num(pyx.Get(pageStats, "reusedPages")) + 1
				}
				continue
			}
		}
		if pageLoader != nil {
			loaded := pageLoader(pyx.L{pyx.M{"fileId": fileID, "page": number}})
			if len(loaded) > 0 {
				page = loaded[0].(pyx.M)
			}
		}
		if pageStats != nil {
			pageStats["checkedPages"] = pyx.Num(pyx.Get(pageStats, "checkedPages")) + 1
		}
		firstItem := len(items)
		found, pageStatus := annotations(page)
		if pyx.GetB(pyx.GetM(page, "ocrDecision"), "required") && pyx.GetS(page, "ocrStatus") != "recognized" {
			pageStatus = "unsearchable_region_not_audited"
		}
		pageChecks = append(pageChecks, pyx.M{"fileId": fileID, "page": number, "status": pageStatus,
			"readerStatus": processed[key], "annotations": int64(len(found)),
			"pagePdfSha256": pyx.Get(page, "pagePdfSha256")})
		for _, candidateAny := range found {
			candidate := candidateAny.(pyx.M)
			evidence := []pyx.M{}
			seenEvidence := map[[2]string]bool{}
			for _, token := range pyx.GetL(candidate, "tokenIds") {
				for _, a := range tokenFields[[3]string{fileID, pyx.Str(number), pyx.Str(token)}] {
					k := [2]string{pyx.GetS(a, "entityId"), pyx.GetS(a, "field")}
					if !seenEvidence[k] {
						seenEvidence[k] = true
						evidence = append(evidence, a)
					}
				}
			}
			linkedValues := map[string]int{}
			for _, a := range evidence {
				linkedValues[pyx.Str(dimensionDecimalValue(pyx.GetS(a, "value")))]++
			}
			requiredValues := map[string]int{}
			for _, v := range pyx.GetL(candidate, "values") {
				requiredValues[pyx.Str(v)]++
			}
			linked := len(evidence) > 0
			for v, count := range requiredValues {
				if linkedValues[v] < count {
					linked = false
				}
			}
			status := "available_unbound"
			if len(evidence) > 0 && linked {
				status = "linked"
			} else if len(evidence) > 0 {
				status = "partially_linked"
			}
			if pyx.GetS(candidate, "origin") == "ocr" &&
				(pyx.Get(candidate, "confidence") == nil || numF2(pyx.Get(candidate, "confidence")) < 80 || numF2(pyx.Get(candidate, "confidence")) > 100) {
				status = "ocr_requires_check"
			}
			candidate["id"] = "dimension:" + Digest(pyx.L{fileID, number, pyx.Get(page, "pagePdfSha256"), candidate})[:24]
			region := pyx.GetS(candidate, "text")
			if len(region) > 120 {
				region = region[:120]
			}
			candidate["sourceRef"] = pyx.M{"fileId": fileID, "page": number, "region": region}
			candidate["pagePdfSha256"] = pyx.Get(page, "pagePdfSha256")
			candidate["status"] = status
			candidate["fieldBindings"] = mListToL(evidence)
			candidate["quantityUseAllowed"] = false
			if status == "linked" {
				candidate["proposedAction"] = "Подпись связана с сохранённым полем; пригодность для операции проверяется отдельно."
			} else {
				candidate["proposedAction"] = "Внутри системы проверить объект, единицы и назначение подписи. До привязки не использовать в расчёте."
			}
			for k, v := range questionCandidates(candidate, fileID, number, questions) {
				candidate[k] = v
			}
			for k, v := range componentControl(candidate, page, tokenFields) {
				candidate[k] = v
			}
			items = append(items, candidate)
		}
		if pageCache != nil {
			saved := pyx.M{"inputSha256": pageInput, "annotations": pyx.DeepCopyL(items[firstItem:]),
				"pageCheck": pyx.DeepCopy(pageChecks[len(pageChecks)-1])}
			saved["sha256"] = Digest(saved)
			pageCache[pageKey] = saved
		}
	}
	decisions := ReconcileQuestions(questions, entities, documents, facts, compositionCompleted, coverage, nil, nil)
	resolved := pyx.L{}
	unresolved := pyx.L{}
	for _, d := range pyx.GetL(decisions, "decisions") {
		if pyx.GetS(d.(pyx.M), "status") == "found_in_project" {
			resolved = append(resolved, d)
		} else {
			unresolved = append(unresolved, d)
		}
	}
	counts := pyx.M{}
	for _, name := range []string{"linked", "partially_linked", "available_unbound", "ocr_requires_check"} {
		count := 0
		for _, a := range items {
			if pyx.GetS(a.(pyx.M), "status") == name {
				count++
			}
		}
		counts[name] = int64(count)
	}
	sortedItems := append(pyx.L{}, items...)
	sort.SliceStable(sortedItems, func(i, j int) bool {
		return pyx.Num(pyx.Get(sortedItems[i].(pyx.M), "controlPriority")) < pyx.Num(pyx.Get(sortedItems[j].(pyx.M), "controlPriority"))
	})
	retained := sortedItems
	if len(retained) > dimensionMaxItems {
		retained = retained[:dimensionMaxItems]
	}
	controls := map[string]int{}
	for _, a := range items {
		controls[pyx.GetS(a.(pyx.M), "labelControlStatus")]++
	}
	readPages := 0
	drawingPages := 0
	for _, p := range pageChecks {
		pm := p.(pyx.M)
		if pyx.GetS(pm, "readerStatus") == "read" {
			readPages++
		}
		if pyx.GetS(pm, "status") == "native_drawing_audited" {
			drawingPages++
		}
	}
	result := pyx.M{"version": DimensionInventoryVersion, "mode": "local_only", "newModelCalls": int64(0),
		"newModelInputTokens": int64(0), "sourceEntityCount": int64(len(entities)),
		"pageCount": int64(len(pageChecks)), "pageChecks": pageChecks,
		"readPageCount": int64(readPages), "drawingPageCount": int64(drawingPages),
		"annotationCount": int64(len(items)), "counts": counts, "annotations": retained,
		"omittedAnnotations":    int64(maxInt(0, len(items)-dimensionMaxItems)),
		"fullAnnotationsSha256": Digest(items), "objectLinks": links,
		"questionReconciliation": decisions, "resolvedQuestionCount": int64(len(resolved)),
		"remainingQuestionCount": len(unresolved), "newlyResolvedQuestionCount": int64(0),
		"questionResolutionSource": "existing_reconciler", "newBindingsApplied": int64(0),
		"geometryMeasured": false, "quantitiesChanged": false,
		"note": "Проверка полноты подписей и явных связей. Это не геометрический обмер и не подтверждение объёмов работ."}
	checkedComponents := 0
	missingComponents := 0
	for _, a := range items {
		for _, c := range pyx.GetL(a.(pyx.M), "components") {
			checkedComponents++
			if pyx.GetS(c.(pyx.M), "status") != "linked" {
				missingComponents++
			}
		}
	}
	omittedPending := 0
	if len(sortedItems) > dimensionMaxItems {
		for _, a := range sortedItems[dimensionMaxItems:] {
			if pyx.GetS(a.(pyx.M), "labelControlStatus") != "covered" {
				omittedPending++
			}
		}
	}
	sourceCoverage := "available_text_checked"
	for _, p := range pageChecks {
		if pyx.GetS(p.(pyx.M), "status") == "unsearchable_region_not_audited" {
			sourceCoverage = "partial"
		}
	}
	result["labelControl"] = pyx.M{"version": LabelControlVersion, "sourceCoverage": sourceCoverage,
		"checkedLabels": int64(len(items)), "checkedComponents": int64(checkedComponents),
		"coveredLabels": int64(controls["covered"]), "missingLabels": int64(controls["missing"]),
		"partialLabels": int64(controls["partial"]), "conflictingLabels": int64(controls["conflict"]),
		"uncertainOcrLabels": int64(controls["ocr_requires_check"]),
		"unresolvedLabels":   int64(len(items) - controls["covered"]),
		"missingComponents":  int64(missingComponents), "omittedPendingLabels": int64(omittedPending),
		"sourceFactsModified": false, "quantitiesChanged": false, "newModelCalls": int64(0),
		"requiresEngineerResponse": false, "blocksContinuation": false}
	result["sha256"] = Digest(result)
	return result
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func numF2(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	}
	return 0
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func mListToL(in []pyx.M) pyx.L {
	out := pyx.L{}
	for _, m := range in {
		out = append(out, m)
	}
	return out
}
