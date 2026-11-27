package vor

import (
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/inventory"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

func pagesOf(refs pyx.L) map[pyx.RefKey]bool {
	out := map[pyx.RefKey]bool{}
	for _, r := range refs {
		if rm, ok := r.(pyx.M); ok {
			out[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	return out
}

// NewRuleBlock — экспорт конструктора для schema-валидаций.
func NewRuleBlock(code string) *contracts.RuleBlock { return contracts.NewBlock(code) }

// SchemaExtensions — порт schema()-функций политик: добавляют поля в каноническую
// схему ответа роли. Применяются до валидации и provider schema.
func SchemaExtensions(canonical pyx.M, role string, context pyx.M) pyx.M {
	if context != nil && pyx.Get(context, "projectQuantityPolicy") != nil {
		canonical = projectQuantitiesSchema(canonical, role)
	}
	if context != nil && pyx.Get(context, "quantityAccountingPolicy") != nil {
		canonical = quantityAccountingSchema(canonical, role)
	}
	section, ancillary := CoordinationPolicies(context)
	if section || ancillary {
		canonical = CoordinationSchema(canonical, role, section, ancillary)
	}
	if role == "reader" && context != nil && pyx.Get(context, "sourceInventoryPolicy") != nil {
		if canonjson.MustCanonical(pyx.Get(context, "sourceInventoryPolicy")) != canonjson.MustCanonical(inventory.Policy) {
			panic(NewRuleBlock("source_inventory_policy_invalid"))
		}
		canonical = inventory.Schema(canonical)
	}
	return canonical
}

// projectQuantitiesSchema — порт project_quantities.schema.
func projectQuantitiesSchema(canonical pyx.M, role string) pyx.M {
	result := pyx.DeepCopyM(canonical)
	if role != "reader" {
		return result
	}
	defs := pyx.GetM(result, "$defs")
	entity := pyx.GetM(defs, "entity")
	if entity == nil {
		return result
	}
	props := pyx.GetM(entity, "properties")
	props["quantitySubject"] = pyx.M{"type": []any{"string", nil},
		"enum": []any{"work", "material", "unknown", nil}}
	entity["required"] = append(append(pyx.L{}, pyx.GetL(entity, "required")...), "quantitySubject")
	return result
}

// quantityAccountingSchema — порт quantity_accounting.schema.
func quantityAccountingSchema(canonical pyx.M, role string) pyx.M {
	s := pyx.DeepCopyM(canonical)
	if role != "composer" && role != "reviewer" {
		return s
	}
	text := pyx.M{"type": "string", "minLength": int64(1), "maxLength": int64(1500)}
	ids := pyx.M{"type": "array", "maxItems": int64(1000), "items": text}
	refs := pyx.M{"type": "array", "minItems": int64(1), "maxItems": int64(200),
		"items": pyx.M{"$ref": "#/$defs/sourceRef"}}
	objOf := func(p pyx.M) pyx.M {
		required := pyx.L{}
		for k := range p {
			required = append(required, k)
		}
		return pyx.M{"type": "object", "properties": p, "required": required, "additionalProperties": false}
	}
	accounting := objOf(pyx.M{
		"mode":            pyx.M{"type": "string", "enum": pyx.L{"parent", "components", "component"}},
		"parentRowId":     pyx.M{"type": []any{"string", "null"}},
		"componentRowIds": ids,
		"reason":          text,
		"sourceRefs":      refs,
	})
	defs := pyx.GetM(s, "$defs")
	if role == "reviewer" {
		reviewerResponse := pyx.GetM(defs, "reviewerResponse")
		out := pyx.GetM(reviewerResponse, "properties")
		outputsObj := pyx.GetM(out, "outputs")
		outputs := pyx.GetM(outputsObj, "properties")
		outputs["projectQuantityChecks"] = pyx.M{"type": "array", "maxItems": int64(2000),
			"items": objOf(pyx.M{
				"entityId":  text,
				"field":     text,
				"verdict":   pyx.M{"type": "string", "enum": pyx.L{"pass", "needs_review", "reject"}},
				"checkedSourceRefs": pyx.M{"type": "array", "minItems": int64(0), "maxItems": int64(200),
					"items": pyx.M{"$ref": "#/$defs/sourceRef"}},
				"reason": text,
			})}
		outputsObj["required"] = append(append(pyx.L{}, pyx.GetL(outputsObj, "required")...), "projectQuantityChecks")
		return s
	}
	if row := pyx.GetM(defs, "row"); row != nil {
		props := pyx.GetM(row, "properties")
		props["quantityAccounting"] = pyx.M{"anyOf": pyx.L{accounting, pyx.M{"type": nil}}}
		row["required"] = append(append(pyx.L{}, pyx.GetL(row, "required")...), "quantityAccounting")
	}
	composerResponse := pyx.GetM(defs, "composerResponse")
	out := pyx.GetM(composerResponse, "properties")
	outputsObj := pyx.GetM(out, "outputs")
	outputs := pyx.GetM(outputsObj, "properties")
	outputs["projectQuantityDecisions"] = pyx.M{"type": "array", "maxItems": int64(2000),
		"items": objOf(pyx.M{
			"entityId": text,
			"field":    text,
			"decision": pyx.M{"type": "string", "enum": pyx.L{"assigned", "reference", "excluded", "needs_binding"}},
			"rowIds":   ids,
			"reason":   text,
			"sourceRefs": refs,
		})}
	outputsObj["required"] = append(append(pyx.L{}, pyx.GetL(outputsObj, "required")...), "projectQuantityDecisions")
	return s
}

// ValidateAccountingReply — порт quantity_accounting.validate (reviewer scope).
func ValidateAccountingReply(role string, reply pyx.M, context pyx.M) {
	if role != "reviewer" || pyx.Get(context, "quantityAccountingPolicy") == nil {
		return
	}
	allowed := map[[2]string]bool{}
	for _, d := range pyx.GetL(context, "projectQuantityDecisionContext") {
		dm, _ := d.(pyx.M)
		if dm != nil {
			allowed[[2]string{pyx.GetS(dm, "entityId"), pyx.GetS(dm, "field")}] = true
		}
	}
	originals := pagesOf(pyx.GetL(context, "originalPages"))
	seen := map[[2]string]bool{}
	for _, c := range pyx.GetL(pyx.GetM(reply, "outputs"), "projectQuantityChecks") {
		cm, _ := c.(pyx.M)
		if cm == nil {
			continue
		}
		key := [2]string{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}
		if !allowed[key] || seen[key] || !pyx.Subset(pagesOf(pyx.GetL(cm, "checkedSourceRefs")), originals) {
			panic(NewRuleBlock("quantity_decision_review_scope_invalid"))
		}
		seen[key] = true
	}
}
