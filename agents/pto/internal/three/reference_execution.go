// Порт исполнительной цепочки reference_resolution: research (платный
// поисковый вызов), complete, resolve_references (three_agent_inputs).
package three

import (
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// ReferenceCallKey — порт call_key(): только composer.
func (e *RoleExecutor) ReferenceCallKey() string {
	return "composer.three." + e.referencePartID()
}

func (e *RoleExecutor) referencePartID() string {
	if e.ReferencePartID != "" {
		return e.ReferencePartID
	}
	return "global"
}

// ValidateReferenceResponse — порт validate_reference_response().
func (e *RoleExecutor) ValidateReferenceResponse(answer pyx.M, schema pyx.M) {
	if err := validateAgainstSchema(schema, answer); err != nil {
		panic(rb("three_agent_reference_response_invalid"))
	}
}

// ReferenceResearch — порт research(): один маленький платный дочерний вызов,
// зарезервированный до I/O и восстанавливаемый из received.
func ReferenceResearch(e *RoleExecutor, manifest pyx.M, context pyx.M, requests pyx.L, baseSchema pyx.M, packet int) pyx.M {
	if vor.QuantityOnlyEnabled(manifest) {
		for _, r := range requests {
			if pyx.GetS(r.(pyx.M), "topic") == "price" {
				panic(rb("quantity_only_commercial_search"))
			}
		}
	}
	model := ModelFor("composer")
	props := pyx.GetM(pyx.GetM(pyx.GetM(baseSchema, "properties"), "outputs"), "properties")
	web := pyx.DeepCopyM(pyx.GetM(props, "internetSearch"))
	finding := pyx.GetM(pyx.GetM(pyx.GetM(web, "properties"), "findings"), "items")
	pyx.GetM(finding, "properties")["requestId"] = pyx.M{"type": "string", "minLength": int64(1)}
	finding["required"] = append(pyx.GetL(finding, "required"), "requestId")
	formulaResearch := pyx.Get(props, "formulaResearch")
	if formulaResearch == nil {
		formulaResearch = pyx.M{"type": "array", "items": pyx.M{"type": "object", "properties": pyx.M{"rowId": pyx.M{"type": "string", "minLength": int64(1)}}, "required": pyx.L{"rowId"}, "additionalProperties": false}}
	}
	schema := pyx.M{"type": "object", "additionalProperties": false,
		"properties": pyx.M{"internetSearch": web, "formulaResearch": formulaResearch},
		"required":   pyx.L{"internetSearch", "formulaResearch"}}
	instructions := e.ReferenceSearchInstructions
	if instructions == "" {
		instructions = ReferenceSearchInstructions
	}
	if vor.QuantityOnlyEnabled(manifest) {
		instructions += "\n" + QuantityOnlyResearchInstructions
	}
	formulaInstructions := e.ReferenceFormulaInstructions
	instructions += "\n" + formulaInstructions + "\nВ этом узком вызове нет проекта и строк: верни только поля внешней схемы internetSearch/formulaResearch. Не делай вывод о геометрии. Для proposal используй обобщённые примеры, не исходные размеры. Для каждого request topic=method rowId обязателен; если данных недостаточно, not_found."
	small := pyx.M{"version": pyx.Get(ReferenceResolutionPolicy, "version"), "requests": requests,
		"formulaCandidates": "Only for requests with topic=method; no calculation/approval."}
	body := pyx.M{"model": model, "store": false, "service_tier": "default",
		"reasoning": pyx.M{"effort": "low"}, "max_output_tokens": int64(processing.MaxOutputTokens),
		"input": pyx.L{
			pyx.M{"role": "system", "content": instructions},
			pyx.M{"role": "user", "content": pyx.L{pyx.M{"type": "input_text", "text": canonjson.MustCanonical(small)}}}},
		"text":           pyx.M{"format": pyx.M{"type": "json_schema", "name": "inzh_missing_references", "strict": true, "schema": schema}},
		"tools":          pyx.L{pyx.M{"type": "web_search", "external_web_access": true}},
		"tool_choice":    "required",
		"include":        pyx.L{"web_search_call.action.sources"},
		"max_tool_calls": pyx.Get(InternetSearchPolicy, "maxToolCalls")}
	var requestMetrics pyx.M
	if CompactEnabled(manifest) {
		before := pyx.DeepCopyM(body)
		body["max_output_tokens"] = CompactBudget("reference-search", 0, len(requests), 0, 0)
		requestMetrics = referenceRequestMetrics(body, before, "reference-search", 0)
	}
	key := e.ReferenceCallKey() + ".references" + pad4(packet)
	digest := Digest(body)
	processing.Guard(e.Job)
	var record pyx.M
	fresh := false
	if e.ReplayOnly {
		for _, c := range e.Queue.AgentCalls(e.Job) {
			if pyx.GetS(c, "phase") == key {
				record = c
				break
			}
		}
		if record == nil {
			err := rb("three_agent_saved_work_missing")
			panic(referenceDiagnostic(err, pyx.M{"role": "composer", "task": "reference_search",
				"callKey": key, "replayOnly": true, "newCallStarted": false}))
		}
		fresh = false
	} else {
		record, fresh, _ = e.Queue.ReserveAgentCall(e.Job, key, digest, model, "Составление ВОР")
	}
	if !fresh {
		if pyx.GetS(record, "request_sha256") != digest {
			body["model"] = pyx.Get(record, "model")
			digest = Digest(body)
		}
		if pyx.GetS(record, "request_sha256") != digest {
			prior := legacyReferenceRequest(body)
			if Digest(prior) != pyx.GetS(record, "request_sha256") {
				panic(rb("immutable_reference_request_conflict"))
			}
			digest = pyx.GetS(record, "request_sha256")
		}
		if pyx.GetS(record, "state") == "completed" {
			if pyx.GetS(pyx.GetM(record, "artifact_json"), "_requestSha256") != digest {
				panic(rb("immutable_reference_request_conflict"))
			}
			return pyx.DeepCopyM(pyx.GetM(record, "artifact_json"))
		}
		if pyx.GetS(record, "state") != "received" {
			details := pyx.Get(pyx.GetM(record, "response_json"), "providerError")
			if details != nil {
				panic(processing.NewLimit(pyx.GetS(record, "error_code"), nil, nil, ""))
			}
			code := pyx.GetS(record, "error_code")
			if code == "" {
				code = "reference_request_unknown"
			}
			panic(rb(code))
		}
	}
	var raw, response pyx.M
	duration := 0
	if !fresh && pyx.GetS(record, "state") == "received" {
		raw = pyx.GetM(record, "raw_output_json")
		response = pyx.GetM(record, "response_json")
		duration = int(pyx.Num(pyx.Get(record, "duration_ms")))
	} else {
		if rc, ok := e.Queue.(QueueRecorder); ok {
			rc.RecordContext(e.Job, key, pyx.M{"input": pyx.M{"requestHash": digest},
				"referenceMeta": manifest, "requestText": canonjson.MustCanonical(small),
				"requestMetrics": requestMetrics})
		}
		started := time.Now()
		responseAny, err := e.Transport(body)
		if err != nil {
			if rbErr, ok := err.(*contracts.RuleBlock); ok {
				state := "unknown"
				_ = e.Queue.FinishAgentCall(e.Job, key, state, nil, pyx.M{"model": model, "service_tier": "default"}, int(time.Since(started).Milliseconds()), rbErr.Code)
				panic(err)
			}
			panic(err)
		}
		envelope := responseAny
		texts := []string{}
		for _, item := range pyx.GetL(envelope, "output") {
			im, _ := item.(pyx.M)
			if im == nil || pyx.GetS(im, "type") != "message" {
				continue
			}
			for _, c := range pyx.GetL(im, "content") {
				cm, _ := c.(pyx.M)
				if cm != nil && pyx.GetS(cm, "type") == "output_text" {
					if text, ok := cm["text"].(string); ok {
						texts = append(texts, text)
					}
				}
			}
		}
		text := ""
		if len(texts) == 1 {
			text = texts[0]
		}
		raw = pyx.M{"rawResponse": envelope, "status": pyx.Get(envelope, "status"), "text": text,
			"textCount": int64(len(texts)), "internetReceipt": InternetReceipt(envelope),
			"incompleteReason": pyx.Get(pyx.GetM(envelope, "incomplete_details"), "reason")}
		response = responseMetadata(envelope, model)
		duration = int(time.Since(started).Milliseconds())
		if requestMetrics != nil {
			response["requestMetrics"] = pyx.DeepCopy(requestMetrics)
			response["responseMetrics"] = pyx.M{"version": pyx.Get(requestMetrics, "version"),
				"rawBytes": int64(len(text)), "truncated": pyx.GetS(raw, "status") == "incomplete"}
		}
		_ = e.Queue.ReceiveAgentResponse(e.Job, key, raw, response, duration)
	}
	if pyx.GetB(raw, "envelopeError") {
		panic(rb("three_agent_reference_envelope_invalid"))
	}
	if pyx.GetS(raw, "status") == "incomplete" && pyx.GetS(raw, "incompleteReason") == "max_output_tokens" {
		panic(processing.NewLimit("openai_output_token_limit", nil, pyx.Get(body, "max_output_tokens"), ""))
	}
	if pyx.GetS(raw, "status") != "completed" || pyx.Num(pyx.Get(raw, "textCount")) != 1 {
		panic(rb("reference_response_invalid"))
	}
	parsed, err := parseJSONPreservingNumbers(pyx.GetS(raw, "text"))
	if err != nil {
		panic(rb("reference_response_invalid"))
	}
	answer := parsed.(pyx.M)
	e.ValidateReferenceResponse(answer, schema)
	answer["_receipt"] = pyx.Get(raw, "internetReceipt")
	answer["_requestSha256"] = digest
	sourceJobID := pyx.GetS(pyx.GetM(pyx.GetM(pyx.GetM(record, "response_json"), "contextAudit"), "input"), "sourceJobId")
	if sourceJobID == "" {
		sourceJobID = pyx.GetS(record, "reused_from_job_id")
	}
	if fresh || sourceJobID == "" {
		sourceJobID = pyx.GetS(e.Job, "id")
	}
	answer["_sourceJobId"] = sourceJobID
	_ = e.Queue.FinishAgentCall(e.Job, key, "completed", answer, response, duration, "")
	return pyx.DeepCopyM(answer)
}

func pad4(n int) string {
	s := itoa2(n)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

// referenceDiagnostic — RuleBlock с diagnostic (порт error.diagnostic).
type referenceDiagnosticError struct {
	*contracts.RuleBlock
	diagnostic pyx.M
}

func referenceDiagnostic(block *contracts.RuleBlock, diagnostic pyx.M) error {
	return &referenceDiagnosticError{block, diagnostic}
}

// legacyReferenceRequest — порт formula_research.legacy_request: прежний
// wire-формат для сверки хеша старого сохранённого запроса.
func legacyReferenceRequest(body pyx.M) pyx.M {
	old := pyx.DeepCopyM(body)
	for _, m := range pyx.GetL(old, "input") {
		mm, _ := m.(pyx.M)
		if mm != nil && pyx.GetS(mm, "role") == "system" {
			if content, ok := mm["content"].(string); ok {
				mm["content"] = strings.ReplaceAll(content, FormulaResearchFormatInstructions, "")
			}
		}
	}
	var walk func(v any)
	walk = func(v any) {
		if vm, ok := v.(pyx.M); ok {
			props := pyx.GetM(vm, "properties")
			research := pyx.GetM(pyx.GetM(props, "formulaResearch"), "items")
			branches := pyx.GetL(research, "anyOf")
			if len(branches) == 2 {
				secondBranch, _ := branches[1].(pyx.M)
				second := pyx.GetM(secondBranch, "properties")
				if canonjson.MustCanonical(pyx.GetM(pyx.GetM(second, "status"), "enum")) == canonjson.MustCanonical(pyx.L{"registry", "not_found"}) {
					prior := pyx.DeepCopyM(branches[0].(pyx.M))
					p := pyx.GetM(prior, "properties")
					pyx.GetM(p, "status")["enum"] = pyx.L{"documented", "searched", "not_found"}
					p["proposal"] = pyx.M{"anyOf": pyx.L{pyx.Get(p, "proposal"), pyx.M{"type": "null"}}}
					pyx.GetM(props, "formulaResearch")["items"] = prior
				}
			}
			for _, child := range vm {
				walk(child)
			}
		}
		if vl, ok := v.(pyx.L); ok {
			for _, child := range vl {
				walk(child)
			}
		}
	}
	walk(old)
	return old
}

// CombineInternetReports — порт batch_internet.combine.
func CombineInternetReports(parts pyx.L) pyx.M {
	reports := []pyx.M{}
	for _, p := range parts {
		reports = append(reports, pyx.GetM(p.(pyx.M), "report"))
	}
	result := pyx.DeepCopyM(reports[0])
	result["parts"] = pyx.DeepCopyL(parts)
	findings := pyx.L{}
	missing := pyx.L{}
	seenMissing := map[string]bool{}
	calls := pyx.L{}
	citations := pyx.L{}
	toolCalls, searchCalls := int64(0), int64(0)
	for _, r := range reports {
		findings = append(findings, pyx.GetL(r, "findings")...)
		for _, p := range pyx.GetL(r, "missingParameters") {
			if !seenMissing[pyx.Str(p)] {
				seenMissing[pyx.Str(p)] = true
				missing = append(missing, p)
			}
		}
		calls = append(calls, pyx.GetL(pyx.GetM(r, "receipt"), "calls")...)
		citations = append(citations, pyx.GetL(pyx.GetM(r, "receipt"), "citations")...)
		toolCalls += pyx.Num(pyx.Get(r, "toolCallCount"))
		searchCalls += pyx.Num(pyx.Get(r, "searchCallCount"))
	}
	result["findings"] = findings
	result["missingParameters"] = missing
	lastReceipt := pyx.GetM(reports[len(reports)-1], "receipt")
	result["receipt"] = pyx.M{"checkedAt": pyx.Get(lastReceipt, "checkedAt"), "calls": calls, "citations": citations}
	result["receiptSha256"] = Digest(pyx.Get(result, "receipt"))
	result["toolCallCount"] = toolCalls
	result["searchCallCount"] = searchCalls
	decision := "not_needed"
	if len(findings) > 0 {
		decision = "searched"
	} else if toolCalls > 0 {
		decision = "no_evidence"
	}
	result["decision"] = decision
	if toolCalls > 0 {
		result["checkedAt"] = pyx.Get(lastReceipt, "checkedAt")
	} else {
		result["checkedAt"] = nil
	}
	result["reason"] = "Интернет-источники проверялись отдельно для частей проекта: " + itoa2(len(parts)) + "."
	delete(result, "review")
	return result
}

// referenceRequestMetrics — порт compact_responses.metrics для reference-search.
func referenceRequestMetrics(body, before pyx.M, phase string, pages int) pyx.M {
	texts := []string{pyx.GetS(pyx.GetL(body, "input")[0].(pyx.M), "content")}
	for _, c := range pyx.GetL(pyx.GetL(body, "input")[1].(pyx.M), "content") {
		if cm, ok := c.(pyx.M); ok && pyx.GetS(cm, "type") == "input_text" {
			texts = append(texts, pyx.GetS(cm, "text"))
		}
	}
	chars := 0
	for _, t := range texts {
		chars += len(t)
	}
	textBytes := 0
	for _, t := range texts {
		textBytes += len(t)
	}
	return pyx.M{"version": pyx.Get(CompactResponsesPolicy, "version"),
		"requestBytesBefore":  int64(len(canonjson.MustCanonical(before))),
		"requestBytes":        int64(len(canonjson.MustCanonical(body))),
		"contextBytesBefore":  int64(len(pyx.GetS(pyx.GetL(pyx.GetL(before, "input")[1].(pyx.M), "content")[0].(pyx.M), "text"))),
		"contextBytes":        int64(len(pyx.GetS(pyx.GetL(pyx.GetL(body, "input")[1].(pyx.M), "content")[0].(pyx.M), "text"))),
		"textBytes":           int64(textBytes),
		"textCharacters":      int64(chars),
		"estimatedTextTokens": int64((chars + 2) / 3),
		"estimateMethod":      "characters_div_3_not_tokenizer",
		"imageCount":          int64(0), "availablePageCount": int64(pages), "imageBytes": int64(0),
		"maxOutputTokens": pyx.Get(body, "max_output_tokens")}
}

// FormulaResearchFormatInstructions — порт formula_research.FORMAT_INSTRUCTIONS.
const FormulaResearchFormatInstructions = `\nУточнение формата formulaResearch: при выбранной формуле из реестра и method/source=registry передавай status=registry, proposal=null, evidence=[]; новая операция не требует повторного описания известной арифметики. Статусы documented/searched требуют полного объекта proposal; сочетание documented с proposal=null запрещено. Для not_found: proposal=null, evidence=[]. Проверка кода выделит неподтверждённую методику в ограничение конкретной строки предварительной ВОР, не удаляя остальные строки. Статусы needs_review и registry_pending_review назначает только код.`

// PrepareDeferredPrices — порт prepare_deferred_prices(). preliminary_vor не
// портирован: отложенная проверка цен недоступна, изменений нет.
func PrepareDeferredPrices(manifest pyx.M, normalized pyx.M, context pyx.M, prepared pyx.M) (pyx.M, pyx.L) {
	return normalized, pyx.L{}
}

// ReferenceComplete — порт complete().
func ReferenceComplete(e *RoleExecutor, manifest pyx.M, normalized pyx.M, context pyx.M, prepared pyx.M, baseSchema pyx.M) pyx.M {
	normalized, normChanges := PrepareNormDocuments(manifest, normalized, context, prepared)
	normalized, _ = PrepareDeferredPrices(manifest, normalized, context, prepared)
	out := pyx.GetM(normalized, "outputs")
	requests := ValidateReferencePlan(manifest, out, context, prepared)
	QuantityOnlyValidateOutputs(manifest, out)
	report := pyx.GetM(out, "internetSearch")
	if report == nil {
		report = pyx.M{}
	}
	if pyx.GetS(report, "decision") != "not_needed" || len(pyx.GetL(report, "findings")) > 0 ||
		len(pyx.GetL(report, "missingParameters")) > 0 {
		panic(rb("reference_first_pass_web_forbidden"))
	}
	rows := append(pyx.GetL(out, "rows"), pyx.GetL(out, "materials")...)
	rowIDs := map[string]bool{}
	for _, r := range rows {
		rowIDs[pyx.GetS(r.(pyx.M), "id")] = true
	}
	methods := map[string]bool{}
	for _, r := range requests {
		if pyx.GetS(r.(pyx.M), "topic") == "method" {
			methods[pyx.GetS(r.(pyx.M), "rowId")] = true
		}
	}
	reports := pyx.L{}
	searches := pyx.L{}
	changes := pyx.L{}
	maxRequests := int(pyx.Num(pyx.Get(ReferenceResolutionPolicy, "maxRequests")))
	for offset := 0; offset < len(requests); offset += maxRequests {
		end := offset + maxRequests
		if end > len(requests) {
			end = len(requests)
		}
		packet := requests[offset:end]
		searched := ReferenceResearch(e, manifest, context, packet, baseSchema, offset/maxRequests+1)
		report = pyx.GetM(searched, "internetSearch")
		if report == nil {
			report = pyx.M{}
		}
		by := map[string]pyx.M{}
		for _, r := range packet {
			by[pyx.GetS(r.(pyx.M), "id")] = r.(pyx.M)
		}
		for _, f := range pyx.GetL(report, "findings") {
			fm := f.(pyx.M)
			if by[pyx.GetS(fm, "requestId")] == nil || len(pyx.GetL(fm, "rowIds")) > 0 {
				panic(rb("reference_finding_scope_invalid"))
			}
		}
		for _, f := range pyx.GetL(report, "findings") {
			fm := f.(pyx.M)
			fm["rowIds"] = pyx.L{pyx.Get(by[pyx.GetS(fm, "requestId")], "rowId")}
			fm["id"] = "s" + itoa2(offset/maxRequests+1) + ":" + pyx.GetS(fm, "id")
		}
		QuantityOnlyValidateOutputs(manifest, pyx.M{"internetSearch": report})
		proposals := pyx.GetL(searched, "formulaResearch")
		expected := map[string]bool{}
		for _, r := range packet {
			if pyx.GetS(r.(pyx.M), "topic") == "method" {
				expected[pyx.GetS(r.(pyx.M), "rowId")] = true
			}
		}
		gotProposals := map[string]bool{}
		for _, p := range proposals {
			gotProposals[pyx.GetS(p.(pyx.M), "rowId")] = true
		}
		if len(proposals) != len(expected) || len(gotProposals) != len(expected) {
			panic(rb("reference_formula_coverage_gap"))
		}
		for k := range expected {
			if !gotProposals[k] {
				panic(rb("reference_formula_coverage_gap"))
			}
		}
		for _, candidate := range proposals {
			for _, ev := range pyx.GetL(candidate.(pyx.M), "evidence") {
				em := ev.(pyx.M)
				if pyx.GetS(em, "findingId") != "" {
					em["findingId"] = "s" + itoa2(offset/maxRequests+1) + ":" + pyx.GetS(em, "findingId")
				}
			}
		}
		changes = append(changes, proposals...)
		report = ValidateInternetReport(report, pyx.GetM(searched, "_receipt"), rowIDs)
		for _, c := range pyx.GetL(pyx.GetM(report, "receipt"), "calls") {
			action := pyx.GetM(c.(pyx.M), "action")
			queries := pyx.GetL(action, "queries")
			if len(queries) == 0 && pyx.GetS(action, "query") != "" {
				queries = pyx.L{pyx.Get(action, "query")}
			}
			for _, q := range queries {
				if !SafeQuery(q, manifest) {
					panic(rb("reference_query_invalid"))
				}
			}
		}
		reports = append(reports, report)
		searches = append(searches, pyx.M{"requestSha256": pyx.Get(searched, "_requestSha256"),
			"sourceJobId": pyx.Get(searched, "_sourceJobId"),
			"requestIds":  pyx.L(stringsToAnyIface(requestIDs(packet)))})
	}
	if len(reports) > 0 {
		parts := pyx.L{}
		for i, r := range reports {
			parts = append(parts, pyx.M{"partId": "s" + itoa2(i+1), "report": r})
		}
		report = CombineInternetReports(parts)
		delete(report, "parts")
		report["referenceParts"] = reports
		kept := pyx.L{}
		for _, r := range pyx.GetL(out, "formulaResearch") {
			if !methods[pyx.GetS(r.(pyx.M), "rowId")] {
				kept = append(kept, r)
			}
		}
		out["formulaResearch"] = append(kept, changes...)
		for _, r := range rows {
			rm := r.(pyx.M)
			ids := pyx.L{}
			for _, f := range pyx.GetL(report, "findings") {
				fm := f.(pyx.M)
				for _, rid := range pyx.GetL(fm, "rowIds") {
					if pyx.Str(rid) == pyx.GetS(rm, "id") {
						ids = append(ids, pyx.Get(fm, "id"))
					}
				}
			}
			rm["internetFindingIds"] = ids
		}
	} else {
		report = ValidateInternetReport(report, pyx.M{"checkedAt": pyx.Get(manifest, "referenceResolutionAt"),
			"calls": pyx.L{}, "citations": pyx.L{}}, rowIDs)
	}
	for _, requestAny := range requests {
		request := requestAny.(pyx.M)
		found := false
		for _, f := range pyx.GetL(report, "findings") {
			if pyx.GetS(f.(pyx.M), "requestId") == pyx.GetS(request, "id") {
				found = true
			}
		}
		if !found && pyx.GetS(request, "topic") != "method" {
			var row pyx.M
			for _, r := range rows {
				if pyx.GetS(r.(pyx.M), "id") == pyx.GetS(request, "rowId") {
					row = r.(pyx.M)
				}
			}
			out["unknowns"] = append(pyx.GetL(out, "unknowns"), pyx.M{"missingItem": pyx.Get(request, "key"),
				"reason":                       "В закреплённых источниках и выполненном поиске подходящее подтверждение не найдено.",
				"affectedRowsOrOperations":     pyx.L{pyx.Get(row, "id")},
				"checkedSourceRefs":            pyx.DeepCopy(pyx.Get(row, "sourceRefs")),
				"requestedDocumentOrParameter": "Предоставить первоисточник или решение инженера: " + pyx.GetS(request, "key")})
		}
	}
	out["internetSearch"] = report
	deferred := pyx.L{}
	for _, p := range pyx.GetL(out, "referencePlan") {
		pm := p.(pyx.M)
		if pyx.GetS(pm, "topic") == "price" && pyx.GetS(pm, "source") == "not_applicable" && priceDeferredForDraft(manifest) {
			deferred = append(deferred, pyx.M{"rowId": pyx.Get(pm, "rowId"), "topic": "price",
				"status": "deferred_for_quantity_draft", "reason": pyx.Get(pm, "reason")})
		}
	}
	resolution := pyx.M{"version": pyx.Get(ReferenceResolutionPolicy, "version"),
		"checkedAt": pyx.Get(manifest, "referenceResolutionAt"), "plan": pyx.DeepCopy(pyx.Get(out, "referencePlan")),
		"requested": requests, "searches": searches, "searchCallCount": pyx.Get(report, "toolCallCount"),
		"deferredTopics": deferred, "normDocumentRepairs": normChanges}
	out["referenceResolution"] = resolution
	return normalized
}

func requestIDs(packet pyx.L) []string {
	out := []string{}
	for _, r := range packet {
		out = append(out, pyx.GetS(r.(pyx.M), "id"))
	}
	return out
}

// ResearchSchema — порт three_agent_inputs.research_schema().
func ResearchSchema() pyx.M {
	definitions := pyx.GetM(ProviderSchema("composer", pyx.M{}), "$defs")
	var inline func(value any) any
	inline = func(value any) any {
		if l, ok := value.(pyx.L); ok {
			out := pyx.L{}
			for _, v := range l {
				out = append(out, inline(v))
			}
			return out
		}
		if vm, ok := value.(pyx.M); ok {
			if ref, ok := vm["$ref"].(string); ok {
				parts := strings.Split(ref, "/")
				return inline(pyx.DeepCopy(definitions[parts[len(parts)-1]]))
			}
			out := pyx.M{}
			for k, v := range vm {
				out[k] = inline(v)
			}
			return out
		}
		return value
	}
	text := pyx.M{"type": "string", "minLength": int64(1)}
	return pyx.M{"type": "object", "additionalProperties": false,
		"properties": pyx.M{"outputs": pyx.M{"type": "object", "additionalProperties": false,
			"properties": pyx.M{
				"internetSearch": pyx.M{"type": "object", "additionalProperties": false,
					"properties": pyx.M{
						"decision":          pyx.M{"type": "string", "enum": pyx.L{"not_needed", "searched", "no_evidence"}},
						"reason":            text,
						"missingParameters": pyx.M{"type": "array", "items": text},
						"findings":          pyx.M{"type": "array", "items": inline(pyx.Get(definitions, "finding"))},
					},
					"required": pyx.L{"decision", "reason", "missingParameters", "findings"}},
				"formulaResearch": pyx.M{"type": "array", "items": inline(pyx.Get(definitions, "formulaResearch"))},
			},
			"required": pyx.L{"internetSearch", "formulaResearch"}}},
		"required": pyx.L{"outputs"}}
}

// ResolveReferences — порт three_agent_inputs.resolve_references().
func ResolveReferences(runner *RoleExecutor, manifest pyx.M, output pyx.M, state pyx.M, prepared pyx.M, sourceContext pyx.M) (pyx.M, pyx.L) {
	result := pyx.DeepCopyM(output)
	rows := []pyx.M{}
	for _, pair := range [][2]string{{"rows", "work"}, {"materials", "material"}} {
		for _, r := range pyx.GetL(output, pair[0]) {
			rm, ok := r.(pyx.M)
			if !ok {
				continue
			}
			row := pyx.DeepCopyM(rm)
			row["kind"] = pair[1]
			rows = append(rows, row)
		}
	}
	for _, row := range rows {
		if pyx.GetS(row, "kind") == "material" {
			id := pyx.Get(row, "consumptionNormId")
			status := "not_found"
			if id != nil {
				status = "matched"
			}
			row["normMatch"] = pyx.M{"status": status, "normId": id}
		}
	}
	context := pyx.M{"workCatalogue": pyx.Get(sourceContext, "referenceCatalogue"),
		"resourceNorms": pyx.Get(sourceContext, "resourceNorms"),
		"context":       pyx.M{"handoff": pyx.M{"verifiedEntities": pyx.Get(state, "entities")}}}
	ids := map[string]bool{}
	for _, r := range rows {
		ids[pyx.GetS(r, "id")] = true
	}
	for _, p := range pyx.GetL(output, "referencePlan") {
		if !ids[pyx.GetS(p.(pyx.M), "rowId")] {
			panic(rb("reference_plan_invalid"))
		}
	}
	valid := []pyx.M{}
	plan := pyx.L{}
	issues := pyx.L{}
	repairs := pyx.L{}
	for _, row := range rows {
		partRows := pyx.L{}
		partMaterials := pyx.L{}
		if pyx.GetS(row, "kind") == "work" {
			partRows = pyx.L{row}
		} else {
			partMaterials = pyx.L{row}
		}
		partPlan := pyx.L{}
		for _, p := range pyx.GetL(output, "referencePlan") {
			if pyx.GetS(p.(pyx.M), "rowId") == pyx.GetS(row, "id") {
				partPlan = append(partPlan, pyx.DeepCopy(p))
			}
		}
		partFormula := pyx.L{}
		for _, p := range pyx.GetL(output, "formulaResearch") {
			if pyx.GetS(p.(pyx.M), "rowId") == pyx.GetS(row, "id") {
				partFormula = append(partFormula, pyx.DeepCopy(p))
			}
		}
		part := pyx.M{"outputs": pyx.M{"rows": partRows, "materials": partMaterials,
			"referencePlan": partPlan, "formulaResearch": partFormula}}
		rowIssue := ""
		func() {
			defer func() {
				if r := recover(); r != nil {
					if rbErr, ok := r.(*contracts.RuleBlock); ok {
						rowIssue = rbErr.Code
						return
					}
					panic(r)
				}
			}()
			var changes pyx.L
			part, changes = PrepareNormDocuments(manifest, part, context, prepared)
			allowedAnswers := map[string]bool{}
			for _, q := range pyx.GetL(manifest, "clarifications") {
				qm := q.(pyx.M)
				if pyx.GetS(pyx.GetM(qm, "impact"), "kind") != "technical" {
					allowedAnswers[pyx.GetS(qm, "id")] = true
				}
			}
			for _, p := range pyx.GetL(pyx.GetM(part, "outputs"), "referencePlan") {
				pm := p.(pyx.M)
				if pyx.GetS(pm, "source") == "engineer" {
					for _, id := range pyx.GetL(pm, "recordIds") {
						if !allowedAnswers[pyx.Str(id)] {
							panic(rb("reference_engineer_evidence_missing"))
						}
					}
				}
			}
			ValidateReferencePlan(manifest, pyx.GetM(part, "outputs"), context, prepared)
			repairs = append(repairs, changes...)
		}()
		if rowIssue != "" {
			issues = append(issues, pyx.M{"rowId": pyx.Get(row, "id"), "code": rowIssue})
			continue
		}
		valid = append(valid, row)
		plan = append(plan, pyx.GetL(pyx.GetM(part, "outputs"), "referencePlan")...)
	}
	validIDs := map[string]bool{}
	for _, r := range valid {
		validIDs[pyx.GetS(r, "id")] = true
	}
	validWorks := pyx.L{}
	validMaterials := pyx.L{}
	for _, r := range valid {
		if pyx.GetS(r, "kind") == "work" {
			validWorks = append(validWorks, r)
		} else {
			validMaterials = append(validMaterials, r)
		}
	}
	keptFormula := pyx.L{}
	for _, r := range pyx.GetL(output, "formulaResearch") {
		if validIDs[pyx.GetS(r.(pyx.M), "rowId")] {
			keptFormula = append(keptFormula, pyx.DeepCopy(r))
		}
	}
	normalized := pyx.M{"outputs": pyx.M{"rows": validWorks, "materials": validMaterials,
		"referencePlan": plan, "formulaResearch": keptFormula, "unknowns": pyx.L{},
		"internetSearch": pyx.M{"decision": "not_needed",
			"reason":   "Сначала проверены проект, ответы и закреплённые справочники.",
			"findings": pyx.L{}, "missingParameters": pyx.L{}}}}
	runner.ReferenceSearchInstructions = ReferenceSearchInstructions
	if pyx.Get(manifest, "oknAutonomyPolicy") != nil {
		runner.ReferenceSearchInstructions += "\nПоиск выполняется после проверки проекта и паспорта. Приоритет: первичные технические документы производителя и применимые требования. Фиксируй основание, материал, состояние поверхности, последовательность, базу расхода на нанесение или цикл, единицы и ограничения. Противоречащие дозировки не усреднять. Общий технический источник не доказывает выбранное проектировщиком решение."
	}
	runner.ReferenceFormulaInstructions = ""
	resolved := pyx.GetM(ReferenceComplete(runner, manifest, normalized, context, prepared, ResearchSchema()), "outputs")
	report := pyx.GetM(resolved, "internetSearch")
	result["findings"] = pyx.DeepCopy(pyx.Get(report, "findings"))
	keptPlan := pyx.L{}
	for _, p := range pyx.GetL(result, "referencePlan") {
		if !validIDs[pyx.GetS(p.(pyx.M), "rowId")] {
			keptPlan = append(keptPlan, p)
		}
	}
	result["referencePlan"] = append(keptPlan, pyx.GetL(resolved, "referencePlan")...)
	keptResearch := pyx.L{}
	for _, r := range pyx.GetL(result, "formulaResearch") {
		if !validIDs[pyx.GetS(r.(pyx.M), "rowId")] {
			keptResearch = append(keptResearch, r)
		}
	}
	result["formulaResearch"] = append(keptResearch, pyx.GetL(resolved, "formulaResearch")...)
	byID := map[string]pyx.M{}
	for _, r := range append(pyx.GetL(resolved, "rows"), pyx.GetL(resolved, "materials")...) {
		byID[pyx.GetS(r.(pyx.M), "id")] = r.(pyx.M)
	}
	for _, r := range append(pyx.GetL(result, "rows"), pyx.GetL(result, "materials")...) {
		row := r.(pyx.M)
		if derived := byID[pyx.GetS(row, "id")]; derived != nil {
			for _, key := range []string{"normEvidence", "note"} {
				if pyx.Has(derived, key) {
					row[key] = pyx.DeepCopy(pyx.Get(derived, key))
				}
			}
		}
	}
	materialIDs := map[string]bool{}
	for _, r := range pyx.GetL(output, "materials") {
		materialIDs[pyx.GetS(r.(pyx.M), "id")] = true
	}
	for _, questionAny := range pyx.GetL(resolved, "unknowns") {
		question := questionAny.(pyx.M)
		rowIDs := pyx.GetL(question, "affectedRowsOrOperations")
		var row pyx.M
		for _, r := range rows {
			if containsStrL(pyx.ToStrList(rowIDs), pyx.GetS(r, "id")) {
				row = r
				break
			}
		}
		effect := "quantity"
		if materialIDs[pyx.GetS(row, "id")] {
			effect = "consumption"
		}
		entry := pyx.M{"id": "reference-gap:" + Digest(question)[:24], "kind": "technical",
			"effect": effect, "cause": "reference_lookup",
			"decisionKey": "reference:" + Digest(pyx.L{pyx.Get(row, "id"), pyx.Get(question, "missingItem")})[:24],
			"objectId":    pyx.Get(row, "objectId"), "rowIds": rowIDs, "parameterBindings": pyx.L{},
			"requestedDocumentOrParameter": "Внутри системы проверить закреплённые первоисточники и применимость справочных сведений: " + pyx.GetS(question, "missingItem")}
		for k, v := range question {
			entry[k] = v
		}
		entry["id"] = "reference-gap:" + Digest(question)[:24]
		entry["kind"] = "technical"
		entry["effect"] = effect
		entry["cause"] = "reference_lookup"
		entry["decisionKey"] = "reference:" + Digest(pyx.L{pyx.Get(row, "id"), pyx.Get(question, "missingItem")})[:24]
		entry["objectId"] = pyx.Get(row, "objectId")
		entry["rowIds"] = rowIDs
		entry["parameterBindings"] = pyx.L{}
		entry["requestedDocumentOrParameter"] = "Внутри системы проверить закреплённые первоисточники и применимость справочных сведений: " + pyx.GetS(question, "missingItem")
		if pyx.Get(manifest, "oknAutonomyPolicy") != nil {
			entry["issueClass"] = "other"
		}
		result["unknowns"] = append(pyx.GetL(result, "unknowns"), entry)
	}
	nonBlocking := pyx.L{}
	for _, requestAny := range pyx.GetL(pyx.GetM(resolved, "referenceResolution"), "requested") {
		request := requestAny.(pyx.M)
		found := false
		for _, f := range pyx.GetL(result, "findings") {
			if pyx.GetS(f.(pyx.M), "requestId") == pyx.GetS(request, "id") {
				found = true
			}
		}
		if found {
			continue
		}
		var row pyx.M
		for _, r := range rows {
			if pyx.GetS(r, "id") == pyx.GetS(request, "rowId") {
				row = r
				break
			}
		}
		issue := pyx.M{"rowId": pyx.Get(request, "rowId"), "code": "three_agent_reference_not_found"}
		if pyx.GetS(request, "topic") == "norm" && pyx.GetS(row, "kind") == "work" && pyx.Get(row, "consumptionNormId") == nil {
			nonBlocking = append(nonBlocking, issue)
		} else {
			issues = append(issues, issue)
		}
	}
	resolution := pyx.DeepCopyM(pyx.GetM(resolved, "referenceResolution"))
	resolution["rowIssues"] = pyx.DeepCopyL(issues)
	resolution["normDocumentRepairs"] = repairs
	resolution["originalPlan"] = pyx.DeepCopy(pyx.Get(output, "referencePlan"))
	resolution["internetReceiptSha256"] = pyx.Get(report, "receiptSha256")
	if len(nonBlocking) > 0 {
		resolution["nonBlockingLookups"] = nonBlocking
	}
	result["referenceResolution"] = resolution
	result["internetSearch"] = report
	return result, issues
}
