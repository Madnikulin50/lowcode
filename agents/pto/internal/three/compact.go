// Порт compact_responses.py (three-agent путь): обратимые ссылки на источники
// и адаптивный бюджет ответа. Никакого вывода инженерных фактов.
package three

import (
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
)

// CompactResponsesPolicy — порт POLICY.
var CompactResponsesPolicy = pyx.M{"version": "INZH-COMPACT-RESPONSES-2026.10-28.1", "enabled": true}

// CompactEnabled — порт enabled().
func CompactEnabled(manifest pyx.M) bool {
	p := pyx.Get(manifest, "compactResponsesPolicy")
	if p == nil {
		return false
	}
	if canonjson.MustCanonical(p) != canonjson.MustCanonical(CompactResponsesPolicy) ||
		pyx.GetS(pyx.GetM(manifest, "kit"), "discipline") != "ОКН" {
		panic(rb("compact_response_policy_invalid"))
	}
	return true
}

// compactWalk — порт walk(): (путь, значение) по dict/list.
func compactWalk(v any, path []any, yield func([]any, any)) {
	yield(path, v)
	switch node := v.(type) {
	case pyx.M:
		for k, c := range node {
			compactWalk(c, append(append([]any{}, path...), k), yield)
		}
	case []any:
		for i, c := range node {
			compactWalk(c, append(append([]any{}, path...), int64(i)), yield)
		}
	}
}

// compactPointer — порт pointer() (JSON pointer).
func compactPointer(path []any) string {
	out := "/"
	for i, p := range path {
		if i > 0 {
			out += "/"
		}
		s := pyx.Str(p)
		s = replaceAll(s, "~", "~0")
		s = replaceAll(s, "/", "~1")
		out += s
	}
	return out
}

func replaceAll(s, old, new string) string {
	for {
		idx := indexOf(s, old)
		if idx < 0 {
			return s
		}
		s = s[:idx] + new + s[idx+len(old):]
	}
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// CompactCodec — порт codec_for(): таблицы sources/entities/rules + контракт.
type CompactCodec struct {
	Tables   map[string]map[string]any
	Order    map[string][]string
	Contract pyx.M
}

// CompactCodecFor — порт codec_for(context, phase).
func CompactCodecFor(context pyx.M, phase string) *CompactCodec {
	tables := map[string]map[string]any{"sources": {}, "entities": {}, "rules": {}}
	order := map[string][]string{"sources": {}, "entities": {}, "rules": {}}
	paths := map[string]pyx.L{"sources": {}, "entities": {}, "rules": {}}
	seen := map[string]map[string]bool{"sources": {}, "entities": {}, "rules": {}}
	add := func(kind string, value any, path []any, prefix string, maximum int) {
		h := Digest(value)
		if seen[kind][h] || len(tables[kind]) >= maximum {
			return
		}
		key := prefix + itoa2(len(tables[kind])+1)
		seen[kind][h] = true
		tables[kind][key] = pyx.DeepCopy(value)
		order[kind] = append(order[kind], key)
		paths[kind] = append(paths[kind], pyx.L{key, compactPointer(path)})
	}
	compactWalk(context, nil, func(path []any, value any) {
		vm, ok := value.(pyx.M)
		if !ok {
			return
		}
		keys := map[string]bool{}
		for k := range vm {
			keys[k] = true
		}
		if keys["fileId"] && keys["page"] && len(keys) <= 3 && (len(keys) == 2 || keys["region"]) {
			if _, ok := vm["fileId"].(string); ok && strictPosInt(vm["page"]) {
				add("sources", vm, path, "S", 800)
			}
		}
		if phase == "compare-b" || phase == "handoff" {
			need := []string{"id", "name", "kind", "unit", "values", "sourceRefs", "independentEntityIds", "note"}
			all := true
			for _, k := range need {
				if !keys[k] {
					all = false
				}
			}
			if all {
				if _, ok := vm["values"].(pyx.M); ok {
					add("entities", vm, path, "E", 500)
				}
			}
		}
	})
	for i, r := range pyx.GetL(pyx.GetM(context, "task"), "rules") {
		rm, _ := r.(pyx.M)
		if rm == nil {
			continue
		}
		add("rules", pyx.Get(rm, "id"), []any{"task", "rules", int64(i), "id"}, "R", 300)
	}
	contract := pyx.M{"version": pyx.Get(CompactResponsesPolicy, "version"),
		"sources": paths["sources"], "entities": paths["entities"], "rules": paths["rules"]}
	return &CompactCodec{Tables: tables, Order: order, Contract: contract}
}

// CompactBudget — порт budget().
func CompactBudget(phase string, pages, entities, rows, rules int) int64 {
	floor := map[string]int64{"reader": 32000, "composer": 24000, "reviewer": 16000, "inventory": 16000,
		"extractor-a": 32000, "independent-b": 32000, "compare-b": 24000, "handoff": 24000,
		"vor-agent": 24000, "chief": 16000}[phase]
	if floor == 0 {
		floor = 16000
	}
	perPage := int64(1600)
	if phase == "inventory" {
		perPage = 800
	}
	maxER := entities
	if rows > maxER {
		maxER = rows
	}
	demand := floor + int64(pages)*perPage + int64(maxER)*900 + int64(rules)*120
	rounded := ((demand + 1023) / 1024) * 1024
	if rounded > processing.MaxOutputTokens {
		return processing.MaxOutputTokens
	}
	return rounded
}

// CompactReplyContract — порт compact_reply_contract(): ссылки на источники в
// схеме ответа, инструкция и адаптивный бюджет. Возвращает таблицу sources.
func CompactReplyContract(body pyx.M, packet pyx.M, phase string) map[string]any {
	codec := CompactCodecFor(packet, phase)
	sources := map[string]any{}
	orderedKeys := []string{}
	for _, k := range codec.Order["sources"] {
		if vm, ok := codec.Tables["sources"][k].(pyx.M); ok && len(vm) == 3 {
			sources[k] = codec.Tables["sources"][k]
			orderedKeys = append(orderedKeys, k)
		}
	}
	if len(sources) > 0 {
		packet = pyx.DeepCopyM(packet)
		contractSources := pyx.L{}
		for _, entry := range pyx.GetL(codec.Contract, "sources") {
			em := entry.(pyx.L)
			if _, ok := sources[pyx.Str(em[0])]; ok {
				contractSources = append(contractSources, em)
			}
		}
		packet["compactResponseContract"] = pyx.M{"version": pyx.Get(codec.Contract, "version"),
			"sources": contractSources}
		userPart := pyx.GetL(body, "input")[1].(pyx.M)
		content := pyx.GetL(userPart, "content")
		content[0].(pyx.M)["text"] = canonjson.MustCanonical(packet)
		var widen func(value any) any
		widen = func(value any) any {
			if l, ok := value.(pyx.L); ok {
				out := pyx.L{}
				for _, v := range l {
					out = append(out, widen(v))
				}
				return out
			}
			vm, ok := value.(pyx.M)
			if !ok {
				return value
			}
			if pyx.GetS(vm, "type") == "object" && len(pyx.GetM(vm, "properties")) == 3 &&
				pyx.GetM(vm, "properties")["fileId"] != nil && pyx.GetM(vm, "properties")["page"] != nil &&
				pyx.GetM(vm, "properties")["region"] != nil {
				enum := pyx.L{}
				for _, k := range orderedKeys {
					enum = append(enum, k)
				}
				return pyx.M{"anyOf": pyx.L{
					pyx.M{"type": "object", "properties": pyx.M{"sourceRef": pyx.M{"type": "string", "enum": enum}},
						"required": pyx.L{"sourceRef"}, "additionalProperties": false},
					vm}}
			}
			out := pyx.M{}
			for k, v := range vm {
				out[k] = widen(v)
			}
			return out
		}
		text := pyx.GetM(body, "text")
		format := pyx.GetM(text, "format")
		format["schema"] = widen(pyx.Get(format, "schema"))
		system := pyx.GetL(body, "input")[0].(pyx.M)
		system["content"] = pyx.GetS(system, "content") + "\nНеизменный источник можно передать как {\"sourceRef\":\"S1\"} из compactResponseContract.sources. Это точное копирование источника, не утверждение его правильности. Изменения и неизвестные источники передавай полными объектами."
	}
	data := pyx.GetM(packet, "data")
	body["max_output_tokens"] = CompactBudget(phase, len(pyx.GetL(packet, "scopePages")),
		len(pyx.GetL(data, "entities")), len(pyx.GetL(data, "rows")), len(pyx.GetL(packet, "rules")))
	return sources
}

// ExpandSources — порт expand_sources(): развёртка ссылок до валидации.
func ExpandSources(value any, sources map[string]any) any {
	if l, ok := value.(pyx.L); ok {
		out := pyx.L{}
		for _, v := range l {
			out = append(out, ExpandSources(v, sources))
		}
		return out
	}
	if vm, ok := value.(pyx.M); ok {
		if ref, has := vm["sourceRef"]; has {
			if len(vm) != 1 {
				panic(ce("compact_source_reference_invalid", ""))
			}
			refStr, ok := ref.(string)
			if !ok {
				panic(ce("compact_source_reference_invalid", ""))
			}
			stored, ok := sources[refStr]
			if !ok {
				panic(ce("compact_source_reference_invalid", ""))
			}
			return pyx.DeepCopy(stored)
		}
		out := pyx.M{}
		for k, v := range vm {
			out[k] = ExpandSources(v, sources)
		}
		return out
	}
	return value
}

// configureOutputBudget — порт configure_output_budget(): новые reader/composer
// вызовы получают потолок роли; replay сохраняет оплаченный бюджет.
func configureOutputBudget(body pyx.M, role string, existing pyx.M) {
	ceiling := int64(0)
	switch role {
	case "reader":
		ceiling = processing.MaxReaderOutputTokens
	case "composer":
		ceiling = processing.MaxComposerOutputTokens
	}
	if ceiling == 0 {
		return
	}
	if existing == nil {
		body["max_output_tokens"] = ceiling
		return
	}
	metadata := pyx.GetM(existing, "response_json")
	audit := pyx.GetM(metadata, "contextAudit")
	maximum := pyx.Get(metadata, "maxOutputTokens")
	if maximum == nil {
		maximum = pyx.Get(audit, "requestMaxOutputTokens")
	}
	if maximum == nil {
		maximum = pyx.Get(body, "max_output_tokens")
	}
	maxInt := pyx.Num(maximum)
	if !pyx.IsNumber(maximum) || maxInt <= 0 || maxInt > ceiling {
		panic(rb("three_agent_saved_output_budget_invalid"))
	}
	body["max_output_tokens"] = maxInt
}
