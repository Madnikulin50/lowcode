// Schema-расширение reader-ответа политикой source inventory.
package inventory

import (
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// Schema — порт source_inventory.schema: добавляет sheetInventory,
// sheetRegister и sectionNeeds в outputs reader-ответа.
func Schema(base pyx.M) pyx.M {
	s := pyx.DeepCopyM(base)
	text := pyx.M{"type": "string", "minLength": int64(1), "maxLength": int64(1500)}
	nullable := pyx.M{"type": []any{"string", "null"}, "maxLength": int64(400)}
	refs := pyx.M{"type": "array", "minItems": int64(1), "maxItems": int64(30),
		"items": pyx.M{"$ref": "#/$defs/sourceRef"}}
	objOf := func(fields pyx.M) pyx.M {
		required := pyx.L{}
		for k := range fields {
			required = append(required, k)
		}
		return pyx.M{"type": "object", "properties": fields, "required": required, "additionalProperties": false}
	}
	strEnum := func(values []string) pyx.M {
		items := pyx.L{}
		for _, v := range values {
			items = append(items, v)
		}
		return pyx.M{"type": "string", "enum": items}
	}
	sheet := objOf(pyx.M{
		"fileId":       text,
		"page":         pyx.M{"type": "integer", "minimum": int64(1)},
		"title":        nullable,
		"section":      strEnum(Sections),
		"documentCode": nullable,
		"sheetNumber":  nullable,
		"stage":        nullable,
		"date":         nullable,
		"revision":     nullable,
		"edition":      strEnum([]string{"current", "superseded", "unknown"}),
		"roles":        pyx.M{"type": "array", "minItems": int64(1), "maxItems": int64(6), "items": strEnum(Roles)},
		"sheetTypes":   pyx.M{"type": "array", "maxItems": int64(16), "items": strEnum(Types)},
		"suitability":  strEnum([]string{"full", "partial", "unreadable", "unknown"}),
		"reason":       text,
		"sourceRefs":   refs,
	})
	listed := objOf(pyx.M{
		"documentCode": nullable,
		"section":      strEnum(Sections),
		"sheetNumber":  text,
		"title":        nullable,
		"sourceRefs":   refs,
	})
	need := objOf(pyx.M{
		"section":    strEnum([]string{"KR", "IOS", "POR", "POS"}),
		"reason":     text,
		"sourceRefs": refs,
	})
	defs := pyx.GetM(s, "$defs")
	if defs == nil {
		panic("inventory.Schema: $defs missing; keys=" + pyx.Str(pyx.SortedKeys(s)))
	}
	readerResponse := pyx.GetM(defs, "readerResponse")
	if readerResponse == nil {
		panic("inventory.Schema: readerResponse missing")
	}
	out := pyx.GetM(readerResponse, "properties")
	if out == nil {
		panic("inventory.Schema: readerResponse.properties missing")
	}
	outputsObj := pyx.GetM(out, "outputs")
	if outputsObj == nil {
		panic("inventory.Schema: outputs missing")
	}
	outputs := pyx.GetM(outputsObj, "properties")
	if outputs == nil {
		panic("inventory.Schema: outputs.properties missing")
	}
	outputs["sheetInventory"] = pyx.M{"type": "array", "maxItems": int64(1000), "items": sheet}
	outputs["sheetRegister"] = pyx.M{"type": "array", "maxItems": int64(1000), "items": listed}
	outputs["sectionNeeds"] = pyx.M{"type": "array", "maxItems": int64(1000), "items": need}
	outputsObj["required"] = append(append(pyx.L{}, pyx.GetL(outputsObj, "required")...), "sheetInventory", "sheetRegister", "sectionNeeds")
	return s
}
