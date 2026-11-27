// Порт concise_specification.py: клиентское краткое ТЗ внутри ответа
// составителя. Плохое/отсутствующее повествование никогда не меняет
// количества и не блокирует выдачу ВОР.
package three

import (
	"regexp"
	"strings"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// ConciseSpecificationPolicy — порт POLICY.
var ConciseSpecificationPolicy = pyx.M{"version": "INZH-CONCISE-TZ-2026.11-06.1", "mode": "grounded_narrative"}

// ConciseSpecificationInstructions — порт INSTRUCTIONS.
const ConciseSpecificationInstructions = `
conciseSpecificationPolicy: в этом же ответе составителя подготовь
technicalSpecification — готовое краткое ТЗ для заказчика, а не выгрузку ВОР.
Пиши обычным русским текстом без Markdown, таблиц, ссылок, названий исходных
файлов, страниц, ID, кодов ошибок и рассказа о работе агентов.
subject — объект и цель работ. workGroups — связанные работы, обычно 8–15
содержательных групп; каждая title + короткий связный text, без повторения одной
операции в разных группах. requirements — существенные требования, условия,
ограничения и последовательность. acceptance — контроль и передача результата.
clarifications — только конкретные инженерные решения перед согласованием.
Ориентир обычного проекта — 2–4 страницы. Не сокращай ценой утраты работ,
областей, исключений, условий повторения, важных материалов и охранных требований;
для большого проекта увеличь объём. Не превращай архивный факт в новую работу.
Числовые объёмы в тексте не переписывай и не вычисляй: кабинет подставляет только
допустимые сохранённые количества. Проектные марки материалов и технические
параметры сохраняй точно; неизвестное не назначай. Нужные допущения называй явно.
Не включай юридические вопросы, диагностику, поиск источников и списки проверок
системы. Дополнительные проверки применимости не делай обязательными работами.
Обязательные нормативные связи ВОР проверяются прежним строгим порядком.
У каждого абзаца отдельно сохрани rowIds и sourceRefs для внутренней проверки;
источники не вставляй в text. Каждая строка rows должна быть охвачена хотя бы
одним абзацем (работы или существенные требования), материалы раскрывай при
связанных работах. Не придумывай основания. Если связное ТЗ пока невозможно,
верни technicalSpecification=null: это не блокирует расчёт.
При continuationScope верни null: краткое ТЗ старого полного состава нельзя
заменять текстом только по изменённым строкам. Читатель повторно не вызывается.
`

// ConciseSpecificationEnabled — порт enabled().
func ConciseSpecificationEnabled(manifest pyx.M) bool {
	pin := pyx.Get(manifest, "conciseSpecificationPolicy")
	if pin == nil {
		return false
	}
	if canonjson.MustCanonical(pin) != canonjson.MustCanonical(ConciseSpecificationPolicy) {
		panic(rb("concise_specification_policy_invalid"))
	}
	return true
}

// ConciseSpecificationSchema — порт schema().
func ConciseSpecificationSchema(base pyx.M, role string) pyx.M {
	s := pyx.DeepCopyM(base)
	if role != "composer" {
		return s
	}
	objOf := func(keys []string, props pyx.M) pyx.M {
		required := pyx.L{}
		for _, k := range keys {
			required = append(required, k)
		}
		return pyx.M{"type": "object", "properties": props, "required": required, "additionalProperties": false}
	}
	text := pyx.M{"type": "string", "minLength": int64(1), "maxLength": int64(1200)}
	paragraph := objOf([]string{"text", "rowIds", "sourceRefs"}, pyx.M{
		"text":   text,
		"rowIds": pyx.M{"type": "array", "maxItems": int64(1000), "items": pyx.M{"type": "string"}},
		"sourceRefs": pyx.M{"type": "array", "minItems": int64(1), "maxItems": int64(100),
			"items": pyx.M{"$ref": "#/$defs/sourceRef"}},
	})
	group := pyx.DeepCopyM(paragraph)
	pyx.GetM(group, "properties")["title"] = pyx.M{"type": "string", "minLength": int64(1), "maxLength": int64(150)}
	group["required"] = append(pyx.GetL(group, "required"), "title")
	content := objOf([]string{"subject", "workGroups", "requirements", "acceptance", "clarifications"}, pyx.M{
		"subject":        paragraph,
		"workGroups":     pyx.M{"type": "array", "minItems": int64(1), "maxItems": int64(40), "items": group},
		"requirements":   pyx.M{"type": "array", "maxItems": int64(30), "items": paragraph},
		"acceptance":     pyx.M{"type": "array", "maxItems": int64(10), "items": paragraph},
		"clarifications": pyx.M{"type": "array", "maxItems": int64(20), "items": paragraph},
	})
	out := pyx.GetM(pyx.GetM(pyx.GetM(s, "$defs"), "composerResponse"), "properties")
	outputs := pyx.GetM(out, "outputs")
	pyx.GetM(outputs, "properties")["technicalSpecification"] = pyx.M{"anyOf": pyx.L{content, pyx.M{"type": "null"}}}
	outputs["required"] = append(pyx.GetL(outputs, "required"), "technicalSpecification")
	return s
}

var specServiceTextRe = regexp.MustCompile(`(?i)https?://|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-|three_agent_|executor_|^\s*#{1,6}\s|[\x00-\x08\x0b\x0c\x0e-\x1f]`)

// SpecReport — порт report(): независимый publishing guard без RuleBlock.
func SpecReport(content any, rows []pyx.M, pages pyx.L) pyx.M {
	unavailable := func(code string) pyx.M {
		return pyx.M{"version": pyx.Get(ConciseSpecificationPolicy, "version"), "status": "unavailable",
			"reason": code, "content": nil}
	}
	if content == nil {
		return unavailable("not_prepared")
	}
	cm, ok := content.(pyx.M)
	if !ok || !sameKeySetSpec(cm, []string{"subject", "workGroups", "requirements", "acceptance", "clarifications"}) {
		return unavailable("invalid_shape")
	}
	paragraphs := []pyx.M{}
	if subject, ok := pyx.Get(cm, "subject").(pyx.M); ok {
		paragraphs = append(paragraphs, subject)
	} else {
		return unavailable("invalid_shape")
	}
	for _, spec := range [][3]any{{"workGroups", 1, 40}, {"requirements", 0, 30}, {"acceptance", 0, 10}, {"clarifications", 0, 20}} {
		key := spec[0].(string)
		items, ok := pyx.Get(cm, key).(pyx.L)
		if !ok || len(items) < spec[1].(int) || len(items) > spec[2].(int) {
			return unavailable("invalid_shape")
		}
		for _, item := range items {
			im, ok := item.(pyx.M)
			if !ok {
				return unavailable("invalid_shape")
			}
			paragraphs = append(paragraphs, im)
		}
	}
	for _, g := range pyx.GetL(cm, "workGroups") {
		gm, ok := g.(pyx.M)
		if !ok {
			return unavailable("invalid_shape")
		}
		if _, ok := gm["title"].(string); !ok {
			return unavailable("invalid_shape")
		}
	}
	known := map[string]bool{}
	required := map[string]bool{}
	for _, r := range rows {
		known[pyx.GetS(r, "id")] = true
		kind := pyx.GetS(r, "kind")
		if kind == "" || kind == "work" {
			required[pyx.GetS(r, "id")] = true
		}
	}
	allowed := map[pyx.RefKey]bool{}
	for _, p := range pages {
		if pm, ok := p.(pyx.M); ok {
			allowed[pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}] = true
		}
	}
	covered := map[string]bool{}
	chars := 0
	for _, p := range paragraphs {
		keys := map[string]bool{}
		for k := range p {
			keys[k] = true
		}
		if !keys["text"] || !keys["rowIds"] || !keys["sourceRefs"] {
			return unavailable("invalid_shape")
		}
		for k := range keys {
			if k != "text" && k != "title" && k != "rowIds" && k != "sourceRefs" {
				return unavailable("invalid_shape")
			}
		}
		for _, field := range [][2]any{{"text", 1200}, {"title", 150}} {
			name := field[0].(string)
			if !keys[name] && name == "title" {
				continue
			}
			text, ok := p[name].(string)
			if !ok || strings.TrimSpace(text) == "" || len(text) > field[1].(int) {
				return unavailable("invalid_text")
			}
			if specServiceTextRe.MatchString(text) {
				return unavailable("service_text")
			}
			chars += len(text)
		}
		ids, ok := p["rowIds"].(pyx.L)
		if !ok || len(ids) > 1000 {
			return unavailable("foreign_row")
		}
		for _, id := range ids {
			s, ok := id.(string)
			if !ok || !known[s] {
				return unavailable("foreign_row")
			}
		}
		refs, ok := p["sourceRefs"].(pyx.L)
		if !ok || len(refs) < 1 || len(refs) > 100 {
			return unavailable("foreign_source")
		}
		for _, r := range refs {
			rm, ok := r.(pyx.M)
			if !ok {
				return unavailable("foreign_source")
			}
			if _, ok := rm["fileId"].(string); !ok || !strictPosInt(rm["page"]) ||
				!allowed[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
				return unavailable("foreign_source")
			}
		}
		for _, id := range ids {
			covered[pyx.Str(id)] = true
		}
	}
	if chars > 30000 {
		return unavailable("too_long")
	}
	for id := range required {
		if !covered[id] {
			return unavailable("work_coverage_gap")
		}
	}
	return pyx.M{"version": pyx.Get(ConciseSpecificationPolicy, "version"), "status": "ready",
		"reason": nil, "content": pyx.DeepCopy(cm)}
}

func sameKeySetSpec(m pyx.M, keys []string) bool {
	if len(m) != len(keys) {
		return false
	}
	for _, k := range keys {
		if _, ok := m[k]; !ok {
			return false
		}
	}
	return true
}

// SpecAttach — порт attach().
func SpecAttach(result pyx.M, manifest pyx.M, output pyx.M) {
	if !ConciseSpecificationEnabled(manifest) {
		return
	}
	rows := []pyx.M{}
	for _, pair := range [][2]string{{"rows", "work"}, {"materials", "material"}} {
		for _, r := range pyx.GetL(output, pair[0]) {
			if rm, ok := r.(pyx.M); ok {
				row := pyx.M{}
				for k, v := range rm {
					row[k] = v
				}
				row["kind"] = pair[1]
				rows = append(rows, row)
			}
		}
	}
	proof := pyx.GetM(result, "cabinetProof")
	content := pyx.Get(output, "technicalSpecification")
	proof["technicalSpecification"] = pyx.DeepCopy(content)
	result["technicalSpecification"] = SpecReport(content, rows, pyx.GetL(proof, "pages"))
}

// PublishingReply — порт publishing_reply(): отбрасывает только непригодное
// повествование в производном ответе, никогда — сырой ответ.
func PublishingReply(role string, wire pyx.M, context pyx.M) (pyx.M, pyx.M) {
	if role != "composer" || pyx.Get(context, "conciseSpecificationPolicy") == nil {
		return wire, nil
	}
	out := pyx.GetM(wire, "outputs")
	if out == nil {
		return wire, nil
	}
	for _, k := range []string{"rows", "materials"} {
		items, ok := pyx.Get(out, k).(pyx.L)
		if !ok {
			return wire, nil
		}
		for _, r := range items {
			rm, ok := r.(pyx.M)
			if !ok {
				return wire, nil
			}
			if _, ok := rm["id"].(string); !ok {
				return wire, nil
			}
		}
	}
	value := pyx.Get(out, "technicalSpecification")
	if value == nil && pyx.Has(out, "technicalSpecification") {
		return wire, nil
	}
	rows := []pyx.M{}
	for _, pair := range [][2]string{{"rows", "work"}, {"materials", "material"}} {
		for _, r := range pyx.GetL(out, pair[0]) {
			rm := r.(pyx.M)
			row := pyx.M{}
			for k, v := range rm {
				row[k] = v
			}
			row["kind"] = pair[1]
			rows = append(rows, row)
		}
	}
	checked := SpecReport(value, rows, pyx.GetL(context, "knownPages"))
	reason := pyx.Get(checked, "reason")
	if pyx.GetS(checked, "status") == "ready" {
		base := ConciseSpecificationSchema(ResponseSchema("composer"), "composer")
		definition := pyx.GetM(pyx.GetM(pyx.GetM(pyx.GetM(base, "$defs"), "composerResponse"), "properties"), "outputs")
		def := pyx.GetM(pyx.GetM(definition, "properties"), "technicalSpecification")
		probe := pyx.M{}
		for k, v := range def {
			probe[k] = v
		}
		probe["$defs"] = pyx.Get(base, "$defs")
		if err := validateAgainstSchema(probe, value); err == nil {
			return wire, nil
		}
		reason = "narrative_schema_invalid"
	}
	result := pyx.DeepCopyM(wire)
	pyx.GetM(result, "outputs")["technicalSpecification"] = nil
	return result, pyx.M{"status": "unavailable", "reason": reason,
		"rawNarrativeSha256": Digest(value), "vorChanged": false}
}
