// Порт work_coordination.py: явное владение разделами (section links) и
// сопутствующие решения (ancillary checks). Без вывода и вызовов модели.
package vor

import (
	"sort"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// SectionPolicy — порт SECTION_POLICY.
var SectionPolicy = pyx.M{"version": "INZH-SECTION-COORDINATION-2026.11-01.1", "mode": "explicit_single_count"}

// AncillaryPolicy — порт ANCILLARY_POLICY.
var AncillaryPolicy = pyx.M{"version": "INZH-ANCILLARY-REVIEW-2026.11-01.1", "mode": "evidence_checklist"}

// AncillaryCategories — порт CATEGORIES.
var AncillaryCategories = []string{"protection", "scaffolding", "temporary_support", "research_openings", "trials", "handling_storage", "temporary_drainage", "monitoring", "supervision", "testing", "documentation"}

// CoordinationSections — порт SECTIONS.
var CoordinationSections = []string{"AR", "KR", "IOS", "POR", "POS", "other"}

var coordinationControl = map[string]bool{"project_quantity": true, "control_estimate": true, "quotation": true,
	"metadata": true, "document": true, "work_scope": true, "technology": true}

// CoordinationInstructions — порт INSTRUCTIONS.
const CoordinationInstructions = `\nДействуют политики sectionCoordinationPolicy/ancillaryReviewPolicy (только включённые). Дополнительных проходов нет. Составитель: sectionLinks связывает физический объект между планами, фасадами, разрезами и АР/КР/ИОС. canonicalEntityId и entityIds — реальные сущности одного объекта из чтения; surfaceEntityIds — явные сущности поверхности/участка, surfaceKey — единый устойчивый ключ этого физического участка. Одинаковые названия/числа не доказывают тождество. operationKey совпадает во всех строках группы; единица и вид work/material одинаковы. state=existing/new/unknown, duration=temporary/permanent/unknown; unknown означает, что состояние или режим не подтверждены, их нельзя назначать догадкой: существующее/новое и временное/постоянное не объединять. ownerSection — раздел учёта, countedRowId — единственная учитываемая строка; referenceRowIds сохраняют дополнительные виды/разделы без повторного количества. Все sourceRefs и reason должны подтверждать тождество, охват и выбор раздела. Для самостоятельных операций/участков делай отдельные группы; проходки, крепления и восстановление отделки учитывай один раз. До проверки код не исключает строку по догадке. AncillaryChecks: по каждой применимой категории проверь защиту, леса/доступ, временные крепления, исследовательские раскрытия, пробы, маркировку/упаковку/хранение/возврат, временный водоотвод, мониторинг, сопровождение исследований, испытания, исполнительную документацию. Перечень сам не назначает работы! scope=project только для явно общего решения, иначе objects с objectIds. decision=included требует рабочие rowIds и основание; not_required требует предметное обоснование; needs_clarification — конкретный needed; assumed — rowIds и реально принятые assumptionIds. requirementIds ссылаются на назначения workRegistry, если они есть; назначенную работу нельзя исключить checklist-решением без явного решения реестра. Не выдумывай норму, площадь лесов, срок или объём. Сохраняй назначенные работы без объёма. Проверяющий: sectionChecks/ancillaryReviews содержат id, verdict pass/needs_review/reject, checkedSourceRefs только из полученных оригиналов, reason. pass подтверждает именно заявленную связь/применимость, не разрешение на работы и не новый числовой факт. Если часть источников не доставлена либо связь не доказана, needs_review. При продолжении используй existingOperationIndex и existingCoordination: новый вид можно связать с сохранённой операцией, сохранив её строку и id группы; связь проверяется заново, прежнее числовое чтение не меняется. Не повторяй арифметику. Допущение остаётся явно предварительным. Для отсутствующих записей передай [].`

// CoordinationSchema — порт schema(): поля composer/reviewer по политикам.
func CoordinationSchema(base pyx.M, role string, section, ancillary bool) pyx.M {
	s := pyx.DeepCopyM(base)
	text := pyx.M{"type": "string", "minLength": int64(1), "maxLength": int64(1500)}
	ids := pyx.M{"type": "array", "maxItems": int64(1000), "items": text}
	refs := pyx.M{"type": "array", "minItems": int64(1), "maxItems": int64(200), "items": pyx.M{"$ref": "#/$defs/sourceRef"}}
	objOf := func(keys []string, props pyx.M) pyx.M {
		required := pyx.L{}
		for _, k := range keys {
			required = append(required, k)
		}
		return pyx.M{"type": "object", "properties": props, "required": required, "additionalProperties": false}
	}
	type field struct {
		key  string
		item pyx.M
	}
	var fields []field
	if role == "composer" {
		link := objOf([]string{"id", "canonicalEntityId", "entityIds", "surfaceKey", "surfaceEntityIds", "operationKey", "state", "duration", "ownerSection", "countedRowId", "referenceRowIds", "sourceRefs", "reason"}, pyx.M{
			"id": text, "canonicalEntityId": text, "entityIds": ids, "surfaceKey": text, "surfaceEntityIds": ids,
			"operationKey": text,
			"state":        pyx.M{"type": "string", "enum": pyx.L{"existing", "new", "unknown"}},
			"duration":     pyx.M{"type": "string", "enum": pyx.L{"temporary", "permanent", "unknown"}},
			"ownerSection": pyx.M{"type": "string", "enum": pyx.L{"AR", "KR", "IOS", "POR", "POS", "other"}},
			"countedRowId": text, "referenceRowIds": ids, "sourceRefs": refs, "reason": text,
		})
		check := objOf([]string{"id", "category", "scope", "objectIds", "decision", "rowIds", "requirementIds", "assumptionIds", "sourceRefs", "reason", "needed"}, pyx.M{
			"id":        text,
			"category":  pyx.M{"type": "string", "enum": pyx.L{"protection", "scaffolding", "temporary_support", "research_openings", "trials", "handling_storage", "temporary_drainage", "monitoring", "supervision", "testing", "documentation"}},
			"scope":     pyx.M{"type": "string", "enum": pyx.L{"project", "objects"}},
			"objectIds": ids,
			"decision":  pyx.M{"type": "string", "enum": pyx.L{"included", "not_required", "needs_clarification", "assumed"}},
			"rowIds":    ids, "requirementIds": ids, "assumptionIds": ids, "sourceRefs": refs, "reason": text,
			"needed": pyx.M{"type": "string", "maxLength": int64(1500)},
		})
		if section {
			fields = append(fields, field{"sectionLinks", link})
		}
		if ancillary {
			fields = append(fields, field{"ancillaryChecks", check})
		}
	} else if role == "reviewer" {
		review := objOf([]string{"id", "verdict", "checkedSourceRefs", "reason"}, pyx.M{
			"id":                text,
			"verdict":           pyx.M{"type": "string", "enum": pyx.L{"pass", "needs_review", "reject"}},
			"checkedSourceRefs": pyx.M{"type": "array", "maxItems": int64(200), "items": pyx.M{"$ref": "#/$defs/sourceRef"}},
			"reason":            text,
		})
		if section {
			fields = append(fields, field{"sectionChecks", review})
		}
		if ancillary {
			fields = append(fields, field{"ancillaryReviews", review})
		}
	} else {
		return s
	}
	out := pyx.GetM(pyx.GetM(pyx.GetM(s, "$defs"), role+"Response"), "properties")
	outputs := pyx.GetM(out, "outputs")
	props := pyx.GetM(outputs, "properties")
	for _, f := range fields {
		props[f.key] = pyx.M{"type": "array", "maxItems": int64(1000), "items": f.item}
		outputs["required"] = append(pyx.GetL(outputs, "required"), f.key)
	}
	return s
}

// ValidateCoordinationReply — порт validate(): reviewer scope section/ancillary.
func ValidateCoordinationReply(role string, reply pyx.M, context pyx.M) {
	if role != "reviewer" {
		return
	}
	originals := CoordinationPages(pyx.GetL(context, "originalPages"))
	for _, pair := range [][2]string{{"sectionChecks", "sectionLinks"}, {"ancillaryReviews", "ancillaryChecks"}} {
		allowed := map[string]bool{}
		for _, g := range pyx.GetL(pyx.GetM(context, "coordinationAuxiliary"), pair[1]) {
			if gm, ok := g.(pyx.M); ok {
				allowed[pyx.GetS(gm, "id")] = true
			}
		}
		seen := map[string]bool{}
		for _, c := range pyx.GetL(pyx.GetM(reply, "outputs"), pair[0]) {
			cm, ok := c.(pyx.M)
			if !ok {
				continue
			}
			id := pyx.GetS(cm, "id")
			if !allowed[id] || seen[id] || !pyx.Subset(CoordinationPages(pyx.GetL(cm, "checkedSourceRefs")), originals) {
				panic(rb("coordination_review_scope_invalid"))
			}
			seen[id] = true
		}
	}
}

// CoordinationPolicies — порт policies().
func CoordinationPolicies(manifest pyx.M) (bool, bool) {
	return coordinationEnabled(manifest, "sectionCoordinationPolicy", SectionPolicy),
		coordinationEnabled(manifest, "ancillaryReviewPolicy", AncillaryPolicy)
}

func coordinationEnabled(manifest pyx.M, field string, expected pyx.M) bool {
	value := pyx.Get(manifest, field)
	if value == nil {
		return false
	}
	if canonjson.MustCanonical(value) != canonjson.MustCanonical(expected) {
		panic(rb(field + "_invalid"))
	}
	return true
}

// CoordinationPages — порт pages().
func CoordinationPages(items pyx.L) map[pyx.RefKey]bool {
	out := map[pyx.RefKey]bool{}
	for _, r := range items {
		if rm, ok := r.(pyx.M); ok {
			out[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	return out
}

// CoordinationTargets — порт targets().
func CoordinationTargets(g pyx.M) []string {
	out := []string{pyx.GetS(g, "countedRowId")}
	for _, id := range pyx.GetL(g, "referenceRowIds") {
		out = append(out, pyx.Str(id))
	}
	return out
}

// CoordinationAuxiliary — порт auxiliary().
func CoordinationAuxiliary(output pyx.M) pyx.M {
	out := pyx.M{}
	for _, k := range []string{"sectionLinks", "ancillaryChecks"} {
		if pyx.Has(output, k) {
			out[k] = pyx.DeepCopy(pyx.Get(output, k))
		}
	}
	return out
}

// AncillaryTargets — порт ancillary_targets().
func AncillaryTargets(a pyx.M, output pyx.M) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range pyx.GetL(a, "rowIds") {
		add(pyx.Str(id))
	}
	for _, r := range CoordinationRows(output) {
		if pyx.GetS(a, "scope") == "project" || containsStrLocal(pyx.ToStrList(pyx.Get(a, "objectIds")), pyx.GetS(r, "objectId")) {
			add(pyx.GetS(r, "id"))
		}
	}
	return out
}

// CoordinationRows — порт rows().
func CoordinationRows(output pyx.M) []pyx.M {
	out := []pyx.M{}
	for _, group := range [][2]string{{"rows", "work"}, {"materials", "material"}} {
		for _, r := range pyx.GetL(output, group[0]) {
			if rm, ok := r.(pyx.M); ok {
				entry := pyx.DeepCopyM(rm)
				entry["kind"] = group[1]
				out = append(out, entry)
			}
		}
	}
	return out
}

// CoordinationRelated — порт related().
func CoordinationRelated(output pyx.M, rowID string, row pyx.M) pyx.M {
	if row == nil {
		for _, r := range CoordinationRows(output) {
			if pyx.GetS(r, "id") == rowID {
				row = r
				break
			}
		}
	}
	objectID := pyx.GetS(row, "objectId")
	out := pyx.M{}
	for _, k := range []string{"sectionLinks", "ancillaryChecks"} {
		var kept pyx.L
		for _, g := range pyx.GetL(output, k) {
			gm, ok := g.(pyx.M)
			if !ok {
				continue
			}
			match := false
			if k == "sectionLinks" {
				for _, t := range CoordinationTargets(gm) {
					if t == rowID {
						match = true
					}
				}
			} else {
				for _, id := range pyx.GetL(gm, "rowIds") {
					if pyx.Str(id) == rowID {
						match = true
					}
				}
				if pyx.GetS(gm, "scope") == "project" || containsStrLocal(pyx.ToStrList(pyx.Get(gm, "objectIds")), objectID) {
					match = true
				}
			}
			if match {
				kept = append(kept, pyx.DeepCopy(g))
			}
		}
		if len(kept) > 0 {
			out[k] = kept
		}
	}
	return out
}

// coordinationBasis — порт _basis.
func coordinationBasis(refs pyx.L, allowed map[pyx.RefKey]bool, inventory pyx.M) bool {
	if len(refs) == 0 || !mapRefSubset(CoordinationPages(refs), allowed) {
		return false
	}
	by := map[pyx.RefKey]pyx.M{}
	for _, p := range pyx.GetL(inventory, "pages") {
		if pm, ok := p.(pyx.M); ok {
			by[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = pm
		}
	}
	for k := range CoordinationPages(refs) {
		p, ok := by[k]
		if !ok || pyx.GetS(p, "versionStatus") != "working" ||
			(pyx.GetS(p, "readStatus") == "pending" || pyx.GetS(p, "readStatus") == "unreadable") ||
			pyx.GetS(p, "suitability") == "unreadable" {
			return false
		}
		annotation := pyx.GetM(p, "annotation")
		if annotation != nil {
			section := pyx.GetS(annotation, "section")
			if section == "quantities" || section == "estimate" {
				return false
			}
		}
		roles := map[string]bool{}
		for _, r := range pyx.GetL(p, "roles") {
			roles[pyx.Str(r)] = true
		}
		for r := range roles {
			if r != "comparison" && r != "other" {
				goto nextPage
			}
		}
		return false
	nextPage:
	}
	return true
}

func mapRefSubset(a, b map[pyx.RefKey]bool) bool {
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// coordinationReviewed — порт _review.
func coordinationReviewed(group pyx.M, reviews []pyx.M, field string) bool {
	var checks []pyx.M
	for _, part := range reviews {
		for _, c := range pyx.GetL(part, field) {
			cm, ok := c.(pyx.M)
			if ok && pyx.GetS(cm, "id") == pyx.GetS(group, "id") {
				checks = append(checks, cm)
			}
		}
	}
	if len(checks) == 0 {
		return false
	}
	union := map[pyx.RefKey]bool{}
	for _, c := range checks {
		if pyx.GetS(c, "verdict") != "pass" || pyx.GetS(c, "reason") == "" {
			return false
		}
		for k := range CoordinationPages(pyx.GetL(c, "checkedSourceRefs")) {
			union[k] = true
		}
	}
	return mapRefSubset(CoordinationPages(pyx.GetL(group, "sourceRefs")), union)
}

// Sections — порт sections().
func Sections(output pyx.M, entities []pyx.M, reviews []pyx.M, inventory pyx.M) pyx.M {
	raw := CoordinationRows(output)
	by := map[string]pyx.M{}
	for _, r := range raw {
		by[pyx.GetS(r, "id")] = r
	}
	facts := map[string]pyx.M{}
	for _, e := range entities {
		facts[pyx.GetS(e, "id")] = e
	}
	links := pyx.GetL(output, "sectionLinks")
	groups := pyx.L{}
	members := map[string][]pyx.M{}
	aliases := map[string]map[string]bool{}
	seen := map[string]bool{}
	for _, gAny := range links {
		g, ok := gAny.(pyx.M)
		if !ok {
			continue
		}
		ids := CoordinationTargets(g)
		var selected []pyx.M
		for _, i := range ids {
			if by[i] != nil {
				selected = append(selected, by[i])
			}
		}
		issues := []string{}
		if pyx.GetS(g, "reason") == "" {
			issues = append(issues, "scope_reason_missing")
		}
		if seen[pyx.GetS(g, "id")] {
			issues = append(issues, "duplicate_link_id")
		}
		seen[pyx.GetS(g, "id")] = true
		if len(ids) != len(pyx.SetFromStrings(ids)) || len(selected) != len(ids) {
			issues = append(issues, "row_identity_invalid")
		}
		if len(pyx.GetL(g, "entityIds")) == 0 || !containsStrLocal(pyx.ToStrList(pyx.Get(g, "entityIds")), pyx.GetS(g, "canonicalEntityId")) {
			issues = append(issues, "object_identity_unverified")
		} else {
			for _, i := range pyx.GetL(g, "entityIds") {
				e := facts[pyx.Str(i)]
				if e == nil || coordinationControl[pyx.GetS(e, "kind")] {
					issues = append(issues, "object_identity_unverified")
					break
				}
			}
		}
		if len(pyx.GetL(g, "surfaceEntityIds")) == 0 {
			issues = append(issues, "surface_identity_unverified")
		} else {
			for _, i := range pyx.GetL(g, "surfaceEntityIds") {
				e := facts[pyx.Str(i)]
				if e == nil || coordinationControl[pyx.GetS(e, "kind")] {
					issues = append(issues, "surface_identity_unverified")
					break
				}
			}
		}
		if pyx.GetS(g, "state") == "unknown" {
			issues = append(issues, "work_state_unverified")
		}
		if pyx.GetS(g, "duration") == "unknown" {
			issues = append(issues, "work_duration_unverified")
		}
		primary := by[pyx.GetS(g, "countedRowId")]
		if len(selected) > 0 {
			kinds := map[string]bool{}
			units := map[string]bool{}
			ops := map[string]bool{}
			bad := false
			for _, r := range selected {
				if !containsStrLocal(pyx.ToStrList(pyx.Get(g, "entityIds")), pyx.GetS(r, "objectId")) ||
					pyx.GetS(r, "operationKey") != pyx.GetS(g, "operationKey") {
					bad = true
				}
				kinds[pyx.GetS(r, "kind")] = true
				units[formula.Unit(pyx.Get(r, "unit"))] = true
				ops[pyx.GetS(pyx.GetM(r, "operationChoice"), "id")] = true
			}
			if bad || len(kinds) != 1 || len(units) != 1 || len(ops) != 1 {
				issues = append(issues, "operation_scope_mismatch")
			}
		}
		allowed := map[pyx.RefKey]bool{}
		for _, r := range selected {
			for _, s := range append(pyx.GetL(r, "sourceRefs"), pyx.GetL(r, "technologyBasis")...) {
				if sm, ok := s.(pyx.M); ok {
					allowed[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
				}
			}
		}
		for _, i := range append(pyx.GetL(g, "entityIds"), pyx.GetL(g, "surfaceEntityIds")...) {
			if e := facts[pyx.Str(i)]; e != nil {
				for _, s := range pyx.GetL(e, "sourceRefs") {
					if sm, ok := s.(pyx.M); ok {
						allowed[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
					}
				}
			}
		}
		if !coordinationBasis(pyx.GetL(g, "sourceRefs"), allowed, inventory) {
			issues = append(issues, "project_basis_unverified")
		} else {
			for _, r := range selected {
				if !mapRefSubset(CoordinationPages(pyx.GetL(r, "sourceRefs")), CoordinationPages(pyx.GetL(g, "sourceRefs"))) {
					issues = append(issues, "project_basis_unverified")
					break
				}
			}
		}
		if primary != nil && inventory != nil {
			ownerOK := false
			for _, s := range pyx.GetL(primary, "sourceRefs") {
				sm, _ := s.(pyx.M)
				if sm == nil {
					continue
				}
				for _, p := range pyx.GetL(inventory, "pages") {
					pm, _ := p.(pyx.M)
					if pm == nil {
						continue
					}
					if pyx.GetS(pm, "fileId") == pyx.GetS(sm, "fileId") && pyx.Num(pyx.Get(pm, "page")) == pyx.Num(pyx.Get(sm, "page")) {
						if a := pyx.GetM(pm, "annotation"); a != nil && pyx.GetS(a, "section") == pyx.GetS(g, "ownerSection") {
							ownerOK = true
						}
					}
				}
			}
			if !ownerOK {
				issues = append(issues, "owner_section_unverified")
			}
		}
		if !coordinationReviewed(g, reviews, "sectionChecks") {
			issues = append(issues, "independent_matching_pending")
		}
		item := pyx.DeepCopyM(g)
		item["status"] = map[bool]string{true: "needs_matching", false: "verified"}[len(issues) > 0]
		item["issues"] = pyx.SortedStrings(issues)
		item["rowIds"] = toAnyList(ids)
		groups = append(groups, item)
		for _, i := range ids {
			members[i] = append(members[i], item)
		}
		for _, i := range pyx.GetL(g, "entityIds") {
			if aliases[pyx.Str(i)] == nil {
				aliases[pyx.Str(i)] = map[string]bool{}
			}
			aliases[pyx.Str(i)][pyx.GetS(g, "canonicalEntityId")] = true
		}
	}
	for _, gAny := range groups {
		g := gAny.(pyx.M)
		conflict := false
		for _, i := range pyx.ToStrList(pyx.Get(g, "rowIds")) {
			if len(members[i]) > 1 {
				conflict = true
			}
		}
		for _, i := range pyx.GetL(g, "entityIds") {
			if len(aliases[pyx.Str(i)]) > 1 {
				conflict = true
			}
		}
		if conflict {
			g["issues"] = append(pyx.ToStrList(pyx.Get(g, "issues")), "conflicting_ownership")
		}
		for _, hAny := range groups {
			h := hAny.(pyx.M)
			if canonjson.MustCanonical(h) == canonjson.MustCanonical(g) {
				continue
			}
			if pyx.GetS(g, "canonicalEntityId") == pyx.GetS(h, "canonicalEntityId") &&
				pyx.GetS(g, "operationKey") == pyx.GetS(h, "operationKey") &&
				pyx.GetS(g, "state") == pyx.GetS(h, "state") &&
				pyx.GetS(g, "duration") == pyx.GetS(h, "duration") {
				sameKey := pyx.GetS(g, "surfaceKey") == pyx.GetS(h, "surfaceKey")
				overlap := false
				for _, a := range pyx.GetL(g, "surfaceEntityIds") {
					if containsStrLocal(pyx.ToStrList(pyx.Get(h, "surfaceEntityIds")), pyx.Str(a)) {
						overlap = true
					}
				}
				if sameKey || overlap {
					g["issues"] = append(pyx.ToStrList(pyx.Get(g, "issues")), "duplicate_physical_scope")
				}
			}
		}
		g["issues"] = pyx.SortedStrings(pyx.ToStrList(pyx.Get(g, "issues")))
		if len(pyx.ToStrList(pyx.Get(g, "issues"))) == 0 {
			g["status"] = "verified"
		} else {
			g["status"] = "needs_matching"
		}
	}
	coverage := pyx.L{}
	for _, r := range raw {
		own := members[pyx.GetS(r, "id")]
		var g pyx.M
		if len(own) == 1 {
			g = own[0]
		}
		valid := g != nil && pyx.GetS(g, "status") == "verified"
		role := "undeclared"
		codes := []string{}
		countedRowID := any(nil)
		ownerSection := any(nil)
		groupID := any(nil)
		if g != nil {
			groupID = pyx.Get(g, "id")
		}
		if valid {
			if pyx.GetS(r, "id") != pyx.GetS(g, "countedRowId") {
				role = "reference"
				codes = []string{"cross_section_reference_only"}
			} else {
				role = "counted"
			}
			countedRowID = pyx.Get(g, "countedRowId")
			ownerSection = pyx.Get(g, "ownerSection")
		} else if len(own) > 0 {
			role = "pending"
			codes = []string{"cross_section_matching_pending"}
		}
		coverage = append(coverage, pyx.M{"rowId": pyx.Get(r, "id"), "role": role, "groupId": groupID,
			"countedRowId": countedRowID, "ownerSection": ownerSection, "codes": codes})
	}
	referenceRowIDs := []string{}
	for _, c := range coverage {
		if pyx.GetS(c.(pyx.M), "role") == "reference" {
			referenceRowIDs = append(referenceRowIDs, pyx.GetS(c.(pyx.M), "rowId"))
		}
	}
	return pyx.M{"version": pyx.GetS(SectionPolicy, "version"), "proposals": pyx.DeepCopy(links),
		"groups": groups, "rows": coverage, "referenceRowIds": toAnyList(referenceRowIDs),
		"newModelCalls": 0, "sourceFactsChanged": false}
}

// GroupVerified — порт group_verified().
func GroupVerified(group pyx.M, coordination pyx.M, entities []pyx.M) bool {
	if coordination == nil || len(pyx.GetL(group, "rowIds")) == 0 {
		return false
	}
	var selected []pyx.M
	for _, g := range pyx.GetL(coordination, "groups") {
		gm := g.(pyx.M)
		overlap := false
		for _, id := range pyx.GetL(gm, "rowIds") {
			if containsStrLocal(pyx.ToStrList(pyx.Get(group, "rowIds")), pyx.Str(id)) {
				overlap = true
			}
		}
		if overlap {
			selected = append(selected, gm)
		}
	}
	if len(selected) == 0 {
		return false
	}
	for _, g := range selected {
		if pyx.GetS(g, "status") != "verified" {
			return false
		}
	}
	union := map[string]bool{}
	for _, g := range selected {
		for _, id := range pyx.GetL(g, "rowIds") {
			union[pyx.Str(id)] = true
		}
	}
	for _, id := range pyx.GetL(group, "rowIds") {
		if !union[pyx.Str(id)] {
			return false
		}
	}
	facts := map[string]pyx.M{}
	for _, e := range entities {
		facts[pyx.GetS(e, "id")] = e
	}
	physical := map[string]bool{}
	for _, i := range pyx.GetL(group, "entityIds") {
		if e := facts[pyx.Str(i)]; e != nil && !coordinationControl[pyx.GetS(e, "kind")] {
			physical[pyx.Str(i)] = true
		}
	}
	entityUnion := map[string]bool{}
	for _, g := range selected {
		for _, id := range pyx.GetL(g, "entityIds") {
			entityUnion[pyx.Str(id)] = true
		}
		for _, id := range pyx.GetL(g, "surfaceEntityIds") {
			entityUnion[pyx.Str(id)] = true
		}
	}
	for id := range physical {
		if !entityUnion[id] {
			return false
		}
	}
	return true
}

// Ancillary — порт ancillary().
func Ancillary(output pyx.M, entities []pyx.M, result pyx.M, reviews []pyx.M, inventory pyx.M, coordination pyx.M) pyx.M {
	raw := CoordinationRows(output)
	by := map[string]pyx.M{}
	for _, r := range raw {
		by[pyx.GetS(r, "id")] = r
	}
	facts := map[string]pyx.M{}
	for _, e := range entities {
		facts[pyx.GetS(e, "id")] = e
	}
	checks := pyx.L{}
	seen := map[string]bool{}
	registry := map[string]pyx.M{}
	for _, c := range pyx.GetL(pyx.GetM(result, "workRegistry"), "checks") {
		if cm, ok := c.(pyx.M); ok {
			registry[pyx.GetS(cm, "id")] = cm
		}
	}
	calculated := map[string]pyx.M{}
	for _, r := range pyx.GetL(result, "rows") {
		if rm, ok := r.(pyx.M); ok {
			calculated[pyx.GetS(rm, "id")] = rm
		}
	}
	for _, aAny := range pyx.GetL(output, "ancillaryChecks") {
		a, ok := aAny.(pyx.M)
		if !ok {
			continue
		}
		issues := []string{}
		if seen[pyx.GetS(a, "id")] {
			issues = append(issues, "duplicate_check_id")
		}
		seen[pyx.GetS(a, "id")] = true
		var selected []pyx.M
		for _, i := range pyx.GetL(a, "rowIds") {
			if by[pyx.Str(i)] != nil {
				selected = append(selected, by[pyx.Str(i)])
			}
		}
		rowIDs := pyx.ToStrList(pyx.Get(a, "rowIds"))
		if len(selected) != len(rowIDs) || len(rowIDs) != len(pyx.SetFromStrings(rowIDs)) {
			issues = append(issues, "work_row_missing")
		} else {
			for _, r := range selected {
				if pyx.GetS(r, "kind") != "work" {
					issues = append(issues, "work_row_missing")
					break
				}
			}
		}
		scopeBad := false
		if pyx.GetS(a, "scope") == "objects" {
			if len(pyx.GetL(a, "objectIds")) == 0 {
				scopeBad = true
			} else {
				for _, i := range pyx.GetL(a, "objectIds") {
					e := facts[pyx.Str(i)]
					if e == nil || coordinationControl[pyx.GetS(e, "kind")] {
						scopeBad = true
					}
				}
			}
		} else if pyx.GetS(a, "scope") == "project" && len(pyx.GetL(a, "objectIds")) > 0 {
			scopeBad = true
		}
		if scopeBad {
			issues = append(issues, "applicability_scope_invalid")
		}
		if pyx.GetS(a, "scope") == "objects" {
			for _, r := range selected {
				if !containsStrLocal(pyx.ToStrList(pyx.Get(a, "objectIds")), pyx.GetS(r, "objectId")) {
					issues = append(issues, "work_scope_mismatch")
					break
				}
			}
		}
		allowed := map[pyx.RefKey]bool{}
		for _, e := range entities {
			inScope := pyx.GetS(a, "scope") == "project" || containsStrLocal(pyx.ToStrList(pyx.Get(a, "objectIds")), pyx.GetS(e, "id"))
			if !inScope {
				for _, r := range selected {
					if containsStrLocal(pyx.ToStrList(pyx.Get(r, "entityIds")), pyx.GetS(e, "id")) {
						inScope = true
					}
				}
			}
			if inScope {
				for _, s := range pyx.GetL(e, "sourceRefs") {
					if sm, ok := s.(pyx.M); ok {
						allowed[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
					}
				}
			}
		}
		for _, r := range selected {
			for _, s := range append(pyx.GetL(r, "sourceRefs"), pyx.GetL(r, "technologyBasis")...) {
				if sm, ok := s.(pyx.M); ok {
					allowed[pyx.RefKey{FileID: pyx.GetS(sm, "fileId"), Page: pyx.Num(pyx.Get(sm, "page"))}] = true
				}
			}
		}
		if !coordinationBasis(pyx.GetL(a, "sourceRefs"), allowed, inventory) {
			issues = append(issues, "project_basis_unverified")
		}
		if pyx.GetS(a, "reason") == "" {
			issues = append(issues, "applicability_reason_missing")
		}
		decision := pyx.GetS(a, "decision")
		if (decision == "included" || decision == "assumed") && len(selected) == 0 {
			issues = append(issues, "work_row_missing")
		}
		if decision == "not_required" && len(pyx.GetL(a, "rowIds")) > 0 {
			issues = append(issues, "exclusion_conflicts_with_work")
		}
		if decision == "needs_clarification" && pyx.GetS(a, "needed") == "" {
			issues = append(issues, "specific_clarification_missing")
		}
		for _, i := range pyx.GetL(a, "requirementIds") {
			if registry[pyx.Str(i)] == nil {
				issues = append(issues, "assignment_unknown")
			}
		}
		if decision == "not_required" {
			for _, i := range pyx.GetL(a, "requirementIds") {
				if pyx.GetS(registry[pyx.Str(i)], "status") != "excluded" {
					issues = append(issues, "assigned_work_cannot_be_discarded")
				}
			}
		}
		actual := map[string]bool{}
		for _, r := range selected {
			if calc := calculated[pyx.GetS(r, "id")]; calc != nil {
				for _, id := range pyx.GetL(pyx.GetM(calc, "draftCalculation"), "assumptionIds") {
					actual[pyx.Str(id)] = true
				}
			}
		}
		if decision == "assumed" {
			assumptionIDs := pyx.ToStrList(pyx.Get(a, "assumptionIds"))
			subset := len(assumptionIDs) > 0
			for _, id := range assumptionIDs {
				if !actual[id] {
					subset = false
				}
			}
			if !subset {
				issues = append(issues, "assumption_not_applied")
			}
		} else if len(pyx.GetL(a, "assumptionIds")) > 0 {
			issues = append(issues, "assumption_decision_mismatch")
		}
		if !coordinationReviewed(a, reviews, "ancillaryReviews") {
			issues = append(issues, "independent_applicability_pending")
		}
		item := pyx.DeepCopyM(a)
		if len(issues) > 0 {
			item["status"] = "needs_review"
		} else {
			item["status"] = decision
		}
		item["issues"] = pyx.SortedStrings(issues)
		item["blocksWholeProject"] = false
		checks = append(checks, item)
	}
	for _, aAny := range checks {
		a := aAny.(pyx.M)
		for _, bAny := range checks {
			b := bAny.(pyx.M)
			if canonjson.MustCanonical(b) == canonjson.MustCanonical(a) {
				continue
			}
			if pyx.GetS(a, "category") != pyx.GetS(b, "category") {
				continue
			}
			overlaps := pyx.GetS(a, "scope") == "project" || pyx.GetS(b, "scope") == "project"
			if !overlaps {
				for _, id := range pyx.GetL(a, "objectIds") {
					if containsStrLocal(pyx.ToStrList(pyx.Get(b, "objectIds")), pyx.Str(id)) {
						overlaps = true
					}
				}
			}
			if overlaps && (pyx.GetS(a, "decision") == "not_required") != (pyx.GetS(b, "decision") == "not_required") {
				a["issues"] = pyx.SortedStrings(append(pyx.ToStrList(pyx.Get(a, "issues")), "conflicting_applicability"))
				a["status"] = "needs_review"
			}
		}
	}
	objectsSet := map[string]bool{}
	for _, r := range raw {
		if e := facts[pyx.GetS(r, "objectId")]; e != nil && !coordinationControl[pyx.GetS(e, "kind")] {
			objectsSet[pyx.GetS(r, "objectId")] = true
		}
	}
	objects := sortedKeys(objectsSet)
	categories := pyx.L{}
	for _, c := range AncillaryCategories {
		var decisions []pyx.M
		for _, a := range checks {
			am := a.(pyx.M)
			if pyx.GetS(am, "category") == c {
				decisions = append(decisions, am)
			}
		}
		scoped := map[string]bool{}
		for _, a := range decisions {
			for _, id := range pyx.GetL(a, "objectIds") {
				scoped[pyx.Str(id)] = true
			}
		}
		missing := []string{}
		projectCovered := false
		for _, a := range decisions {
			if pyx.GetS(a, "scope") == "project" && pyx.GetS(a, "status") != "needs_review" {
				projectCovered = true
			}
		}
		if !projectCovered {
			for _, id := range objects {
				if !scoped[id] {
					missing = append(missing, id)
				}
			}
		}
		status := "not_reviewed"
		if len(decisions) > 0 {
			anyReview := false
			for _, a := range decisions {
				if pyx.GetS(a, "status") == "needs_review" {
					anyReview = true
				}
			}
			switch {
			case anyReview:
				status = "needs_review"
			case len(missing) > 0:
				status = "partial_scope"
			default:
				status = "checked"
			}
		}
		ids := []string{}
		for _, a := range decisions {
			ids = append(ids, pyx.GetS(a, "id"))
		}
		categories = append(categories, pyx.M{"category": c, "status": status, "checkIds": toAnyList(ids),
			"unreviewedObjectIds": toAnyList(missing)})
	}
	return pyx.M{"version": pyx.GetS(AncillaryPolicy, "version"),
		"proposals": pyx.DeepCopy(pyx.Get(output, "ancillaryChecks")), "checks": checks,
		"categories": categories, "newModelCalls": 0, "automaticWorkRowsAdded": 0, "blocksWholeProject": false}
}

// MergeAux — порт merge_aux().
func MergeAux(old pyx.M, fresh pyx.M, removed map[string]bool, allowed map[string]bool, allowExisting bool) {
	known := map[string]bool{}
	for id := range allowed {
		known[id] = true
	}
	if allowExisting {
		for _, r := range CoordinationRows(old) {
			known[pyx.GetS(r, "id")] = true
		}
	}
	for _, field := range []string{"sectionLinks", "ancillaryChecks"} {
		if !pyx.Has(old, field) && (fresh == nil || !pyx.Has(fresh, field)) {
			continue
		}
		kept := pyx.L{}
		for _, itemAny := range pyx.GetL(old, field) {
			item, ok := itemAny.(pyx.M)
			if !ok {
				continue
			}
			var ids []string
			if field == "sectionLinks" {
				ids = CoordinationTargets(item)
			} else {
				ids = AncillaryTargets(item, old)
			}
			idSet := map[string]bool{}
			hit := false
			for _, id := range ids {
				idSet[id] = true
				if removed[id] {
					hit = true
				}
			}
			if hit {
				subset := true
				for id := range idSet {
					if !removed[id] {
						subset = false
					}
				}
				if !subset {
					panic(rb("coordination_shared_scope_changed"))
				}
				continue
			}
			kept = append(kept, pyx.DeepCopy(itemAny))
		}
		if fresh != nil {
			for _, itemAny := range pyx.GetL(fresh, field) {
				item, ok := itemAny.(pyx.M)
				if !ok {
					continue
				}
				var ids []string
				if field == "sectionLinks" {
					ids = CoordinationTargets(item)
				} else {
					ids = AncillaryTargets(item, old)
				}
				subsetKnown := true
				for _, id := range ids {
					if !known[id] {
						subsetKnown = false
					}
				}
				if !subsetKnown {
					panic(rb("coordination_delta_scope_invalid"))
				}
				var previous pyx.M
				for _, vAny := range kept {
					v := vAny.(pyx.M)
					if pyx.GetS(v, "id") == pyx.GetS(item, "id") {
						previous = v
					}
				}
				if previous != nil && canonjson.MustCanonical(previous) != canonjson.MustCanonical(item) {
					var prevIDs []string
					if field == "sectionLinks" {
						prevIDs = CoordinationTargets(previous)
					} else {
						prevIDs = AncillaryTargets(previous, old)
					}
					prevSet := map[string]bool{}
					for _, id := range prevIDs {
						prevSet[id] = true
					}
					subset := true
					for id := range prevSet {
						if !idSetContains(ids, id) {
							subset = false
						}
					}
					if !allowExisting || !subset {
						panic(rb("coordination_delta_identity_conflict"))
					}
					var nextKept pyx.L
					for _, vAny := range kept {
						if canonjson.MustCanonical(vAny) != canonjson.MustCanonical(previous) {
							nextKept = append(nextKept, vAny)
						}
					}
					kept = nextKept
					previous = nil
				}
				if previous == nil {
					kept = append(kept, pyx.DeepCopy(itemAny))
				}
			}
		}
		old[field] = kept
	}
}

func idSetContains(ids []string, s string) bool {
	for _, id := range ids {
		if id == s {
			return true
		}
	}
	return false
}

// ProposedPair — порт proposed_pair().
func ProposedPair(output pyx.M, a pyx.M, b pyx.M) bool {
	groups := pyx.GetL(output, "sectionLinks")
	for _, g := range groups {
		gm := g.(pyx.M)
		set := map[string]bool{}
		for _, t := range CoordinationTargets(gm) {
			set[t] = true
		}
		if set[pyx.GetS(a, "id")] && set[pyx.GetS(b, "id")] {
			return true
		}
	}
	var left, right []pyx.M
	for _, g := range groups {
		gm := g.(pyx.M)
		set := map[string]bool{}
		for _, t := range CoordinationTargets(gm) {
			set[t] = true
		}
		if set[pyx.GetS(a, "id")] {
			left = append(left, gm)
		}
		if set[pyx.GetS(b, "id")] {
			right = append(right, gm)
		}
	}
	for _, g := range left {
		for _, h := range right {
			if pyx.GetS(g, "canonicalEntityId") == pyx.GetS(h, "canonicalEntityId") &&
				pyx.GetS(g, "operationKey") == pyx.GetS(h, "operationKey") &&
				(pyx.GetS(g, "state") != pyx.GetS(h, "state") || pyx.GetS(g, "duration") != pyx.GetS(h, "duration")) {
				return true
			}
		}
	}
	return false
}

// sortedKeys — отсортированные ключи set'а.
func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// AncillaryRowCodes — порт ancillary_row_codes().
func AncillaryRowCodes(report pyx.M, coordination pyx.M) map[string][]string {
	owners := map[string]string{}
	if coordination != nil {
		for _, r := range pyx.GetL(coordination, "rows") {
			rm := r.(pyx.M)
			if pyx.GetS(rm, "role") == "reference" {
				owners[pyx.GetS(rm, "rowId")] = pyx.GetS(rm, "countedRowId")
			}
		}
	}
	affected := map[string][]string{}
	if report == nil {
		return affected
	}
	for _, aAny := range pyx.GetL(report, "checks") {
		a := aAny.(pyx.M)
		status := pyx.GetS(a, "status")
		if status != "needs_review" && status != "needs_clarification" {
			continue
		}
		for _, rid := range pyx.ToStrList(pyx.Get(a, "rowIds")) {
			affected[rid] = []string{"ancillary_applicability_pending"}
			if owner, ok := owners[rid]; ok {
				affected[owner] = []string{"ancillary_applicability_pending"}
			}
		}
	}
	return affected
}
