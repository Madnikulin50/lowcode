package three_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/formula"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
	"github.com/madnikulin50/lowcode/agents/pto/internal/vor"
)

// memoryQueue — порт tests/test_executors.MemoryQueue (in-memory граница очереди).
type memoryQueue struct {
	prepared pyx.M
	blobs    map[string][]byte
	contexts map[string]pyx.M
	// calls: phase → запись
	records map[string]pyx.M
	// stage artifacts
	artifacts    map[string]pyx.M
	outcome      pyx.M
	repairLedger map[string]pyx.M
}

func newMemoryQueue(prepared pyx.M, blobs map[string][]byte) *memoryQueue {
	return &memoryQueue{prepared: prepared, blobs: blobs, contexts: map[string]pyx.M{},
		records: map[string]pyx.M{}, artifacts: map[string]pyx.M{}, repairLedger: map[string]pyx.M{}}
}

func (q *memoryQueue) GetThreeRepair(job pyx.M, rootID string) (pyx.M, error) {
	if v, ok := q.repairLedger[rootID]; ok {
		return pyx.DeepCopyM(v), nil
	}
	return nil, nil
}

func (q *memoryQueue) ClaimThreeRepair(job pyx.M, rootID, planSHA string) (pyx.M, error) {
	if _, ok := q.repairLedger[rootID]; !ok {
		value := pyx.M{"version": pyx.GetS(three.RepairPolicyDbg(), "version"), "rootJobId": rootID,
			"attemptJobId": pyx.Get(job, "id"), "planSha256": planSHA}
		value["sha256"] = canonjson.MustSha256(value)
		q.repairLedger[rootID] = value
	}
	return pyx.DeepCopyM(q.repairLedger[rootID]), nil
}

func (q *memoryQueue) AgentCalls(job pyx.M) []pyx.M {
	out := []pyx.M{}
	for _, r := range q.records {
		out = append(out, r)
	}
	return out
}

func (q *memoryQueue) ReserveAgentCall(job pyx.M, phase, digest, model, stage string) (pyx.M, bool, error) {
	if existing, ok := q.records[phase]; ok {
		return existing, false, nil
	}
	record := pyx.M{"job_id": pyx.Get(job, "id"), "phase": phase, "request_sha256": digest,
		"model": model, "stage_name": stage, "state": "requested", "artifact_json": nil,
		"raw_output_json": nil, "response_json": nil, "duration_ms": int64(0), "error_code": "",
		"reused_from_job_id": ""}
	q.records[phase] = record
	return record, true, nil
}

func (q *memoryQueue) ReceiveAgentResponse(job pyx.M, phase string, output, response pyx.M, duration int) error {
	r := q.records[phase]
	r["state"] = "received"
	r["raw_output_json"] = output
	r["response_json"] = response
	r["duration_ms"] = int64(duration)
	return nil
}

func (q *memoryQueue) FinishAgentCall(job pyx.M, phase, state string, artifact, response pyx.M, duration int, code string) error {
	r := q.records[phase]
	r["state"] = state
	r["artifact_json"] = artifact
	for k, v := range response {
		if existing, ok := r["response_json"].(pyx.M); ok {
			existing[k] = v
		}
	}
	r["duration_ms"] = int64(duration)
	r["error_code"] = code
	return nil
}

func (q *memoryQueue) RecordAgentContext(job pyx.M, phase string, receipt pyx.M) error {
	q.contexts[phase] = pyx.DeepCopyM(receipt)
	return nil
}

func (q *memoryQueue) RecordContext(job pyx.M, phase string, receipt pyx.M) error {
	return q.RecordAgentContext(job, phase, receipt)
}

func (q *memoryQueue) PreparedBlob(job pyx.M, inputSHA, pageID string) ([]byte, error) {
	for _, p := range pyx.GetL(q.prepared, "pages") {
		pm := p.(pyx.M)
		if pyx.GetS(pm, "id") == pageID {
			return q.blobs[pyx.GetS(pm, "pagePdfSha256")], nil
		}
	}
	return nil, nil
}

func (q *memoryQueue) ExecutionOutcome(job pyx.M) pyx.M { return q.outcome }

func (q *memoryQueue) SaveExecutionOutcome(job pyx.M, outcome pyx.M) error {
	q.outcome = pyx.DeepCopyM(outcome)
	return nil
}

func (q *memoryQueue) SaveStageArtifact(job pyx.M, stage string, artifact, validation pyx.M) error {
	q.artifacts[stage] = pyx.M{"artifact": artifact, "validation": validation}
	return nil
}

// threeManifest — порт fixture(): selected() + threeAgentPolicy + methodology pin.
func threeManifest(t *testing.T, prepared pyx.M, rawSize int) pyx.M {
	t.Helper()
	m := manifestOKN(t)
	m["jobId"] = "job"
	m["threeAgentPolicy"] = three.Policy()
	m["formulaInputsPolicy"] = pyx.M{"version": "INZH-VERIFIED-FORMULA-INPUTS-2026.10-27.1", "enabled": true}
	m["quantityOnlyPolicy"] = pyx.M{"version": "INZH-QUANTITY-ONLY-2026.10-28.1", "enabled": true, "mode": "quantities_only",
		"prices": false, "laborHours": false, "technicalNorms": true, "consumptionNorms": true}
	m["clarifications"] = pyx.L{}
	m["calculationTemplates"] = formula.Pin(selectionBundle(t))
	pyx.GetM(m, "methodology")["ruleSet"] = three.ThreeRolePin()
	pyx.GetM(m, "kit")["title"] = "Synthetic OKN"
	pyx.GetM(m, "kit")["projectId"] = "fixture"
	m["files"] = pyx.L{pyx.M{"id": "f", "path": "sheet.pdf", "size": int64(rawSize), "sha256": digestOf(rawSize)}}
	return m
}

func digestOf(n int) string {
	return strings.Repeat("a", 64)
}

func manifestOKN(t *testing.T) pyx.M {
	t.Helper()
	reg := rulesRegistry(t)
	var ruleIDs []string
	for _, r := range pyx.GetL(reg, "rules") {
		rm := r.(pyx.M)
		if pyx.GetS(rm, "scope") == "Общие" || pyx.GetS(rm, "scope") == "ОКН" {
			ruleIDs = append(ruleIDs, pyx.GetS(rm, "id"))
		}
	}
	return pyx.M{"kit": pyx.M{"id": "kit", "discipline": "ОКН"},
		"files": pyx.L{pyx.M{"id": "f", "path": "sheet.pdf", "size": int64(3)}},
		"methodology": pyx.M{"status": "Для согласования", "ruleSet": pyx.M{
			"version": pyx.Get(reg, "version"), "bundleSha256": pyx.Get(reg, "bundleSha256"),
			"supported": true, "approvalStatus": "pending", "ruleIds": toAny(ruleIDs)}}}
}

func selectionBundle(t *testing.T) pyx.M {
	t.Helper()
	for _, b := range formula.Registries() {
		if b["selectionContract"] != nil {
			return b
		}
	}
	t.Fatal("no selectionContract bundle")
	return nil
}

func rulesRegistry(t *testing.T) pyx.M {
	t.Helper()
	pin := three.ThreeRolePin()
	m := pyx.M{"kit": pyx.M{"id": "kit", "discipline": "ОКН"},
		"files":       pyx.L{pyx.M{"id": "f", "path": "sheet.pdf", "size": int64(3)}},
		"methodology": pyx.M{"status": "Для согласования", "ruleSet": pin}}
	reg, err := three.ThreeRoleRegistry(m)
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	return reg
}

func threeRoleMethodologyVersion() string {
	pin := three.ThreeRolePin()
	return pyx.GetS(pin, "version")
}

func threeRoleMethodologySHA() string {
	pin := three.ThreeRolePin()
	return pyx.GetS(pin, "bundleSha256")
}

func toAny(in []string) pyx.L {
	out := make(pyx.L, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

// syntheticTransport — порт transport() из test_three_agent_execution.
func syntheticTransport(t *testing.T, requests *[]pyx.M, mutate func(packet, wire pyx.M)) three.Transport {
	return func(body pyx.M) (pyx.M, error) {
		userPart := pyx.GetL(body, "input")[1].(pyx.M)
		contentParts, _ := pyx.Get(userPart, "content").([]any)
		if len(contentParts) == 0 {
			return nil, fmt.Errorf("no content parts")
		}
		packetAny, err := parseJSON(pyx.GetS(contentParts[0].(pyx.M), "text"))
		if err != nil {
			return nil, err
		}
		packet := packetAny.(pyx.M)
		role := pyx.GetS(packet, "role")
		data := pyx.GetM(packet, "data")
		scope := pyx.GetL(packet, "scopePages")
		*requests = append(*requests, pyx.DeepCopyM(packet))
		checks := pyx.L{}
		for _, r := range pyx.GetL(packet, "rules") {
			rm := r.(pyx.M)
			checks = append(checks, pyx.M{"ruleId": pyx.Get(rm, "id"), "status": "pass",
				"reason": "Синтетическая проверка", "rowIds": pyx.L{}})
		}
		coverage := pyx.L{}
		for _, r := range scope {
			rm := r.(pyx.M)
			coverage = append(coverage, pyx.M{"fileId": pyx.Get(rm, "fileId"), "page": pyx.Get(rm, "page"),
				"status": "read", "reason": "Синтетическое чтение оригинала"})
		}
		var output pyx.M
		switch role {
		case "reader":
			ref := scope[0].(pyx.M)
			doc := pyx.GetL(data, "documents")[0].(pyx.M)
			output = pyx.M{
				"documents": []any{pyx.M{"id": pyx.Get(doc, "id"), "fileId": pyx.Get(doc, "fileId"), "type": "tz",
					"revision": "1", "isCurrent": true, "readable": true, "sourceRefs": []any{ref},
					"description": "Задание и чертёж"}},
				"assignmentFacts": []any{pyx.M{"kind": "work", "work": "Окраска", "object": "Фасад",
					"statement": "Окрасить заданный участок", "drawingHints": pyx.L{}, "sourceRefs": []any{ref}}},
				"entities": []any{pyx.M{"id": "surface", "name": "Участок " + pyx.GetS(packet, "partId"), "kind": "surface",
					"unit": "m", "values": []any{pyx.M{"field": "length", "value": "2"}, pyx.M{"field": "height", "value": "5"}},
					"sourceRefs": []any{ref}, "note": "", "sourceName": nil}},
				"constraints": pyx.L{}, "pdComments": pyx.L{}, "coverage": coverage, "unknowns": pyx.L{},
				"ruleChecks": checks}
		case "composer":
			rows := pyx.L{}
			for n, e := range pyx.GetL(data, "entities") {
				em := e.(pyx.M)
				r := baseRow()
				r["id"] = "r" + itoa(n)
				r["name"] = "Окраска поверхности"
				r["objectId"] = pyx.Get(em, "id")
				r["operationKey"] = "paint-" + pyx.GetS(em, "id")
				r["entityIds"] = pyx.L{pyx.Get(em, "id")}
				r["sourceRefs"] = pyx.Get(em, "sourceRefs")
				r["technologyBasis"] = pyx.Get(em, "sourceRefs")
				pyx.GetM(r, "operationChoice")["id"] = "FACADE-PAINT"
				pyx.GetM(r, "operationChoice")["method"] = "RECT-AREA"
				inputs := pyx.L{}
				for _, f := range []string{"length", "height"} {
					inputs = append(inputs, pyx.M{"variable": f, "valueSource": "entity",
						"entityId": pyx.Get(em, "id"), "field": f})
				}
				r["inputs"] = inputs
				rows = append(rows, r)
			}
			output = pyx.M{"rows": rows, "materials": pyx.L{}, "formulaResearch": pyx.L{},
				"referencePlan": pyx.L{}, "findings": pyx.L{}, "workSuggestions": pyx.L{},
				"unknowns": pyx.L{}, "ruleChecks": checks}
		default: // reviewer
			entities := map[string]pyx.M{}
			for _, e := range pyx.GetL(data, "entities") {
				em := e.(pyx.M)
				entities[pyx.GetS(em, "id")] = em
			}
			numbers := map[string]pyx.M{}
			for _, r := range pyx.GetL(data, "calculatedRows") {
				if rm, ok := r.(pyx.M); ok {
					numbers[pyx.GetS(rm, "id")] = rm
				}
			}
			rowChecks := pyx.L{}
			entityChecks := pyx.L{}
			seenEC := map[string]bool{}
			for _, rowAny := range pyx.GetL(data, "rows") {
				row := rowAny.(pyx.M)
				verdict := "needs_review"
				if numbers[pyx.GetS(row, "id")] != nil && pyx.Get(numbers[pyx.GetS(row, "id")], "quantity") != nil {
					verdict = "pass"
				}
				rowChecks = append(rowChecks, pyx.M{"rowId": pyx.Get(row, "id"),
					"rowContextSha256": pyx.Get(pyx.GetM(data, "rowContextHashes"), pyx.GetS(row, "id")),
					"verdict":          verdict, "reason": "Синтетическая проверка смысла и источников",
					"checkedSourceRefs": pyx.Get(row, "sourceRefs"), "questionIds": pyx.L{}})
				type binding struct{ eid, field string }
				bindings := []binding{}
				for _, i := range pyx.GetL(row, "inputs") {
					im := i.(pyx.M)
					if pyx.GetS(im, "valueSource") == "entity" {
						bindings = append(bindings, binding{pyx.GetS(im, "entityId"), pyx.GetS(im, "field")})
					}
				}
				if chain := pyx.GetM(row, "calculationChain"); chain != nil {
					for _, n := range pyx.GetL(chain, "nodes") {
						for _, i := range pyx.GetL(n.(pyx.M), "inputs") {
							im := i.(pyx.M)
							if pyx.GetS(im, "source") == "entity" {
								bindings = append(bindings, binding{pyx.GetS(im, "entityId"), pyx.GetS(im, "field")})
							}
						}
					}
				}
				if qb := pyx.GetM(row, "projectQuantityBinding"); qb != nil && pyx.GetS(qb, "entityId") != "" {
					bindings = append(bindings, binding{pyx.GetS(qb, "entityId"), pyx.GetS(qb, "field")})
				}
				for _, b := range bindings {
					key := b.eid + ":" + b.field
					if seenEC[key] {
						continue
					}
					seenEC[key] = true
					entity := entities[b.eid]
					entityChecks = append(entityChecks, pyx.M{"entityId": b.eid, "field": b.field, "verdict": "pass",
						"reason": "Синтетическая проверка размера", "checkedSourceRefs": pyx.Get(entity, "sourceRefs"),
						"checkedAnswers": pyx.L{}})
				}
			}
			findingChecks := pyx.L{}
			for _, f := range pyx.GetL(data, "findings") {
				findingChecks = append(findingChecks, pyx.M{"findingId": pyx.Get(f.(pyx.M), "id"),
					"status": "suitable", "reason": "Synthetic reference check"})
			}
			output = pyx.M{"rowChecks": rowChecks, "entityChecks": entityChecks,
				"findingChecks": findingChecks, "coverage": coverage, "unknowns": pyx.L{},
				"ruleChecks": checks, "summary": "Синтетическая проверка выполнена"}
		}
		wire := pyx.M{"contractVersion": three.LoadContract()["version"], "role": role,
			"inputSnapshotSha256": pyx.Get(packet, "inputSnapshotSha256"), "partId": pyx.Get(packet, "partId"),
			"outputs": output}
		if mutate != nil {
			mutate(packet, wire)
		}
		return pyx.M{"id": "synthetic", "model": pyx.Get(body, "model"), "status": "completed",
			"incomplete_details": nil, "usage": pyx.M{"input_tokens": int64(1), "output_tokens": int64(1)},
			"output": pyx.L{pyx.M{"type": "message", "content": pyx.L{
				pyx.M{"type": "output_text", "text": canonjson.MustCanonical(wire)}}}}}, nil
	}
}

func parseJSON(text string) (any, error) { return canonjson.ParseCanonical([]byte(text)) }

func itoa(n int) string {
	digits := "0"
	if n > 0 {
		digits = ""
		for n > 0 {
			digits = string(rune('0'+n%10)) + digits
			n /= 10
		}
	}
	return digits
}

// baseRow — порт test_three_agent_contract.row (composer-строка без
// wire-констант: kind/scope/quantity добавляет код expand).
func baseRow() pyx.M {
	return pyx.M{"id": "r", "name": "Работа", "objectId": "object",
		"operationKey": "fixture", "section": "Фасады", "unit": "m2",
		"operationChoice": pyx.M{"id": "FACADE-PAINT", "method": "RECT-AREA",
			"reason": "Подтверждённая операция и геометрия синтетического примера.", "quantityParameterId": nil},
		"customFormula": nil,
		"inputs":        pyx.L{}, "calculationChain": nil, "entityIds": pyx.L{"surface"},
		"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": int64(1)}},
		"ruleRefs":   pyx.L{"ENG-SOURCE"}, "conservationKind": "ремонт",
		"classificationReason": "Работы указаны в задании", "workZone": "фасад",
		"workZoneReason": "Наружная поверхность стены", "projectQuantityBinding": nil,
		"constraintRefs": pyx.L{}, "remarkIds": pyx.L{},
		"technologyBasis": pyx.L{pyx.M{"fileId": "f", "page": int64(1)}},
		"note":            "", "technologyNote": "",
		"catalogueMatch":        pyx.M{"status": "not_found", "entryId": nil, "reason": "Нет подходящей записи"},
		"catalogueParameterIds": pyx.L{}, "internetFindingIds": pyx.L{}, "objectProvisionIds": pyx.L{},
		"consumptionNormId": nil, "requiresDesignerApproval": false,
		"designerApprovalRef": nil, "forbiddenForHeritage": false, "coveredByNorm": false}
}

func prepareFixtureData(t *testing.T) (pyx.M, map[string][]byte, int) {
	t.Helper()
	data := fixturePDFData()
	dir := t.TempDir()
	local := dir + "/original"
	if err := writeFile(local, data); err != nil {
		t.Fatal(err)
	}
	originals := []prep.Original{{ID: "f", Path: "sheet.pdf", LocalPath: local, Size: int64(len(data)), SHA256: prep.Digest(data)}}
	prepared, blobs, err := prep.Prepare(originals, prep.Options{Limits: prep.DefaultLimits(), UseOcr: false})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if prepared["status"] != "prepared" {
		t.Fatalf("status=%v", prepared["status"])
	}
	return prepared, blobs, len(data)
}

// fixturePDFData — 2-страничный PDF с текстом на первой странице.
func fixturePDFData() []byte {
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 5 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 4 0 R >>",
		"",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents 6 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
	streams := map[int]string{
		4: "BT /F1 12 Tf 72 720 Td (Surface length 2 height 5; page 1) Tj 0 -20 Td (OKN fixture length 2 width 5) Tj ET",
		6: "",
	}
	var buf []byte
	buf = append(buf, "%PDF-1.4\n"...)
	offsets := []int{0}
	for i := range objects {
		n := i + 1
		offsets = append(offsets, len(buf))
		buf = append(buf, fmt.Sprintf("%d 0 obj\n", n)...)
		if stream, ok := streams[n]; ok {
			buf = append(buf, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream)...)
		} else {
			buf = append(buf, objects[i]...)
		}
		buf = append(buf, "\nendobj\n"...)
	}
	xref := len(buf)
	buf = append(buf, fmt.Sprintf("xref\n0 %d\n", len(objects)+1)...)
	buf = append(buf, "0000000000 65535 f \n"...)
	for _, off := range offsets[1:] {
		buf = append(buf, fmt.Sprintf("%010d 00000 n \n", off)...)
	}
	buf = append(buf, fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)...)
	return buf
}

func writeFile(path string, data []byte) error { return os.WriteFile(path, data, 0o600) }

var _ = processing.MaxPages
var _ = contracts.NewBlock
var _ = formula.Pin
var _ = vor.POLICY

func TestEntryPointUsesExactlyThreeRoles(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	// inputSha256 как в фикстуре python.
	prepared["inputSha256"] = canonjson.MustSha256(prepared)
	m := threeManifest(t, prepared, size)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, nil)
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"))
	}
	result := pyx.GetM(outcome, "result")
	rows := pyx.GetL(result, "rows")
	if len(rows) != 1 {
		t.Fatalf("rows=%d", len(rows))
	}
	row := rows[0].(pyx.M)
	if pyx.GetS(row, "status") != "confirmed" {
		t.Fatalf("row status=%v checks=%v", pyx.GetS(row, "status"), pyx.Get(row, "checks"))
	}
	if pyx.Str(pyx.Get(row, "quantity")) != "10" {
		t.Fatalf("quantity=%v", pyx.Get(row, "quantity"))
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d want 3 (reader/composer/reviewer)", len(requests))
	}
	roles := []string{}
	for _, r := range requests {
		roles = append(roles, pyx.GetS(r, "role"))
	}
	if roles[0] != "reader" || roles[1] != "composer" || roles[2] != "reviewer" {
		t.Fatalf("roles=%v", roles)
	}
	if pyx.Get(result, "backendDeliveryReady") != false {
		t.Fatal("backendDeliveryReady must be false before delivery")
	}
	if _, ok := result["cabinetProof"]; !ok {
		t.Fatal("cabinetProof missing")
	}
}

// sheetFixture — порт tests/test_source_inventory.sheet.
func sheetFixture(page int64) pyx.M {
	return pyx.M{"fileId": "f", "page": page, "title": "Synthetic sheet", "section": "AR",
		"documentCode": "SYN-AR", "sheetNumber": pyx.Str(page), "stage": "P", "date": "2026-10-01",
		"revision": "1", "edition": "current", "roles": pyx.L{"scope", "geometry", "technology", "restrictions"},
		"sheetTypes": pyx.L{"measurement", "cartogram"}, "suitability": "full",
		"reason":     "Synthetic readable dimensions and legend",
		"sourceRefs": pyx.L{pyx.M{"fileId": "f", "page": page, "region": nil}}}
}

func TestPipelineWithSourceInventoryPolicy(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	m["sourceInventoryPolicy"] = pyx.M{"version": "INZH-SOURCE-INVENTORY-2026.11-01.1", "mode": "explicit_sheet_roles"}
	m["rowBasisPolicy"] = pyx.M{"version": "INZH-ROW-BASIS-2026.11-01.1", "mode": "explicit_links"}
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, func(packet, wire pyx.M) {
		if pyx.GetS(packet, "role") != "reader" {
			return
		}
		scopePages := pyx.GetL(packet, "scopePages")
		items := pyx.L{}
		for _, sp := range scopePages {
			sm := sp.(pyx.M)
			items = append(items, sheetFixture(pyx.Num(pyx.Get(sm, "page"))))
		}
		pyx.GetM(wire, "outputs")["sheetInventory"] = items
		pyx.GetM(wire, "outputs")["sheetRegister"] = pyx.L{}
		pyx.GetM(wire, "outputs")["sectionNeeds"] = pyx.L{}
	})
	job := pyxMap("job")
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"))
	}
	result := pyx.GetM(outcome, "result")
	rows := pyx.GetL(result, "rows")
	if len(rows) != 1 || pyx.Str(pyx.Get(rows[0].(pyx.M), "quantity")) != "10" {
		t.Fatalf("rows=%v", rows)
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d want 3", len(requests))
	}
	inv := pyx.GetM(result, "sourceInventory")
	if inv == nil || pyx.Num(pyx.Get(inv, "newModelCalls")) != 0 {
		t.Fatalf("sourceInventory=%v", inv)
	}
	if !pyx.GetB(inv, "readingComplete") {
		t.Error("readingComplete expected")
	}
	// rowBasis приложен с нулевыми вызовами.
	basis := pyx.GetM(result, "rowBasis")
	if basis == nil || pyx.Num(pyx.Get(basis, "newModelCalls")) != 0 {
		t.Fatalf("rowBasis=%v", basis)
	}
	// Идентификация листов в отчёте.
	pages := pyx.GetL(inv, "pages")
	if len(pages) == 0 || pyx.GetS(pages[0].(pyx.M), "versionStatus") != "working" {
		t.Fatalf("inventory pages=%v", pages)
	}
}

func digestOf2(v any) string { return canonjson.MustSha256(v) }

func pyxMap(id string) pyx.M { return pyx.M{"id": id} }

// fixturePDFPages — N-страничный PDF с текстом на каждой странице.
func fixturePDFPages(pages int) []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	kids := ""
	pageObjs := []string{}
	for i := 1; i <= pages; i++ {
		kids += fmt.Sprintf("%d 0 R ", 2+i)
		pageObjs = append(pageObjs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>", 3+pages*2, 2+pages+i))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, pages)
	fontObj := fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	var all []string
	all = append(all, objects...)
	for _, p := range pageObjs {
		all = append(all, p)
	}
	for i := 1; i <= pages; i++ {
		all = append(all, "")
	}
	all = append(all, fontObj)
	var buf []byte
	buf = append(buf, "%PDF-1.4\n"...)
	offsets := []int{0}
	streams := map[int]string{}
	for i := 1; i <= pages; i++ {
		streams[2+pages+i] = fmt.Sprintf("BT /F1 12 Tf 72 720 Td (Surface length 2 height 5; page %d) Tj ET", i)
	}
	for i, body := range all {
		n := i + 1
		offsets = append(offsets, len(buf))
		buf = append(buf, fmt.Sprintf("%d 0 obj\n", n)...)
		if stream, ok := streams[n]; ok {
			buf = append(buf, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream)...)
		} else {
			buf = append(buf, body...)
		}
		buf = append(buf, "\nendobj\n"...)
	}
	xref := len(buf)
	buf = append(buf, fmt.Sprintf("xref\n0 %d\n", len(all)+1)...)
	buf = append(buf, "0000000000 65535 f \n"...)
	for _, off := range offsets[1:] {
		buf = append(buf, fmt.Sprintf("%010d 00000 n \n", off)...)
	}
	buf = append(buf, fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(all)+1, xref)...)
	return buf
}

func prepareFixturePages(t *testing.T, pages int) (pyx.M, map[string][]byte, int) {
	t.Helper()
	data := fixturePDFPages(pages)
	local := t.TempDir() + "/original"
	if err := writeFile(local, data); err != nil {
		t.Fatal(err)
	}
	prepared, blobs, err := prep.Prepare([]prep.Original{{ID: "f", Path: "sheet.pdf", LocalPath: local,
		Size: int64(len(data)), SHA256: prep.Digest(data)}}, prep.Options{Limits: prep.DefaultLimits(), UseOcr: false})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	return prepared, blobs, len(data)
}

// repairTransport — порт tests/test_three_agent_repair.case с add+rule.
func repairTransport(t *testing.T, requests *[]pyx.M, base three.Transport) three.Transport {
	return func(body pyx.M) (pyx.M, error) {
		res, err := base(body)
		if err != nil {
			return nil, err
		}
		userPart := pyx.GetL(body, "input")[1].(pyx.M)
		contentParts := pyx.Get(userPart, "content").([]any)
		packetAny, err := parseJSON(pyx.GetS(contentParts[0].(pyx.M), "text"))
		if err != nil {
			return nil, err
		}
		packet := packetAny.(pyx.M)
		outList := pyx.GetL(res, "output")
		wireAny, err := parseJSON(pyx.GetS(pyx.GetL(outList[0].(pyx.M), "content")[0].(pyx.M), "text"))
		if err != nil {
			return nil, err
		}
		wire := wireAny.(pyx.M)
		partID := pyx.GetS(packet, "partId")
		isRepair := len(partID) >= len("repair1") && partID[:len("repair1")] == "repair1"
		hasR0 := false
		for _, r := range pyx.GetL(pyx.GetM(packet, "data"), "rows") {
			if pyx.GetS(r.(pyx.M), "id") == "r0" {
				hasR0 = true
			}
		}
		if pyx.GetS(packet, "role") == "reviewer" && hasR0 && partID == "p0001" {
			out := pyx.GetM(wire, "outputs")
			for _, c := range pyx.GetL(out, "rowChecks") {
				cm := c.(pyx.M)
				if pyx.GetS(cm, "rowId") == "r0" {
					cm["verdict"] = "needs_review"
					cm["reason"] = "Уточнить предусмотренную документом подготовку поверхности."
				}
			}
			ruleChecks := pyx.GetL(out, "ruleChecks")
			ruleChecks[0].(pyx.M)["status"] = "needs_review"
			ruleChecks[0].(pyx.M)["rowIds"] = pyx.L{"r0"}
			ruleChecks[0].(pyx.M)["reason"] = "Не учтена подготовка поверхности."
		}
		if pyx.GetS(packet, "role") == "composer" && partID == "repair1" {
			out := pyx.GetM(wire, "outputs")
			planIDs := map[string]bool{}
			for _, id := range pyx.ToStrList(pyx.Get(pyx.GetM(pyx.GetM(packet, "data"), "repairPlan"), "rowIds")) {
				planIDs[id] = true
			}
			kept := pyx.L{}
			for _, r := range pyx.GetL(out, "rows") {
				if planIDs[pyx.GetS(r.(pyx.M), "id")] {
					kept = append(kept, r)
				}
			}
			for _, rAny := range kept {
				rAny.(pyx.M)["name"] = "Окраска: уточнён состав подготовки"
			}
			// add: новая строка подготовки.
			if len(kept) > 0 {
				newRow := canonCopyM(kept[0].(pyx.M))
				newRow["id"] = "new-cleaning"
				newRow["operationKey"] = "clean-surface"
				newRow["name"] = "Подготовка поверхности"
				pyx.GetM(newRow, "operationChoice")["id"] = "FACADE-CLEAN"
				kept = append(kept, newRow)
			}
			out["rows"] = kept
		}
		text := canonjson.MustCanonical(wire)
		pyx.GetL(outList[0].(pyx.M), "content")[0].(pyx.M)["text"] = text
		_ = isRepair
		return res, nil
	}
}

func canonCopyM(m pyx.M) pyx.M {
	v, err := canonjson.ParseCanonical([]byte(canonjson.MustCanonical(m)))
	if err != nil {
		panic(err)
	}
	return v.(pyx.M)
}

func TestRepairOneScopedCycleThenConfirmation(t *testing.T) {
	// 6 страниц = 2 части при pagesPerPart=5 (топология кейса: p0001 + p0002).
	prepared, blobs, size := prepareFixturePages(t, 6)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	m["threeAgentRepairPolicy"] = pyx.DeepCopy(three.RepairPolicyDbg())
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	base := syntheticTransport(t, &requests, nil)
	transport := repairTransport(t, &requests, base)
	job := pyxMap("job")
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	result := pyx.GetM(outcome, "result")
	rows := pyx.GetL(result, "rows")
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v diagnostic=%v issues=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"), pyx.Get(result, "issues"))
	}
	if len(rows) != 3 {
		t.Fatalf("status=%v issue=%v diag=%v issues=%v rows=%d want 3", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"), pyx.Get(outcome, "diagnostic"), pyx.Get(result, "issues"), len(rows))
	}
	for i, rowAny := range rows {
		row := rowAny.(pyx.M)
		if pyx.GetS(row, "status") != "confirmed" || pyx.Str(pyx.Get(row, "quantity")) != "10" {
			t.Fatalf("row%d status=%v quantity=%v checks=%v", i, pyx.GetS(row, "status"), pyx.Get(row, "quantity"), pyx.Get(row, "checks"))
		}
	}
	report := pyx.GetM(result, "automaticRepair")
	if report == nil {
		t.Fatal("automaticRepair missing")
	}
	if pyx.Num(pyx.Get(report, "usedCycles")) != 1 || pyx.GetS(report, "status") != "resolved" {
		t.Fatalf("repair report=%v", report)
	}
	if len(q.repairLedger) != 1 {
		t.Fatalf("ledger=%d", len(q.repairLedger))
	}
	// Ровно один composer-вызов repair1.
	repairCalls := 0
	for _, r := range requests {
		if pyx.GetS(r, "role") == "composer" && pyx.GetS(r, "partId") == "repair1" {
			repairCalls++
		}
	}
	if repairCalls != 1 {
		t.Fatalf("repair composer calls=%d", repairCalls)
	}
}

// TestUnchangedContinuationNeedsNoCalls — порт
// test_unchanged_and_technical_answer_need_no_calls_or_originals.
func TestUnchangedContinuationNeedsNoCalls(t *testing.T) {
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	parentQueue := newMemoryQueue(prepared, blobs)
	var parentRequests []pyx.M
	parentTransport := syntheticTransport(t, &parentRequests, nil)
	parentOutcome := three.Execute(parentQueue, pyxMap("job"), m, prepared, three.ExecuteOptions{Transport: parentTransport})
	if pyx.GetS(parentOutcome, "status") != "calculated_draft" {
		t.Fatalf("parent status=%v issue=%v", pyx.GetS(parentOutcome, "status"), pyx.GetS(parentOutcome, "issue"))
	}

	// child: тот же комплект, новый jobId, resume+pin.
	source := pyx.M{"manifest": pyx.DeepCopyM(m), "prepared": pyx.DeepCopyM(prepared), "outcome": pyx.DeepCopyM(parentOutcome)}
	childManifest := pyx.DeepCopyM(m)
	childManifest["jobId"] = "child"
	childManifest["resume"] = pyx.M{"parentJobId": "job", "phase": "vor-agent",
		"threeAgent": three.ContinuationPinDbg(pyx.GetM(source, "manifest"), pyx.GetM(source, "prepared"), pyx.GetM(source, "outcome"))}

	childQueue := newMemoryQueue(prepared, blobs)
	// Копируем сохранённые вызовы родителя (replay).
	for phase, record := range parentQueue.records {
		childQueue.records[phase] = pyx.DeepCopyM(record)
	}
	var childRequests []pyx.M
	failTransport := func(body pyx.M) (pyx.M, error) {
		childRequests = append(childRequests, pyx.M{"forbidden": true})
		return nil, fmt.Errorf("forbidden new provider call")
	}
	childOutcome := three.Execute(childQueue, pyxMap("child"), childManifest, prepared,
		three.ExecuteOptions{Transport: failTransport, ReplayOnly: true, Continuation: source})
	if len(childRequests) != 0 {
		t.Fatalf("new provider calls in unchanged continuation: %d", len(childRequests))
	}
	if pyx.GetS(childOutcome, "status") != "calculated_draft" {
		t.Fatalf("child status=%v issue=%v diag=%v childRequests=%d", pyx.GetS(childOutcome, "status"), pyx.GetS(childOutcome, "issue"), pyx.Get(childOutcome, "diagnostic"), len(childRequests))
	}
	result := pyx.GetM(childOutcome, "result")
	rows := pyx.GetL(result, "rows")
	if len(rows) != 1 || pyx.GetS(rows[0].(pyx.M), "status") != "confirmed" ||
		pyx.Str(pyx.Get(rows[0].(pyx.M), "quantity")) != "10" {
		t.Fatalf("child rows=%v", rows)
	}
	// Продолжение отчиталось о переиспользовании.
	cont := pyx.GetM(result, "continuation")
	if cont == nil {
		t.Fatal("continuation report missing")
	}
	if len(pyx.ToStrList(pyx.Get(cont, "reusedReaderParts"))) == 0 {
		t.Fatalf("reusedReaderParts empty: %v", cont)
	}
}

// sheetFixtureSection — sheet() с явной секцией.
func sheetFixtureSection(page int64, section string) pyx.M {
	s := sheetFixture(page)
	s["section"] = section
	return s
}

// coordinationRun — порт run_fixture из tests/test_work_coordination.py.
func coordinationRun(t *testing.T, review, phase, ancillaryPending bool) (pyx.M, pyx.M, []pyx.M) {
	t.Helper()
	prepared, blobs, size := prepareFixtureData(t)
	prepared["inputSha256"] = digestOf2(prepared)
	m := threeManifest(t, prepared, size)
	m["sourceInventoryPolicy"] = pyx.M{"version": "INZH-SOURCE-INVENTORY-2026.11-01.1", "mode": "explicit_sheet_roles"}
	m["rowBasisPolicy"] = pyx.M{"version": "INZH-ROW-BASIS-2026.11-01.1", "mode": "explicit_links"}
	m["sectionCoordinationPolicy"] = pyx.DeepCopy(vor.SectionPolicy)
	m["ancillaryReviewPolicy"] = pyx.DeepCopy(vor.AncillaryPolicy)
	q := newMemoryQueue(prepared, blobs)
	var requests []pyx.M
	transport := syntheticTransport(t, &requests, func(packet, wire pyx.M) {
		role := pyx.GetS(packet, "role")
		data := pyx.GetM(packet, "data")
		out := pyx.GetM(wire, "outputs")
		switch role {
		case "reader":
			scopePages := pyx.GetL(packet, "scopePages")
			second := pyx.DeepCopyM(pyx.GetL(out, "entities")[0].(pyx.M))
			second["id"] = "other-view"
			second["sourceRefs"] = pyx.L{scopePages[1]}
			out["entities"] = append(pyx.GetL(out, "entities"), second)
			items := pyx.L{}
			for _, sp := range scopePages {
				sm := sp.(pyx.M)
				section := "AR"
				if pyx.Num(pyx.Get(sm, "page")) != 1 {
					section = "KR"
				}
				items = append(items, sheetFixtureSection(pyx.Num(pyx.Get(sm, "page")), section))
			}
			out["sheetInventory"] = items
			out["sheetRegister"] = pyx.L{}
			out["sectionNeeds"] = pyx.L{}
		case "composer":
			rows := pyx.GetL(out, "rows")
			r0 := rows[0].(pyx.M)
			r1 := rows[1].(pyx.M)
			canonical := pyx.GetS(r0, "objectId")
			r1["objectId"] = canonical
			for _, r := range rows {
				r.(pyx.M)["operationKey"] = "paint-same-surface"
			}
			refs := pyx.L{}
			for _, r := range rows {
				refs = append(refs, pyx.GetL(r.(pyx.M), "sourceRefs")...)
			}
			ids := pyx.L{}
			for _, e := range pyx.GetL(data, "entities") {
				ids = append(ids, pyx.Get(e.(pyx.M), "id"))
			}
			g := pyx.M{"id": "same-physical-work", "canonicalEntityId": canonical, "entityIds": ids,
				"surfaceKey": "front", "surfaceEntityIds": ids, "operationKey": "paint-same-surface",
				"state": "new", "duration": "permanent", "ownerSection": "AR",
				"countedRowId": pyx.Get(r0, "id"), "referenceRowIds": pyx.L{pyx.Get(r1, "id")},
				"sourceRefs": refs, "reason": "Synthetic same surface and operation shown in two sections; AR owns the quantity."}
			out["sectionLinks"] = pyx.L{g}
			if phase {
				h := pyx.DeepCopyM(g)
				h["id"] = "temporary-existing"
				h["ownerSection"] = "KR"
				h["state"] = "existing"
				h["duration"] = "temporary"
				h["countedRowId"] = pyx.Get(r1, "id")
				h["referenceRowIds"] = pyx.L{}
				g["referenceRowIds"] = pyx.L{}
				out["sectionLinks"] = append(pyx.GetL(out, "sectionLinks"), h)
			}
			out["ancillaryChecks"] = pyx.L{pyx.M{"id": "no-scaffolds", "category": "scaffolding",
				"scope": "objects", "objectIds": pyx.L{canonical}, "decision": "not_required",
				"rowIds": pyx.L{}, "requirementIds": pyx.L{}, "assumptionIds": pyx.L{},
				"sourceRefs": pyx.L{refs[0]},
				"reason":     "Synthetic instruction explicitly places this operation at accessible ground level.", "needed": ""}}
			if ancillaryPending {
				c := pyx.GetL(out, "ancillaryChecks")[0].(pyx.M)
				c["decision"] = "included"
				c["rowIds"] = pyx.L{"r0"}
			}
		default: // reviewer
			aux := pyx.GetM(data, "coordinationAuxiliary")
			sectionChecks := pyx.L{}
			ancillaryReviews := pyx.L{}
			if review {
				for _, g := range pyx.GetL(aux, "sectionLinks") {
					gm := g.(pyx.M)
					sectionChecks = append(sectionChecks, pyx.M{"id": pyx.Get(gm, "id"), "verdict": "pass",
						"checkedSourceRefs": pyx.Get(gm, "sourceRefs"),
						"reason":            "Synthetic physical identity, state, lifetime, operation and owner checked."})
				}
			}
			for _, a := range pyx.GetL(aux, "ancillaryChecks") {
				am := a.(pyx.M)
				verdict := "pass"
				if ancillaryPending {
					verdict = "needs_review"
				}
				ancillaryReviews = append(ancillaryReviews, pyx.M{"id": pyx.Get(am, "id"), "verdict": verdict,
					"checkedSourceRefs": pyx.Get(am, "sourceRefs"),
					"reason":            "Synthetic applicability checked against project instruction."})
			}
			out["sectionChecks"] = sectionChecks
			out["ancillaryReviews"] = ancillaryReviews
		}
	})
	job := pyx.M{"id": "job"}
	outcome := three.Execute(q, job, m, prepared, three.ExecuteOptions{Transport: transport})
	return m, outcome, requests
}

func TestCoordinationOneQuantityAndOriginalsImmutable(t *testing.T) {
	_, outcome, requests := coordinationRun(t, true, false, false)
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"))
	}
	result := pyx.GetM(outcome, "result")
	rows := pyx.GetL(result, "rows")
	if len(rows) != 2 {
		t.Fatalf("rows=%d", len(rows))
	}
	r0 := rows[0].(pyx.M)
	r1 := rows[1].(pyx.M)
	if pyx.Str(pyx.Get(r0, "quantity")) != "10" || pyx.Get(r1, "quantity") != nil {
		t.Fatalf("quantities=%v,%v", pyx.Get(r0, "quantity"), pyx.Get(r1, "quantity"))
	}
	if pyx.Str(pyx.Get(r1, "programCalculatedQuantity")) != "10" {
		t.Fatalf("programCalculatedQuantity=%v", pyx.Get(r1, "programCalculatedQuantity"))
	}
	ref := pyx.GetM(r1, "sectionReference")
	if ref == nil || pyx.GetS(ref, "countedRowId") != "r0" {
		t.Fatalf("sectionReference=%v", ref)
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d want 3", len(requests))
	}
	groups := pyx.GetL(pyx.GetM(result, "engineeringEvidence"), "objectGroups")
	if len(groups) == 0 || pyx.GetS(groups[0].(pyx.M), "status") != "single_count_verified" {
		t.Fatalf("objectGroups=%v", groups)
	}
}

func TestCoordinationNoUnverifiedSuppression(t *testing.T) {
	_, outcome, requests := coordinationRun(t, false, false, false)
	rows := pyx.GetL(pyx.GetM(outcome, "result"), "rows")
	if len(rows) != 2 {
		t.Fatalf("rows=%d", len(rows))
	}
	for _, r := range rows {
		rm := r.(pyx.M)
		if pyx.Get(rm, "quantity") != nil {
			t.Fatalf("quantity=%v want nil", pyx.Get(rm, "quantity"))
		}
		if pyx.Has(rm, "sectionReference") {
			t.Fatal("sectionReference must be absent")
		}
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d want 3", len(requests))
	}
}

func TestCoordinationSeparateStatesAndLifetimes(t *testing.T) {
	_, outcome, _ := coordinationRun(t, true, true, false)
	if pyx.GetS(outcome, "status") != "calculated_draft" {
		t.Fatalf("status=%v issue=%v", pyx.GetS(outcome, "status"), pyx.GetS(outcome, "issue"))
	}
	result := pyx.GetM(outcome, "result")
	rows := pyx.GetL(result, "rows")
	if pyx.Str(pyx.Get(rows[0].(pyx.M), "quantity")) != "10" || pyx.Str(pyx.Get(rows[1].(pyx.M), "quantity")) != "10" {
		t.Fatalf("quantities=%v,%v", pyx.Get(rows[0].(pyx.M), "quantity"), pyx.Get(rows[1].(pyx.M), "quantity"))
	}
	if got := pyx.ToStrList(pyx.Get(pyx.GetM(result, "sectionCoordination"), "referenceRowIds")); len(got) != 0 {
		t.Fatalf("referenceRowIds=%v", got)
	}
}

func TestCoordinationUnverifiedAncillaryBlocksOnlyItsRow(t *testing.T) {
	_, outcome, requests := coordinationRun(t, true, true, true)
	result := pyx.GetM(outcome, "result")
	rows := pyx.GetL(result, "rows")
	r0 := rows[0].(pyx.M)
	r1 := rows[1].(pyx.M)
	if pyx.Get(r0, "quantity") != nil {
		t.Fatalf("r0 quantity=%v want nil", pyx.Get(r0, "quantity"))
	}
	if pyx.Str(pyx.Get(r1, "quantity")) != "10" {
		t.Fatalf("r1 quantity=%v", pyx.Get(r1, "quantity"))
	}
	if !containsStrT(pyx.ToStrList(pyx.Get(r0, "checks")), "ancillary_applicability_pending") {
		t.Fatalf("r0 checks=%v", pyx.Get(r0, "checks"))
	}
	if pyx.Str(pyx.Get(r0, "programCalculatedQuantity")) != "10" {
		t.Fatalf("r0 programCalculatedQuantity=%v", pyx.Get(r0, "programCalculatedQuantity"))
	}
	if len(requests) != 3 {
		t.Fatalf("requests=%d want 3", len(requests))
	}
}

func containsStrT(l []string, s string) bool {
	for _, v := range l {
		if v == s {
			return true
		}
	}
	return false
}
