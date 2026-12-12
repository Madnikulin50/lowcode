// Package three — порт three-agent backend: three_agent_contract,
// three_agent_execution, three_agent_pipeline и сателлитов (questions,
// inputs, delivery, partial, evidence, registry, composition, repair).
package three

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/madnikulin50/lowcode/agents/pto/assets"
	"github.com/madnikulin50/lowcode/agents/pto/internal/assumptions"
	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/inventory"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// ContractError — порт three_agent_contract.ContractError.
type ContractError struct {
	Code string
	Path string
}

func (e *ContractError) Error() string {
	if e.Path != "" {
		return e.Code + ": " + e.Path
	}
	return e.Code
}

func ce(code, path string) *ContractError { return &ContractError{Code: code, Path: path} }

var contractCache pyx.M

// LoadContract — порт load_contract (config/three-agent-contract.json из assets).
func LoadContract() pyx.M {
	if contractCache != nil {
		return contractCache
	}
	raw, err := assets.FS.ReadFile("config/three-agent-contract.json")
	if err != nil {
		panic(err)
	}
	v, err := canonjson.ParseCanonical(raw)
	if err != nil {
		panic(err)
	}
	contractCache = v.(pyx.M)
	return contractCache
}

// Digest — порт three_agent_contract.digest.
func Digest(value any) string { return canonjson.MustSha256(value) }

// ResponseSchema — порт response_schema.
func ResponseSchema(role string) pyx.M {
	contract := LoadContract()
	var profile pyx.M
	for _, r := range pyx.GetL(contract, "roles") {
		rm, _ := r.(pyx.M)
		if rm != nil && pyx.GetS(rm, "id") == role {
			profile = rm
		}
	}
	if profile == nil {
		panic(ce("unknown_role", ""))
	}
	schema := pyx.GetM(contract, "responseSchema")
	return pyx.M{"$schema": pyx.Get(schema, "$schema"), "$defs": pyx.DeepCopy(pyx.Get(schema, "$defs")),
		"$ref": "#/$defs/" + pyx.GetS(profile, "responseDefinition")}
}

// Instructions — порт instructions.
func Instructions(role string) string {
	contract := LoadContract()
	var profile pyx.M
	for _, r := range pyx.GetL(contract, "roles") {
		rm, _ := r.(pyx.M)
		if rm != nil && pyx.GetS(rm, "id") == role {
			profile = rm
		}
	}
	if profile == nil {
		panic(ce("unknown_role", ""))
	}
	parts := []string{}
	for _, s := range pyx.GetL(contract, "commonInstructions") {
		parts = append(parts, pyx.Str(s))
	}
	for _, s := range pyx.GetL(profile, "instructions") {
		parts = append(parts, pyx.Str(s))
	}
	switch role {
	case "composer":
		parts = append(parts, "Уточнение состава: в rows включай только физические объёмы работ. Денежные суммы и расходы в рублях (₽, руб) и заголовки/подытоги разделов не являются строками rows. Материалы из раздела МАТЕРИАЛЫ передавай в materials. В compositionScope поля objectIds и operationKeys всегда равны [objectId] и [operationKey] этой же строки. При наличии compositionGroup создавай строки только по фактам assignmentFacts текущей группы; не переноси работы из других разделов и групп. Поле ruleChecks всегда оставляй пустым массивом [] — проверка всех правил выполняется программой детерминированно, не пиши тексты проверок правил. Пиши предельно кратко: reason, note, workZoneReason, classificationReason — до 8 слов. В outputs.findings передавай ТОЛЬКО внешние нормативные или методические источники; факты из таблиц и страниц проекта в findings не копируй (findings=[]). Для прямого количества из таблицы используй operationChoice={id:\"OTHER-WORK\",method:\"MEASURED-QUANTITY\",reason:\"Количество из таблицы\",quantityParameterId:\"q\"}; при status=\"not_found\" в catalogueMatch пиши непустой reason.")
	case "reviewer":
		parts = append(parts, "Строгий формат проверки: rowChecks содержит каждую строку из rows ровно один раз с её точным id (никогда не id сущности и не row-N). В rowChecks.questionIds указывай только id открытых вопросов из unknowns; если их нет — пустой массив. entityChecks заполняй для каждой пары entityId/field из inputs строк, включая синтетические hydrated-сущности. Если значение подтверждено переданным оригиналом или записью parameterAnswers, ставь verdict=\"pass\" и переноси в checkedAnswers ТОЛЬКО ОДИН объект {questionId, revision} той записи parameterAnswers, которая относится именно к этому entityId (никогда не копируй в checkedAnswers все ответы подряд); не оставляй needs_review для подтверждённого значения. Поле ruleChecks всегда оставляй пустым массивом [] — любые нарушения правил указывай точечно через verdict=\"needs_review\" и краткую причину в rowChecks/entityChecks, а сводные ruleChecks заполняет программа. Все поля reason пиши предельно кратко — до 10 слов.")
	}
	return strings.Join(parts, "\n\n")
}

// RowContextSha256 — порт row_context_sha256.
func RowContextSha256(row pyx.M, dependencies pyx.M) (string, error) {
	required := map[string]bool{"ruleSet": true, "sourceHashes": true, "facts": true, "constraints": true,
		"answers": true, "approvals": true, "registry": true}
	if dependencies == nil {
		return "", ce("row_dependencies_incomplete", "")
	}
	for k := range required {
		if !pyx.Has(dependencies, k) {
			return "", ce("row_dependencies_incomplete", "")
		}
	}
	return Digest(pyx.M{"contractVersion": pyx.GetS(LoadContract(), "version"), "row": row, "dependencies": dependencies}), nil
}

func pagesOf(values pyx.L) map[pyx.RefKey]bool {
	out := map[pyx.RefKey]bool{}
	for _, r := range values {
		rm, _ := r.(pyx.M)
		if rm != nil {
			out[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] = true
		}
	}
	return out
}

func uniqueCheck(values []string, code string) error {
	seen := map[string]bool{}
	for _, v := range values {
		if seen[v] {
			return ce(code, "")
		}
		seen[v] = true
	}
	return nil
}

// entityValues — порт _values.
func entityValues(entity pyx.M) pyx.M {
	values := pyx.Get(entity, "values")
	if m, ok := values.(pyx.M); ok {
		return m
	}
	// Дубли полей: модель повторяет поле (типично «quantity»: null дважды).
	// Детерминированное слияние: конфликт двух НЕпустых РАЗНЫХ значений —
	// по-прежнему ошибка; идентичные/пустые дубли схлопываются (первый
	// непустый выигрывает). Паника на таких дублях блокировала весь
	// комплект после корректных ответов читателя (duplicate_entity_field).
	fields := []string{}
	out := pyx.M{}
	byField := map[string][]any{}
	order := []string{}
	for _, v := range pyx.ToList(values) {
		vm, _ := v.(pyx.M)
		if vm == nil {
			continue
		}
		f := pyx.GetS(vm, "field")
		if _, seen := byField[f]; !seen {
			order = append(order, f)
		}
		byField[f] = append(byField[f], pyx.Get(vm, "value"))
	}
	for _, f := range order {
		vals := byField[f]
		merged := vals[0]
		for _, v := range vals[1:] {
			if merged == nil {
				merged = v
				continue
			}
			if v == nil || pyx.Str(v) == pyx.Str(merged) {
				continue
			}
			panic(ce("duplicate_entity_field", f))
		}
		fields = append(fields, f)
		out[f] = merged
	}
	return out
}

// references — порт _references: все {fileId,page,region} dicts.
func references(value any) []pyx.M {
	var out []pyx.M
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case pyx.M:
			if len(t) == 3 && pyx.Has(t, "fileId") && pyx.Has(t, "page") && pyx.Has(t, "region") {
				out = append(out, t)
				return
			}
			for _, child := range t {
				walk(child)
			}
		case []any:
			for _, child := range t {
				walk(child)
			}
		}
	}
	walk(value)
	return out
}

var uuidRe = regexp.MustCompile(`^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
var foreignFileRe = regexp.MustCompile(`^[a-f0-9-]+$`)
var operationLabelRe = regexp.MustCompile(`^[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)+$`)

func asInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	}
	return 0, false
}

func setAtPath(root pyx.M, path []any, key string, value any) {
	var walk func(node any, depth int) any
	walk = func(node any, depth int) any {
		if depth >= len(path) {
			return node
		}
		switch p := path[depth].(type) {
		case string:
			m, ok := node.(pyx.M)
			if !ok {
				return node
			}
			if depth == len(path)-1 {
				if leaf, ok := m[p].(pyx.M); ok {
					leaf[key] = value
				}
				return node
			}
			m[p] = walk(m[p], depth+1)
			return node
		case int:
			l, ok := node.([]any)
			if !ok || p < 0 || p >= len(l) {
				return node
			}
			l[p] = walk(l[p], depth+1)
			return node
		}
		return node
	}
	walk(root, 0)
}

// RowBindings — порт three_agent_questions.bindings.
func RowBindings(row pyx.M) [][2]string {
	out := [][2]string{}
	for _, v := range pyx.GetL(row, "inputs") {
		vm, _ := v.(pyx.M)
		if vm != nil && pyx.GetS(vm, "valueSource") == "entity" {
			out = append(out, [2]string{pyx.GetS(vm, "entityId"), pyx.GetS(vm, "field")})
		}
	}
	chain := pyx.GetM(row, "calculationChain")
	for _, n := range pyx.GetL(chain, "nodes") {
		nm, _ := n.(pyx.M)
		if nm == nil {
			continue
		}
		for _, v := range pyx.GetL(nm, "inputs") {
			vm, _ := v.(pyx.M)
			if vm != nil && pyx.GetS(vm, "source") == "entity" {
				out = append(out, [2]string{pyx.GetS(vm, "entityId"), pyx.GetS(vm, "field")})
			}
		}
	}
	b := pyx.GetM(row, "projectQuantityBinding")
	if b != nil && pyx.GetS(b, "entityId") != "" {
		out = append(out, [2]string{pyx.GetS(b, "entityId"), pyx.GetS(b, "field")})
	}
	return out
}

func pathString(path []any) string {
	parts := []string{}
	for _, p := range path {
		parts = append(parts, fmt.Sprint(p))
	}
	return strings.Join(parts, "/")
}

// ReaderContextSources — порт reader_context_sources.
func ReaderContextSources(data pyx.M) pyx.L {
	out := pyx.L{}
	for _, item := range append(pyx.GetL(data, "entities"), pyx.GetL(data, "assignmentFacts")...) {
		im, _ := item.(pyx.M)
		if im == nil {
			continue
		}
		for _, r := range pyx.GetL(im, "sourceRefs") {
			out = append(out, pyx.DeepCopy(r))
		}
	}
	return out
}

// ReaderConflictSources — порт reader_conflict_sources.
func ReaderConflictSources(reply pyx.M, context pyx.M) pyx.L {
	originals := pagesOf(pyx.GetL(context, "originalPages"))
	trusted := pagesOf(pyx.GetL(context, "readerContextSourceRefs"))
	result := pyx.L{}
	for index, factAny := range pyx.GetL(pyx.GetM(reply, "outputs"), "assignmentFacts") {
		fact, _ := factAny.(pyx.M)
		if fact == nil {
			continue
		}
		refs := pyx.GetL(fact, "sourceRefs")
		pages := pagesOf(refs)
		overlap := false
		for p := range pages {
			if originals[p] {
				overlap = true
			}
		}
		subsetTrusted := true
		for p := range pages {
			if !originals[p] && !trusted[p] {
				subsetTrusted = false
			}
		}
		if pyx.GetS(fact, "kind") == "conflict" && overlap && subsetTrusted {
			for _, r := range refs {
				rm, _ := r.(pyx.M)
				if rm == nil {
					continue
				}
				k := pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}
				if !originals[k] {
					result = append(result, pyx.M{"factIndex": index, "sourceRef": pyx.DeepCopy(rm),
						"origin": "saved_reader_context", "originalDeliveredThisCall": false})
				}
			}
		}
	}
	return result
}

// RecoverReaderOperationIntents — порт recover_reader_operation_intents.
func RecoverReaderOperationIntents(role string, reply pyx.M, context pyx.M) (pyx.M, pyx.M) {
	if role != "reader" {
		return reply, nil
	}
	// Валидация схемы выполняется вызывающим кодом до этого вызова.
	entities := map[string]bool{}
	for _, e := range append(pyx.GetL(context, "entities"), pyx.GetL(pyx.GetM(reply, "outputs"), "entities")...) {
		em, _ := e.(pyx.M)
		if em != nil {
			entities[pyx.GetS(em, "id")] = true
		}
	}
	rows := map[string]bool{}
	for _, r := range pyx.GetL(context, "rows") {
		rm, _ := r.(pyx.M)
		if rm != nil {
			rows[pyx.GetS(rm, "id")] = true
		}
	}
	result := reply
	resultCopied := false
	changes := pyx.L{}
	for index, qAny := range pyx.GetL(pyx.GetM(reply, "outputs"), "unknowns") {
		q, _ := qAny.(pyx.M)
		if q == nil {
			continue
		}
		var unknown []string
		for _, r := range pyx.GetL(q, "rowIds") {
			if !rows[pyx.Str(r)] {
				unknown = append(unknown, pyx.Str(r))
			}
		}
		if len(unknown) == 0 || !entities[pyx.GetS(q, "objectId")] {
			continue
		}
		bad := false
		for _, r := range unknown {
			if !operationLabelRe.MatchString(r) {
				bad = true
			}
		}
		if bad {
			continue
		}
		if !resultCopied {
			result = pyx.DeepCopyM(reply)
			resultCopied = true
		}
		target := pyx.GetL(pyx.GetM(result, "outputs"), "unknowns")[index].(pyx.M)
		kept := pyx.L{}
		for _, r := range pyx.GetL(q, "rowIds") {
			if rows[pyx.Str(r)] {
				kept = append(kept, r)
			}
		}
		target["rowIds"] = kept
		combined := pyx.L{}
		seen := map[string]bool{}
		for _, r := range pyx.GetL(q, "affectedRowsOrOperations") {
			if !seen[pyx.Str(r)] {
				seen[pyx.Str(r)] = true
				combined = append(combined, r)
			}
		}
		for _, r := range unknown {
			if !seen[r] {
				seen[r] = true
				combined = append(combined, r)
			}
		}
		target["affectedRowsOrOperations"] = combined
		changes = append(changes, pyx.M{"questionId": pyx.Get(q, "id"), "originalRowIds": pyx.Get(q, "rowIds"),
			"operationLabels": unknown})
	}
	if len(changes) == 0 {
		return reply, nil
	}
	return result, pyx.M{"version": "reader_operation_intents_v1", "questions": changes}
}

// ---- JSON Schema ----

func validateAgainstSchema(schemaMap pyx.M, reply any) error {
	schemaCompiler := jsonschema.NewCompiler()
	raw := []byte(canonjson.MustCanonical(schemaMap))
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if err := schemaCompiler.AddResource("response.json", doc); err != nil {
		return err
	}
	schema, err := schemaCompiler.Compile("response.json")
	if err != nil {
		return err
	}
	instanceRaw := []byte(canonjson.MustCanonical(reply))
	instance, err := jsonschema.UnmarshalJSON(bytes.NewReader(instanceRaw))
	if err != nil {
		return err
	}
	return schema.Validate(instance)
}

// ValidateResponse — порт validate_response (базовый путь без необязательных
// политик; расширения подключаются по ключам контекста).
func ValidateResponse(role string, reply pyx.M, context pyx.M) pyx.M {
	deferredRows := map[string]bool{}
	unverifiedNorms := map[string]bool{}
	unboundFields := map[[2]string]bool{}
	canonical := ResponseSchema(role)
	// Политические расширения схемы (project quantities и др.) добавляются
	// вызывающим кодом через SchemaExtensions hook.
	canonical = applySchemaExtensions(canonical, role, context)
	if err := validateAgainstSchema(canonical, reply); err != nil {
		panic(ce("response_schema_invalid", schemaDetail(err)))
	}
	vor.ValidateAccountingReply(role, reply, context)
	vor.ValidateCoordinationReply(role, reply, context)
	if pyx.Get(context, "oknAutonomyPolicy") != nil {
		ValidateAutonomy(role, reply, context)
	}
	if pyx.Get(context, "normativeSources") != nil {
		unverifiedNorms = ValidateNormative(role, reply, context)
	}
	if pyx.Get(context, "sourceInventoryPolicy") != nil && role == "reader" {
		ValidateInventoryReply(reply, context)
	}
	if pyx.GetS(reply, "inputSnapshotSha256") != pyx.GetS(context, "inputSnapshotSha256") {
		panic(ce("input_snapshot_mismatch", ""))
	}
	if pyx.GetS(reply, "partId") != pyx.GetS(context, "partId") {
		panic(ce("part_mismatch", ""))
	}
	known := pagesOf(pyx.GetL(context, "knownPages"))
	originals := pagesOf(pyx.GetL(context, "originalPages"))
	scope := pagesOf(pyx.GetL(context, "scopePages"))
	if !pyx.Subset(originals, known) || !pyx.Subset(scope, known) {
		panic(ce("request_page_index_invalid", ""))
	}
	out := pyx.GetM(reply, "outputs")
	if out == nil {
		panic(ce("response_schema_invalid", "outputs"))
	}
	for _, r := range references(out) {
		if !known[pyx.RefKey{FileID: pyx.GetS(r, "fileId"), Page: pyx.Num(pyx.Get(r, "page"))}] {
			panic(ce("source_page_unknown", ""))
		}
	}
	checks := pyx.GetL(out, "ruleChecks")
	checkIDs := []string{}
	for _, c := range checks {
		checkIDs = append(checkIDs, pyx.GetS(c.(pyx.M), "ruleId"))
	}
	if err := uniqueCheck(checkIDs, "duplicate_rule_check"); err != nil {
		panic(err)
	}
	required := map[string]bool{}
	for _, id := range pyx.GetL(context, "requiredRuleIds") {
		required[pyx.Str(id)] = true
	}
	got := map[string]bool{}
	for _, id := range checkIDs {
		got[id] = true
	}
	if len(got) != len(required) {
		panic(ce("rule_check_coverage_mismatch", ""))
	}
	for id := range required {
		if !got[id] {
			panic(ce("rule_check_coverage_mismatch", ""))
		}
	}
	questionIDs := []string{}
	for _, q := range pyx.GetL(out, "unknowns") {
		questionIDs = append(questionIDs, pyx.GetS(q.(pyx.M), "id"))
	}
	if err := uniqueCheck(questionIDs, "duplicate_question_id"); err != nil {
		panic(err)
	}
	entities := map[string]pyx.M{}
	for _, e := range pyx.GetL(context, "entities") {
		em, _ := e.(pyx.M)
		if em != nil {
			id := pyx.GetS(em, "id")
			if _, dup := entities[id]; dup {
				panic(ce("request_entity_identity_conflict", ""))
			}
			entities[id] = em
		}
	}
	questionEntities := map[string]pyx.M{}
	for k, v := range entities {
		questionEntities[k] = v
	}
	if role == "reader" {
		for _, e := range pyx.GetL(out, "entities") {
			em, _ := e.(pyx.M)
			if em != nil {
				questionEntities[pyx.GetS(em, "id")] = em
			}
		}
	}
	allowedRows := map[string]bool{}
	for _, r := range pyx.GetL(context, "rows") {
		if rm, ok := r.(pyx.M); ok {
			allowedRows[pyx.GetS(rm, "id")] = true
		}
	}
	if role == "composer" {
		for _, r := range append(pyx.GetL(out, "rows"), pyx.GetL(out, "materials")...) {
			if rm, ok := r.(pyx.M); ok {
				allowedRows[pyx.GetS(rm, "id")] = true
			}
		}
	}
	for _, qAny := range pyx.GetL(out, "unknowns") {
		q := qAny.(pyx.M)
		for _, r := range pyx.GetL(q, "rowIds") {
			if !allowedRows[pyx.Str(r)] {
				panic(ce("question_row_unknown", ""))
			}
		}
		for _, b := range pyx.GetL(q, "parameterBindings") {
			bm := b.(pyx.M)
			entity := questionEntities[pyx.GetS(bm, "entityId")]
			if entity == nil {
				panic(ce("question_parameter_unknown", ""))
			}
			values := entityValues(entity)
			if !pyx.Has(values, pyx.GetS(bm, "field")) {
				panic(ce("question_parameter_unknown", ""))
			}
		}
	}
	for _, c := range checks {
		cm := c.(pyx.M)
		for _, r := range pyx.GetL(cm, "rowIds") {
			if !allowedRows[pyx.Str(r)] {
				panic(ce("rule_check_row_unknown", ""))
			}
		}
	}
	field := func(entityID, fieldName string, geometry bool) (pyx.M, any) {
		entity := entities[entityID]
		if entity == nil {
			panic(ce("entity_field_unknown", ""))
		}
		values := entityValues(entity)
		value, ok := values[fieldName]
		if !ok {
			panic(ce("entity_field_unknown", ""))
		}
		if geometry {
			switch pyx.GetS(entity, "kind") {
			case "project_quantity", "metadata", "document", "control_estimate", "quotation":
				panic(ce("non_measurement_as_geometry", ""))
			}
		}
		return entity, value
	}
	if role == "reader" || role == "reviewer" {
		coverage := pyx.GetL(out, "coverage")
		keys := []string{}
		for _, p := range coverage {
			pm := p.(pyx.M)
			keys = append(keys, pyx.GetS(pm, "fileId")+":"+pyx.Str(pyx.Get(pm, "page")))
		}
		if err := uniqueCheck(keys, "duplicate_coverage_page"); err != nil {
			panic(err)
		}
		if fmt.Sprint(len(coverage)) != "" && !samePages(pagesOf(coverage), scope) {
			panic(ce("part_coverage_mismatch", ""))
		}
		for _, p := range coverage {
			pm := p.(pyx.M)
			k := pyx.RefKey{FileID: pyx.GetS(pm, "fileId"), Page: pyx.Num(pyx.Get(pm, "page"))}
			if !originals[k] && pyx.GetS(pm, "status") != "unreadable" {
				panic(ce("page_not_delivered_as_original", ""))
			}
		}
	}
	if role == "reader" {
		entityIDs := []string{}
		for _, e := range pyx.GetL(out, "entities") {
			entityIDs = append(entityIDs, pyx.GetS(e.(pyx.M), "id"))
		}
		if err := uniqueCheck(entityIDs, "duplicate_entity_id"); err != nil {
			panic(err)
		}
		docIDs := []string{}
		for _, d := range pyx.GetL(out, "documents") {
			docIDs = append(docIDs, pyx.GetS(d.(pyx.M), "id"))
		}
		if err := uniqueCheck(docIDs, "duplicate_document_id"); err != nil {
			panic(err)
		}
		for _, e := range pyx.GetL(out, "entities") {
			em := e.(pyx.M)
			entityValues(em)
			if !pyx.Subset(pagesOf(pyx.GetL(em, "sourceRefs")), originals) {
				panic(ce("reader_fact_without_original", ""))
			}
		}
		for _, d := range pyx.GetL(out, "documents") {
			dm := d.(pyx.M)
			if len(pyx.GetL(dm, "sourceRefs")) == 0 || !pyx.Subset(pagesOf(pyx.GetL(dm, "sourceRefs")), originals) {
				panic(ce("reader_document_without_original", ""))
			}
		}
		trusted := pagesOf(pyx.GetL(context, "readerContextSourceRefs"))
		for index, itemAny := range pyx.GetL(out, "assignmentFacts") {
			item := itemAny.(pyx.M)
			pages := pagesOf(pyx.GetL(item, "sourceRefs"))
			overlap := false
			for p := range pages {
				if originals[p] {
					overlap = true
				}
			}
			subsetTrusted := true
			for p := range pages {
				if !originals[p] && !trusted[p] {
					subsetTrusted = false
				}
			}
			comparison := pyx.GetS(item, "kind") == "conflict" && overlap && subsetTrusted
			if len(pages) == 0 || (!pyx.Subset(pages, originals) && !comparison) {
				panic(ce("reader_document_without_original", fmt.Sprintf("outputs/assignmentFacts/%d/sourceRefs", index)))
			}
		}
	} else if role == "composer" {
		rows := append(pyx.GetL(out, "rows"), pyx.GetL(out, "materials")...)
		ids := []string{}
		for _, r := range rows {
			ids = append(ids, pyx.GetS(r.(pyx.M), "id"))
		}
		if err := uniqueCheck(ids, "duplicate_row_id"); err != nil {
			panic(err)
		}
		for _, rAny := range rows {
			r := rAny.(pyx.M)
			for _, ref := range pyx.GetL(r, "ruleRefs") {
				if !required[pyx.Str(ref)] {
					panic(ce("row_rule_unknown", ""))
				}
			}
			vars := []string{}
			for _, i := range pyx.GetL(r, "inputs") {
				vars = append(vars, pyx.GetS(i.(pyx.M), "variable"))
			}
			if err := uniqueCheck(vars, "duplicate_input_variable"); err != nil {
				panic(err)
			}
			for _, id := range pyx.GetL(r, "entityIds") {
				if entities[pyx.Str(id)] == nil {
					panic(ce("row_entity_unknown", ""))
				}
			}
			scopeM := pyx.GetM(r, "compositionScope")
			if scopeM != nil {
				for _, id := range append(pyx.GetL(scopeM, "zoneEntityIds"), pyx.GetL(scopeM, "technologyEntityIds")...) {
					if !containsString(pyx.ToStrList(pyx.Get(r, "entityIds")), pyx.Str(id)) {
						panic(ce("composition_context_unknown", ""))
					}
				}
				for _, b := range pyx.GetL(scopeM, "layerBindings") {
					bm := b.(pyx.M)
					if !containsString(pyx.ToStrList(pyx.Get(r, "entityIds")), pyx.GetS(bm, "entityId")) {
						panic(ce("composition_context_unknown", ""))
					}
					field(pyx.GetS(bm, "entityId"), pyx.GetS(bm, "field"), false)
				}
			}
			for _, itemAny := range pyx.GetL(r, "inputs") {
				item := itemAny.(pyx.M)
				if pyx.GetS(item, "valueSource") == "entity" {
					if !containsString(pyx.ToStrList(pyx.Get(r, "entityIds")), pyx.GetS(item, "entityId")) {
						panic(ce("row_input_provenance_missing", ""))
					}
					field(pyx.GetS(item, "entityId"), pyx.GetS(item, "field"), true)
				}
			}
			chain := pyx.GetM(r, "calculationChain")
			if chain != nil {
				if len(pyx.GetL(r, "inputs")) > 0 {
					panic(ce("chain_has_duplicate_direct_inputs", ""))
				}
				for _, node := range pyx.GetL(chain, "nodes") {
					for _, itemAny := range pyx.GetL(node.(pyx.M), "inputs") {
						item := itemAny.(pyx.M)
						if pyx.GetS(item, "source") == "entity" {
							if !containsString(pyx.ToStrList(pyx.Get(r, "entityIds")), pyx.GetS(item, "entityId")) {
								panic(ce("chain_input_provenance_missing", ""))
							}
							field(pyx.GetS(item, "entityId"), pyx.GetS(item, "field"), true)
						}
					}
				}
			}
			binding := pyx.Get(r, "projectQuantityBinding")
			if binding != nil {
				bm := binding.(pyx.M)
				entity, _ := field(pyx.GetS(bm, "entityId"), pyx.GetS(bm, "field"), false)
				if pyx.GetS(entity, "kind") != "project_quantity" {
					panic(ce("project_quantity_role_missing", ""))
				}
			}
		}
		for _, itemAny := range append(pyx.GetL(out, "formulaResearch"), pyx.GetL(out, "referencePlan")...) {
			item := itemAny.(pyx.M)
			idSet := map[string]bool{}
			for _, r := range rows {
				idSet[pyx.GetS(r.(pyx.M), "id")] = true
			}
			if !idSet[pyx.GetS(item, "rowId")] {
				panic(ce("row_reference_unknown", ""))
			}
		}
		findings := map[string]pyx.M{}
		for _, f := range pyx.GetL(out, "findings") {
			fm := f.(pyx.M)
			id := pyx.GetS(fm, "id")
			if _, dup := findings[id]; dup {
				panic(ce("duplicate_finding_id", ""))
			}
			findings[id] = fm
		}
		for _, f := range findings {
			idSet := map[string]bool{}
			for _, r := range rows {
				idSet[pyx.GetS(r.(pyx.M), "id")] = true
			}
			for _, r := range pyx.GetL(f, "rowIds") {
				if !idSet[pyx.Str(r)] {
					panic(ce("finding_row_unknown", ""))
				}
			}
			urls := map[string]bool{}
			for _, u := range pyx.GetL(context, "webSourceUrls") {
				urls[pyx.Str(u)] = true
			}
			// Находка со ссылкой на ДОКУМЕНТ («f1:1», «файл f1, страница 1») не
			// требует веб-чека: sourceType у findings — official/manufacturer/
			// supplier/other, веб-источников в схеме нет. Чек обязателен
			// только для реальных URL (http/https) — иначе любой finding
			// с documentPoint валил композитора с web_finding_without_receipt.
			src := strings.TrimSpace(pyx.GetS(f, "sourceUrl"))
			isURL := strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://")
			if isURL && !urls[src] {
				panic(ce("web_finding_without_receipt", ""))
			}
		}
		for _, researchAny := range pyx.GetL(out, "formulaResearch") {
			research := researchAny.(pyx.M)
			for _, evidence := range pyx.GetL(research, "evidence") {
				em := evidence.(pyx.M)
				if pyx.GetS(em, "kind") == "internet" {
					if findings[pyx.GetS(em, "findingId")] == nil {
						panic(ce("method_finding_unknown", ""))
					}
				}
				if pyx.GetS(em, "kind") == "project" {
					k := pyx.RefKey{FileID: pyx.GetS(em, "fileId"), Page: pyx.Num(pyx.Get(em, "page"))}
					if !known[k] {
						panic(ce("method_source_unknown", ""))
					}
				}
			}
		}
	} else {
		// reviewer
		findingChecks := pyx.GetL(out, "findingChecks")
		fcIDs := []string{}
		for _, c := range findingChecks {
			fcIDs = append(fcIDs, pyx.GetS(c.(pyx.M), "findingId"))
		}
		if err := uniqueCheck(fcIDs, "duplicate_finding_check"); err != nil {
			panic(err)
		}
		expectedFindings := map[string]bool{}
		for _, f := range pyx.GetL(context, "findings") {
			expectedFindings[pyx.GetS(f.(pyx.M), "id")] = true
		}
		gotF := map[string]bool{}
		for _, id := range fcIDs {
			gotF[id] = true
		}
		if len(gotF) != len(expectedFindings) {
			panic(ce("finding_check_coverage_mismatch", ""))
		}
		expectedHashes := pyx.GetM(context, "rowContextHashes")
		rowCheckIDs := []string{}
		for _, c := range pyx.GetL(out, "rowChecks") {
			rowCheckIDs = append(rowCheckIDs, pyx.GetS(c.(pyx.M), "rowId"))
		}
		if err := uniqueCheck(rowCheckIDs, "duplicate_row_check"); err != nil {
			panic(err)
		}
		gotRows := map[string]bool{}
		for _, id := range rowCheckIDs {
			gotRows[id] = true
		}
		rowsByID := map[string]pyx.M{}
		for _, r := range pyx.GetL(context, "rows") {
			if rm, ok := r.(pyx.M); ok {
				rowsByID[pyx.GetS(rm, "id")] = rm
			}
		}
		if len(gotRows) != len(expectedHashes) {
			panic(ce("row_check_coverage_mismatch", ""))
		}
		for id := range expectedHashes {
			if !gotRows[id] {
				panic(ce("row_check_coverage_mismatch", ""))
			}
		}
		entityChecks := map[[2]string]pyx.M{}
		for _, c := range pyx.GetL(out, "entityChecks") {
			cm := c.(pyx.M)
			entityChecks[[2]string{pyx.GetS(cm, "entityId"), pyx.GetS(cm, "field")}] = cm
		}
		approvedBindings := map[[2]string]bool{}
		for _, checkAny := range pyx.GetL(out, "rowChecks") {
			check := checkAny.(pyx.M)
			if pyx.GetS(check, "rowContextSha256") != pyx.GetS(expectedHashes, pyx.GetS(check, "rowId")) {
				panic(ce("row_context_mismatch", ""))
			}
			refs := pagesOf(pyx.GetL(check, "checkedSourceRefs"))
			if !pyx.Subset(refs, originals) {
				panic(ce("review_without_original", ""))
			}
			if pyx.GetS(check, "verdict") == "pass" {
				row := rowsByID[pyx.GetS(check, "rowId")]
				overlap := false
				for _, r := range pyx.GetL(row, "sourceRefs") {
					rm, _ := r.(pyx.M)
					if rm != nil && refs[pyx.RefKey{FileID: pyx.GetS(rm, "fileId"), Page: pyx.Num(pyx.Get(rm, "page"))}] {
						overlap = true
					}
				}
				if !overlap {
					// Проверка без связи со страницами строки не
					// доказательство — деградируем до needs_review
					// вместо потери всего прогона.
					if pyx.GetB(context, "deferUnknownReviewerInputs") {
						check["verdict"] = "needs_review"
						continue
					}
					panic(ce("review_source_unrelated_to_row", ""))
				}
				unknownInput := false
				for _, i := range pyx.GetL(row, "inputs") {
					if pyx.GetS(i.(pyx.M), "valueSource") == "unknown" {
						unknownInput = true
					}
				}
				chain := pyx.GetM(row, "calculationChain")
				for _, n := range pyx.GetL(chain, "nodes") {
					for _, i := range pyx.GetL(n.(pyx.M), "inputs") {
						if pyx.GetS(i.(pyx.M), "source") == "unknown" {
							unknownInput = true
						}
					}
				}
				if unknownInput {
					if pyx.Get(context, "deferUnknownReviewerInputs") != true {
						panic(ce("row_confirmation_with_unknown_input", ""))
					}
					deferredRows[pyx.GetS(check, "rowId")] = true
					continue
				}
				rowBindings := RowBindings(row)
				for _, b := range rowBindings {
					approvedBindings[b] = true
				}
				numericOK := true
				for _, b := range rowBindings {
					c := entityChecks[b]
					if pyx.GetS(c, "verdict") != "pass" {
						numericOK = false
						break
					}
				}
				if !numericOK {
					if pyx.GetB(context, "deferUnknownReviewerInputs") {
						check["verdict"] = "needs_review"
						continue
					}
					panic(ce("row_numeric_evidence_not_reviewed", pyx.GetS(check, "rowId")))
				}
			}
		}
		ecKeys := []string{}
		for _, c := range pyx.GetL(out, "entityChecks") {
			cm := c.(pyx.M)
			ecKeys = append(ecKeys, pyx.GetS(cm, "entityId")+":"+pyx.GetS(cm, "field"))
		}
		if err := uniqueCheck(ecKeys, "duplicate_entity_check"); err != nil {
			panic(err)
		}
		generalKeys := map[[2]string]bool{}
		for _, a := range pyx.GetL(context, "generalClarificationKeys") {
			if l, ok := a.([]any); ok && len(l) == 2 {
				generalKeys[[2]string{pyx.Str(l[0]), pyx.Str(l[1])}] = true
			}
		}
		parameterAnswers := []pyx.M{}
		for _, a := range pyx.GetL(context, "parameterAnswers") {
			if am, ok := a.(pyx.M); ok {
				parameterAnswers = append(parameterAnswers, am)
			}
		}
		entityChecksAll := pyx.GetL(out, "entityChecks")
		entityChecksKept := pyx.L{}
		droppedUnknownChecks := 0
		for _, checkAny := range entityChecksAll {
			check := checkAny.(pyx.M)
			// Recovery-фильтр должен был отбросить; страховка на уровне
			// валидации: проверка со ссылкой на несуществующую сущность/
			// поле (модель путает id вопроса с id сущности) удаляется.
			if ce_, okC := entities[pyx.GetS(check, "entityId")]; !okC {
				droppedUnknownChecks++
				continue
			} else {
				if _, okF := entityValues(ce_)[pyx.GetS(check, "field")]; !okF {
					droppedUnknownChecks++
					continue
				}
			}
			entityChecksKept = append(entityChecksKept, checkAny)
		}
		if droppedUnknownChecks > 0 {
			out["entityChecks"] = entityChecksKept
		}
		for _, checkAny := range entityChecksKept {
			check := checkAny.(pyx.M)
			entity, value := field(pyx.GetS(check, "entityId"), pyx.GetS(check, "field"), false)
			if rawRefs := pyx.GetL(check, "checkedSourceRefs"); len(rawRefs) > 1 {
				check["checkedSourceRefs"] = uniqueRefs(rawRefs)
			}
			refs := pagesOf(pyx.GetL(check, "checkedSourceRefs"))
			if !pyx.Subset(refs, originals) {
				panic(ce("review_without_original", ""))
			}
			answerKeys := [][2]string{}
			for _, a := range pyx.GetL(check, "checkedAnswers") {
				am := a.(pyx.M)
				answerKeys = append(answerKeys, [2]string{pyx.GetS(am, "questionId"), pyx.Str(pyx.Get(am, "revision"))})
			}
			seenA := map[[2]string]bool{}
			for _, k := range answerKeys {
				if seenA[k] {
					panic(ce("duplicate_answer_reference", ""))
				}
				seenA[k] = true
			}
			trusted := map[[2]string]bool{}
			for _, a := range parameterAnswers {
				if pyx.GetS(a, "entityId") == pyx.GetS(check, "entityId") && pyx.GetS(a, "field") == pyx.GetS(check, "field") &&
					pyx.Str(pyx.Get(a, "value")) == pyx.Str(value) {
					trusted[[2]string{pyx.GetS(a, "questionId"), pyx.Str(pyx.Get(a, "revision"))}] = true
				}
			}
			if len(trusted) > 0 && len(answerKeys) > 0 {
				// Маленькая модель часто копирует все ответы пакета в каждый
				// entityCheck. Если нужный ответ среди них есть, оставляем только
				// релевантные этой сущности/полю/значению ссылки; если указан
				// только чужой ответ — проверка остаётся неподтверждённой.
				filtered := pyx.L{}
				keptKeys := [][2]string{}
				for i, aAny := range pyx.GetL(check, "checkedAnswers") {
					if trusted[answerKeys[i]] {
						filtered = append(filtered, aAny)
						keptKeys = append(keptKeys, answerKeys[i])
					}
				}
				if len(keptKeys) > 0 {
					check["checkedAnswers"] = filtered
					answerKeys = keptKeys
				}
			}
			allTrusted := true
			for _, k := range answerKeys {
				if !trusted[k] {
					allTrusted = false
				}
			}
			if !allTrusted {
				binding := [2]string{pyx.GetS(check, "entityId"), pyx.GetS(check, "field")}
				entityPages := pagesOf(pyx.GetL(entity, "sourceRefs"))
				overlap := false
				for p := range refs {
					if entityPages[p] {
						overlap = true
					}
				}
				subsetGeneral := true
				for _, k := range answerKeys {
					if !generalKeys[k] {
						subsetGeneral = false
					}
				}
				if len(trusted) > 0 || approvedBindings[binding] || value == nil || !overlap || !subsetGeneral {
					// Проверка с недоказанным происхождением числа блокирует весь
					// прогон; деградация до needs_review честнее: строка остаётся,
					// готовность падает, журнал фиксирует отказ.
					if pyx.GetB(context, "deferUnknownReviewerInputs") {
						if pyx.GetS(check, "verdict") == "pass" {
							check["verdict"] = "needs_review"
						}
						unboundFields[binding] = true
						continue
					}
					panic(ce("answer_evidence_not_bound_to_value", ""))
				}
				unboundFields[binding] = true
				continue
			}
			if pyx.GetS(check, "verdict") == "pass" && len(trusted) > 0 && len(answerKeys) == 0 {
				// Модель подтвердила значение по ответу инженера, но не скопировала
				// {questionId, revision} в checkedAnswers — проставляем provenance
				// из точного совпадения parameterAnswers (entityId+field+value).
				filled := pyx.L{}
				for _, a := range parameterAnswers {
					if pyx.GetS(a, "entityId") == pyx.GetS(check, "entityId") && pyx.GetS(a, "field") == pyx.GetS(check, "field") &&
						pyx.Str(pyx.Get(a, "value")) == pyx.Str(value) {
						filled = append(filled, pyx.M{"questionId": pyx.Get(a, "questionId"), "revision": pyx.Get(a, "revision")})
					}
				}
				check["checkedAnswers"] = filled
			}
			if pyx.GetS(check, "verdict") == "pass" && (value == nil || (!overlapAny(refs, pagesOf(pyx.GetL(entity, "sourceRefs"))) && len(answerKeys) == 0)) {
				if pyx.GetB(context, "deferUnknownReviewerInputs") {
					// Модель подтвердила значение, указав страницу вне sourceRefs
					// сущности: деградируем до needs_review вместо остановки прогона.
					check["verdict"] = "needs_review"
					if pyx.GetS(check, "reason") == "" {
						check["reason"] = "Указанный источник не пересекается с источником сущности — требуется сверка."
					}
					continue
				}
				panic(ce("entity_confirmation_without_evidence", ""))
			}
		}
	}
	result := pyx.DeepCopyM(reply)
	if len(unboundFields) > 0 {
		for _, checkAny := range pyx.GetL(pyx.GetM(result, "outputs"), "entityChecks") {
			check := checkAny.(pyx.M)
			k := [2]string{pyx.GetS(check, "entityId"), pyx.GetS(check, "field")}
			if unboundFields[k] {
				check["verdict"] = "needs_review"
				check["checkedAnswers"] = pyx.L{}
				check["reason"] = "Общее уточнение инженера не привязано к этому значению. Требуется сверка по ПД."
			}
		}
	}
	if len(unverifiedNorms) > 0 {
		for _, checkAny := range pyx.GetL(pyx.GetM(result, "outputs"), "normativeChecks") {
			check := checkAny.(pyx.M)
			if unverifiedNorms[pyx.GetS(check, "provisionId")] {
				check["verdict"] = "needs_review"
				check["sourceStatus"] = "outside_selection"
			}
		}
	}
	if len(deferredRows) > 0 {
		for _, checkAny := range pyx.GetL(pyx.GetM(result, "outputs"), "rowChecks") {
			check := checkAny.(pyx.M)
			if deferredRows[pyx.GetS(check, "rowId")] {
				check["verdict"] = "needs_review"
				check["reason"] = "В расчёте есть вход без подтверждённого значения."
			}
		}
	}
	return result
}

// ValidateInventoryReply — порт source_inventory.validate.
func ValidateInventoryReply(reply pyx.M, context pyx.M) {
	inventory.Validate(reply, context)
}

// ApplySchemaExtensionsDbg — отладочный экспорт applySchemaExtensions.
var ApplySchemaExtensionsDbg = applySchemaExtensions

// applySchemaExtensions — расширения схемы политиками (quantity accounting,
// source inventory через vor; draft assumptions — composer).
var applySchemaExtensions = func(canonical pyx.M, role string, context pyx.M) pyx.M {
	canonical = vor.SchemaExtensions(canonical, role, context)
	if context != nil && pyx.Get(context, "normativeSources") != nil {
		canonical = NormativeSchema(canonical, role)
	}
	if context != nil && pyx.Get(context, "oknAutonomyPolicy") != nil {
		canonical = AutonomySchema(canonical, role)
	}
	if context != nil && pyx.Get(context, "conciseSpecificationPolicy") != nil {
		canonical = ConciseSpecificationSchema(canonical, role)
	}
	if role == "composer" && context != nil && pyx.Get(context, "draftAssumptionsPolicy") != nil {
		canonical = assumptions.Schema(canonical)
	}
	if role == "composer" && context != nil && pyx.Get(context, "composerChainInputsPolicy") != nil {
		canonical = ExclusiveChainSchema(canonical)
	}
	return canonical
}

func samePages(a, b map[pyx.RefKey]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func overlapAny(a, b map[pyx.RefKey]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

func containsString(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}

type jsonNumber = interface{ String() string }

func numOf(v any) int64 { return pyx.Num(v) }

// schemaDetail — путь и первые причины ошибки валидации.
func schemaDetail(err error) string {
	var verr *jsonschema.ValidationError
	if errorsAs(err, &verr) {
		out := strings.Join(verr.InstanceLocation, "/")
		for i, c := range verr.Causes {
			if i >= 3 {
				break
			}
			out += " | " + strings.Join(c.InstanceLocation, "/") + ": " + c.Error()
		}
		return out
	}
	return err.Error()
}

// SchemaPath извлекает путь первой ошибки валидации.
func schemaPath(err error) string {
	var verr *jsonschema.ValidationError
	if errorsAs(err, &verr) {
		return strings.Join(verr.InstanceLocation, "/")
	}
	return ""
}

func errorsAs(err error, target any) bool {
	if verr, ok := err.(*jsonschema.ValidationError); ok {
		if p, ok := target.(**jsonschema.ValidationError); ok {
			*p = verr
			return true
		}
	}
	return false
}

var _ = contracts.NewBlock
