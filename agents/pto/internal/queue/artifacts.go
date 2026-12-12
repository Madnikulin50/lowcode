package queue

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
)

// StageArtifact — строка inzh.stage_artifacts.
type StageArtifact struct {
	JobID          string
	Stage          string
	ArtifactSHA256 string
	Artifact       json.RawMessage
	Validation     map[string]any
}

// Prepared — порт prepared: метаданные подготовки по хешу входа.
func (q *Queue) Prepared(db *sql.DB, job *Job, inputSHA string) (map[string]any, error) {
	var raw []byte
	err := db.QueryRow(`SELECT metadata_json FROM inzh.document_preparations WHERE job_id=$1 AND input_sha256=$2`,
		job.ID, inputSHA).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// SavePreparation — порт save_preparation: блобы страниц + неизменяемая метадата.
func (q *Queue) SavePreparation(db *sql.DB, job *Job, inputSHA string, metadata map[string]any, blobs map[string][]byte) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	for digest, content := range blobs {
		if sha256Hex(content) != digest {
			return errors.New("page_blob_hash_mismatch")
		}
	}
	metaRaw, err := canonjson.MarshalClean(metadata)
	if err != nil {
		return err
	}
	metaSHA := canonjson.Sha256String(string(metaRaw))
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Текущая аренда должна держаться и внутри транзакции артефакта.
	if err := q.lease(tx, job); err != nil {
		return err
	}
	for digest, content := range blobs {
		if _, err := tx.Exec(`INSERT INTO inzh.page_blobs(sha256,content) VALUES($1,$2) ON CONFLICT DO NOTHING`, digest, content); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`INSERT INTO inzh.document_preparations(job_id,input_sha256,artifact_sha256,metadata_json) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
		job.ID, inputSHA, metaSHA, metaRaw); err != nil {
		return err
	}
	var saved string
	if err := tx.QueryRow(`SELECT artifact_sha256 FROM inzh.document_preparations WHERE job_id=$1 AND input_sha256=$2`,
		job.ID, inputSHA).Scan(&saved); err != nil {
		return err
	}
	if saved != metaSHA {
		return errors.New("immutable_preparation_conflict")
	}
	pages, _ := metadata["pages"].([]any)
	for _, p := range pages {
		page, _ := p.(map[string]any)
		if page == nil {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO inzh.preparation_pages(job_id,input_sha256,page_id,blob_sha256) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
			job.ID, inputSHA, fmt.Sprint(page["id"]), fmt.Sprint(page["pagePdfSha256"])); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PreparedBlob — порт prepared_blob: неизменяемый блоб страницы с проверкой хеша.
func (q *Queue) PreparedBlob(db *sql.DB, job *Job, inputSHA, pageID string) ([]byte, error) {
	var content []byte
	var digest string
	err := db.QueryRow(`SELECT b.content,b.sha256 FROM inzh.preparation_pages p JOIN inzh.page_blobs b ON b.sha256=p.blob_sha256
		WHERE p.job_id=$1 AND p.input_sha256=$2 AND p.page_id=$3`, job.ID, inputSHA, pageID).Scan(&content, &digest)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("prepared_page_missing")
	}
	if err != nil {
		return nil, err
	}
	if sha256Hex(content) != digest {
		return nil, errors.New("page_blob_hash_mismatch")
	}
	return content, nil
}

// SaveRulePlan — порт save_rule_plan.
func (q *Queue) SaveRulePlan(db *sql.DB, job *Job, plan map[string]any) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	raw, err := canonjson.MarshalClean(plan)
	if err != nil {
		return err
	}
	if _, err := db.Exec(`INSERT INTO inzh.rule_plans(job_id,rule_version,bundle_sha256,plan_json) VALUES($1,$2,$3,$4) ON CONFLICT(job_id) DO NOTHING`,
		job.ID, fmt.Sprint(plan["version"]), fmt.Sprint(plan["bundleSha256"]), raw); err != nil {
		return err
	}
	var saved string
	if err := db.QueryRow(`SELECT bundle_sha256 FROM inzh.rule_plans WHERE job_id=$1`, job.ID).Scan(&saved); err != nil {
		return err
	}
	if saved != fmt.Sprint(plan["bundleSha256"]) {
		return errors.New("immutable_rule_plan_conflict")
	}
	return nil
}

// SaveStageArtifact — порт save_stage_artifact (+hook журнала чтения).
func (q *Queue) SaveStageArtifact(db *sql.DB, job *Job, stage string, artifact, validation map[string]any) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	artRaw, err := canonjson.MarshalClean(artifact)
	if err != nil {
		return err
	}
	valRaw, err := canonjson.MarshalClean(validation)
	if err != nil {
		return err
	}
	if _, err := db.Exec(`INSERT INTO inzh.stage_artifacts(job_id,stage,artifact_sha256,artifact_json,validation_json) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`,
		job.ID, stage, fmt.Sprint(validation["artifactSha256"]), artRaw, valRaw); err != nil {
		return err
	}
	if hook := job.Runtime.ReaderJournalHook; hook != nil {
		hook(stage, artifact, validation)
	}
	return nil
}

// threeRepairRoot — проверка родословной корня ремонтного бюджета (recursive CTE).
func (q *Queue) threeRepairRoot(tx *sql.Tx, job *Job, rootID string) error {
	var id string
	err := tx.QueryRow(`WITH RECURSIVE lineage AS (
		SELECT id,kit_id,manifest_json::jsonb #>> '{resume,parentJobId}' AS parent,0 AS depth FROM inzh.jobs WHERE id=$1
		UNION ALL SELECT j.id,j.kit_id,j.manifest_json::jsonb #>> '{resume,parentJobId}',l.depth+1
		FROM inzh.jobs j JOIN lineage l ON j.id=l.parent AND j.kit_id=l.kit_id WHERE l.depth<100)
		SELECT id FROM lineage WHERE id=$2`, job.ID, rootID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("three_agent_repair_root_invalid")
	}
	return err
}

// GetThreeRepair — порт get_three_repair.
func (q *Queue) GetThreeRepair(db *sql.DB, job *Job, rootID string) (map[string]any, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.threeRepairRoot(tx, job, rootID); err != nil {
		return nil, err
	}
	var raw []byte
	err = tx.QueryRow(`SELECT artifact_json FROM inzh.stage_artifacts WHERE job_id=$1 AND stage='repair-budget.three.v1' ORDER BY created_at LIMIT 1`, rootID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, tx.Commit()
}

// ClaimThreeRepair — порт claim_three_repair: advisory lock сериализует
// одновременные продолжения на одном корне.
func (q *Queue) ClaimThreeRepair(db *sql.DB, job *Job, rootID, planSHA string) (map[string]any, error) {
	if err := q.Renew(db, job); err != nil {
		return nil, err
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.threeRepairRoot(tx, job, rootID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(87361004,hashtext($1))`, rootID); err != nil {
		return nil, err
	}
	var raw []byte
	err = tx.QueryRow(`SELECT artifact_json FROM inzh.stage_artifacts WHERE job_id=$1 AND stage='repair-budget.three.v1' ORDER BY created_at LIMIT 1`, rootID).Scan(&raw)
	if err == nil {
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			return nil, err
		}
		return m, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	value := map[string]any{
		"version":      "INZH-THREE-REPAIR-2026.10-29.1",
		"rootJobId":    rootID,
		"attemptJobId": job.ID,
		"planSha256":   planSHA,
	}
	digest, err := canonjson.Sha256(value)
	if err != nil {
		return nil, err
	}
	value["sha256"] = digest
	valJSON, _ := canonjson.MarshalClean(map[string]any{"passed": true, "programOnly": true, "artifactSha256": digest})
	artJSON, _ := canonjson.MarshalClean(value)
	if _, err := tx.Exec(`INSERT INTO inzh.stage_artifacts(job_id,stage,artifact_sha256,artifact_json,validation_json) VALUES($1,'repair-budget.three.v1',$2,$3,$4)`,
		rootID, digest, artJSON, valJSON); err != nil {
		return nil, err
	}
	return value, tx.Commit()
}

// ReaderArtifacts — порт reader_artifacts: неизменяемые результаты чтения.
func (q *Queue) ReaderArtifacts(db *sql.DB, job *Job) ([]StageArtifact, error) {
	rows, err := db.Query(`SELECT stage,artifact_json,validation_json FROM inzh.stage_artifacts WHERE job_id=$1 AND
		(stage='extractor-a' OR stage='independent-b' OR stage LIKE 'extractor-a.p%' OR stage LIKE 'independent-b.p%') ORDER BY stage`, job.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

func scanArtifacts(rows *sql.Rows) ([]StageArtifact, error) {
	var out []StageArtifact
	for rows.Next() {
		var a StageArtifact
		var val []byte
		if err := rows.Scan(&a.Stage, &a.Artifact, &val); err != nil {
			return nil, err
		}
		var v map[string]any
		if err := json.Unmarshal(val, &v); err != nil {
			return nil, err
		}
		a.Validation = v
		out = append(out, a)
	}
	return out, rows.Err()
}

// InventoryScopeContext — порт inventory_scope_context: подготовленная опись с проверкой хеша.
func (q *Queue) InventoryScopeContext(db *sql.DB, job *Job) (map[string]any, error) {
	var metaSHA string
	var raw []byte
	err := db.QueryRow(`SELECT artifact_sha256,metadata_json FROM inzh.document_preparations WHERE job_id=$1 AND metadata_json->>'status'='prepared' ORDER BY input_sha256 LIMIT 1`, job.ID).Scan(&metaSHA, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if metaSHA != canonjson.Sha256String(string(raw)) {
		return nil, nil
	}
	return m, nil
}

// ReaderScopeContext — порт reader_scope_context: read-only входы аудита блокировки.
func (q *Queue) ReaderScopeContext(db *sql.DB, job *Job) (map[string]any, []any, error) {
	var metaSHA string
	var metaRaw []byte
	err := db.QueryRow(`SELECT artifact_sha256,metadata_json FROM inzh.document_preparations WHERE job_id=$1 AND metadata_json->>'status'='prepared' ORDER BY input_sha256 LIMIT 1`, job.ID).Scan(&metaSHA, &metaRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var artRaw []byte
	var valRaw []byte
	err = db.QueryRow(`SELECT artifact_json,validation_json FROM inzh.stage_artifacts WHERE job_id=$1 AND stage='inventory'`, job.ID).Scan(&artRaw, &valRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var prepared map[string]any
	if err := json.Unmarshal(metaRaw, &prepared); err != nil {
		return nil, nil, err
	}
	if metaSHA != canonjson.Sha256String(string(metaRaw)) {
		return nil, nil, nil
	}
	var artifact map[string]any
	var validation map[string]any
	if err := json.Unmarshal(artRaw, &artifact); err != nil {
		return nil, nil, err
	}
	if err := json.Unmarshal(valRaw, &validation); err != nil {
		return nil, nil, err
	}
	if validation["passed"] != true || fmt.Sprint(validation["artifactSha256"]) != canonjson.Sha256String(string(artRaw)) {
		return nil, nil, nil
	}
	outputs, _ := artifact["outputs"].([]any)
	return prepared, outputs, nil
}

// JobBrief — ограниченная выборка для диагностики.
type JobBrief struct {
	ID           string
	ManifestHash string
	ManifestJSON string
}

func scanJobBriefs(rows *sql.Rows) ([]JobBrief, error) {
	var out []JobBrief
	for rows.Next() {
		var b JobBrief
		if err := rows.Scan(&b.ID, &b.ManifestHash, &b.ManifestJSON); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// QuantityEvidenceJobs — порт quantity_evidence_jobs (read-only, 20 последних).
func (q *Queue) QuantityEvidenceJobs(db *sql.DB) ([]JobBrief, error) {
	rows, err := db.Query(`SELECT j.id,j.manifest_hash,j.manifest_json FROM inzh.jobs j JOIN inzh.execution_outcomes e ON e.job_id=j.id
		WHERE j.state IN ('done','failed','cancelled') AND e.outcome_json->'result'->>'verifiedEntitiesSha256' IS NOT NULL ORDER BY j.created_at DESC LIMIT 20`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobBriefs(rows)
}

// ReaderHistoryJobs — порт reader_history_jobs (10 последних).
func (q *Queue) ReaderHistoryJobs(db *sql.DB) ([]JobBrief, error) {
	rows, err := db.Query(`SELECT id,manifest_hash,manifest_json FROM inzh.jobs j WHERE state IN ('done','failed','cancelled')
		AND id ~ '^[a-f0-9-]{36}$' AND (
		EXISTS(SELECT 1 FROM inzh.agent_calls c WHERE c.job_id=j.id AND c.error_code LIKE 'compact_response_%%') OR
		EXISTS(SELECT 1 FROM inzh.stage_artifacts s WHERE s.job_id=j.id AND (s.stage='extractor-a' OR s.stage LIKE 'extractor-a.p%%' OR
			(s.stage LIKE 'inventory.p%%' AND (s.validation_json->'issues' ? 'batch_stage_validation_failed' OR
				s.validation_json->'issues' ? 'inventory_document_coverage_gap'))))) ORDER BY created_at DESC LIMIT 10`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobBriefs(rows)
}

// ReconciliationAuditArtifacts — порт reconciliation_audit_artifacts.
func (q *Queue) ReconciliationAuditArtifacts(db *sql.DB, job *Job) ([]StageArtifact, error) {
	rows, err := db.Query(`SELECT stage,artifact_json,validation_json FROM inzh.stage_artifacts WHERE job_id=$1 AND stage IN ('extractor-a','independent-b','compare-b.global') ORDER BY stage`, job.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

// ReconciliationGapJobs — порт reconciliation_gap_jobs.
func (q *Queue) ReconciliationGapJobs(db *sql.DB) ([]JobBrief, error) {
	rows, err := db.Query(`SELECT id,manifest_hash,manifest_json FROM inzh.jobs j WHERE state IN ('done','failed','cancelled') AND
		EXISTS(SELECT 1 FROM inzh.stage_artifacts s WHERE s.job_id=j.id AND s.stage='compare-b.global' AND s.validation_json->'issues' ? 'batch_entity_coverage_gap')
		ORDER BY created_at DESC LIMIT 3`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobBriefs(rows)
}

// ValidationAuditArtifacts — порт validation_audit_artifacts.
func (q *Queue) ValidationAuditArtifacts(db *sql.DB, job *Job) ([]StageArtifact, error) {
	rows, err := db.Query(`SELECT stage,artifact_json,validation_json FROM inzh.stage_artifacts WHERE job_id=$1 AND
		(stage='handoff' OR ((stage LIKE 'vor-agent.p%' OR stage LIKE 'inventory.p%' OR stage LIKE 'extractor-a.p%' OR stage LIKE 'independent-b.p%') AND
		(validation_json->'issues' ? 'batch_stage_validation_failed' OR validation_json->'issues' ? 'batch_row_owner_invalid' OR
			validation_json->'issues' ? 'inventory_document_coverage_gap'))) ORDER BY stage`, job.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanArtifacts(rows)
}

// SaveValidationDiagnostic — порт save_validation_diagnostic: append-only аудит.
func (q *Queue) SaveValidationDiagnostic(db *sql.DB, job *Job, sourceStage string, report map[string]any) error {
	digest, err := canonjson.Sha256(report)
	if err != nil {
		return err
	}
	stage := "diagnostic." + sourceStage + ".v1"
	artRaw, _ := canonjson.MarshalClean(report)
	valRaw, _ := canonjson.MarshalClean(map[string]any{"passed": false, "diagnosticOnly": true, "artifactSha256": digest})
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO inzh.stage_artifacts(job_id,stage,artifact_sha256,artifact_json,validation_json)
		SELECT $1,$2,$3,$4,$5 WHERE EXISTS(SELECT 1 FROM inzh.jobs j JOIN inzh.stage_artifacts a ON a.job_id=j.id
		WHERE j.id=$6 AND j.state IN ('done','failed','cancelled') AND a.stage=$7 AND a.artifact_sha256=$8) ON CONFLICT DO NOTHING`,
		job.ID, stage, digest, artRaw, valRaw, job.ID, sourceStage, fmt.Sprint(report["artifactSha256"])); err != nil {
		return err
	}
	var saved string
	if err := tx.QueryRow(`SELECT artifact_sha256 FROM inzh.stage_artifacts WHERE job_id=$1 AND stage=$2`, job.ID, stage).Scan(&saved); err != nil {
		return err
	}
	if saved != digest {
		return errors.New("diagnostic_receipt_conflict")
	}
	return tx.Commit()
}

// AgentCall — строка inzh.agent_calls.
type AgentCall struct {
	JobID           string
	Phase           string
	RequestSHA256   string
	Model           string
	StageName       string
	State           string
	ArtifactJSON    json.RawMessage
	RawOutputJSON   json.RawMessage
	ResponseJSON    map[string]any
	DurationMs      int
	ErrorCode       string
	UsageSent       bool
	ReusedFromJobID string
	CreatedAt       string
	FinishedAt      sql.NullString
}

func scanAgentCall(row interface{ Scan(...any) error }) (*AgentCall, error) {
	var c AgentCall
	var art, raw, resp []byte
	err := row.Scan(&c.JobID, &c.Phase, &c.RequestSHA256, &c.Model, &c.StageName, &c.State, &art, &raw, &resp,
		&c.DurationMs, &c.ErrorCode, &c.UsageSent, &c.ReusedFromJobID, &c.CreatedAt, &c.FinishedAt)
	if err != nil {
		return nil, err
	}
	c.ArtifactJSON = art
	c.RawOutputJSON = raw
	if len(resp) > 0 {
		var m map[string]any
		dec := json.NewDecoder(bytes.NewReader(resp))
		dec.UseNumber()
		if err := dec.Decode(&m); err == nil {
			c.ResponseJSON = m
		}
	}
	return &c, nil
}

const agentCallColumns = `job_id,phase,request_sha256,model,stage_name,state,artifact_json,raw_output_json,response_json,duration_ms,error_code,usage_sent,reused_from_job_id,created_at::text,finished_at::text`

// AgentCalls — порт agent_calls.
func (q *Queue) AgentCalls(db *sql.DB, job *Job) ([]*AgentCall, error) {
	rows, err := db.Query(`SELECT `+agentCallColumns+` FROM inzh.agent_calls WHERE job_id=$1 ORDER BY created_at,phase`, job.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*AgentCall
	for rows.Next() {
		c, err := scanAgentCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ReserveAgentCall — порт reserve_agent_call: идемпотентное бронирование вызова.
// Возвращает (запись, добавлено ли новое).
func (q *Queue) ReserveAgentCall(db *sql.DB, job *Job, phase, digest, model, stage string) (*AgentCall, bool, error) {
	if err := q.Renew(db, job); err != nil {
		return nil, false, err
	}
	tx, err := db.Begin()
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.lease(tx, job); err != nil {
		return nil, false, err
	}
	if reuse, ok := job.Runtime.ReusableCalls[phase]; ok {
		if reuse.State == "received" {
			if rj, _ := reuse.ResponseJSON["codecRecovery"]; rj != nil {
				digest = reuse.RequestSHA256
				model = reuse.Model
			}
		}
		usageSent := reuse.State == "completed"
		_, _ = tx.Exec(`INSERT INTO inzh.agent_calls(job_id,phase,request_sha256,model,stage_name,state,artifact_json,raw_output_json,response_json,duration_ms,error_code,usage_sent,finished_at,reused_from_job_id)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'',$11,now(),$12) ON CONFLICT DO NOTHING`,
			job.ID, phase, digest, model, stage, reuse.State, reuse.ArtifactJSON, reuse.RawOutputJSON,
			mustJSON(reuse.ResponseJSON), reuse.DurationMs, usageSent, reuse.ReusedFromJobID)
	}
	res, err := tx.Exec(`INSERT INTO inzh.agent_calls(job_id,phase,request_sha256,model,stage_name) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`,
		job.ID, phase, digest, model, stage)
	if err != nil {
		return nil, false, err
	}
	added, _ := res.RowsAffected()
	c, err := scanAgentCall(tx.QueryRow(`SELECT `+agentCallColumns+` FROM inzh.agent_calls WHERE job_id=$1 AND phase=$2`, job.ID, phase))
	if err != nil {
		return nil, false, err
	}
	return c, added == 1, tx.Commit()
}

func mustJSON(v map[string]any) []byte {
	if v == nil {
		return nil
	}
	b, _ := canonjson.MarshalClean(v)
	return b
}

// ResetUnconfirmedCalls — сброс вызовов без подтверждённого ответа
// (state requested/unknown/failed и raw_output_json IS NULL), а также записей
// received без JSON-объекта в text. Обрезанные по num_predict JSON-объекты
// ({...) сохраняются: AcceptOutput восстанавливает их через SalvageTruncatedJSON
// и RecoverReaderEnvelope без повторной генерации.
// Завершённые (completed) и валидные received ответы неизменяемы.
func (q *Queue) ResetUnconfirmedCalls(db *sql.DB, job *Job) (int64, error) {
	res, err := db.Exec(`DELETE FROM inzh.agent_calls
		WHERE job_id=$1 AND (
			(raw_output_json IS NULL AND state IN ('requested','unknown','failed'))
			OR (state='received' AND raw_output_json IS NOT NULL
				AND jsonb_typeof(raw_output_json->'text') = 'string'
				AND btrim(raw_output_json->>'text') NOT LIKE '{%')
		)`, job.ID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ReceiveAgentResponse — порт receive_agent_response: состояние requested → received.
func (q *Queue) ReceiveAgentResponse(db *sql.DB, job *Job, phase string, output map[string]any, response map[string]any, duration int) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.lease(tx, job); err != nil {
		return err
	}
	outRaw, _ := canonjson.MarshalClean(output)
	respRaw, _ := canonjson.MarshalClean(response)
	res, err := tx.Exec(`UPDATE inzh.agent_calls SET state='received',raw_output_json=$1,
		response_json=COALESCE(response_json,'{}'::jsonb) || $2,duration_ms=$3,finished_at=now()
		WHERE job_id=$4 AND phase=$5 AND state='requested'`, outRaw, respRaw, duration, job.ID, phase)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("immutable_agent_response_conflict")
	}
	return tx.Commit()
}

// FinishAgentCall — порт finish_agent_call.
func (q *Queue) FinishAgentCall(db *sql.DB, job *Job, phase, state string, artifact, response map[string]any, duration int, code string) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.lease(tx, job); err != nil {
		return err
	}
	artRaw, _ := canonjson.MarshalClean(artifact)
	respRaw, _ := canonjson.MarshalClean(response)
	res, err := tx.Exec(`UPDATE inzh.agent_calls SET state=$1,artifact_json=$2,
		response_json=COALESCE(response_json,'{}'::jsonb) || $3,duration_ms=$4,error_code=$5,finished_at=now()
		WHERE job_id=$6 AND phase=$7 AND state IN ('requested','received')`,
		state, artRaw, respRaw, duration, code, job.ID, phase)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("immutable_agent_call_conflict")
	}
	return tx.Commit()
}

// RecordAgentContext — порт record_agent_context: квитанция контекста, append-only.
func (q *Queue) RecordAgentContext(db *sql.DB, job *Job, phase string, receipt map[string]any) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	input, _ := receipt["input"].(map[string]any)
	reqHash := fmt.Sprint(input["requestHash"])
	patch, _ := canonjson.MarshalClean(map[string]any{"contextAudit": receipt})
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.lease(tx, job); err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE inzh.agent_calls SET response_json=COALESCE(response_json,'{}'::jsonb) || $1
		WHERE job_id=$2 AND phase=$3 AND state='requested' AND request_sha256=$4 AND NOT (COALESCE(response_json,'{}'::jsonb) ? 'contextAudit')`,
		patch, job.ID, phase, reqHash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("immutable_agent_context_conflict")
	}
	return tx.Commit()
}

// RecordBackgroundResponse — порт record_background_response (валидация чекпоинта
// выполняется вызывающим кодом через background_responses.Checkpoint).
func (q *Queue) RecordBackgroundResponse(db *sql.DB, job *Job, phase, digest string, checkpoint map[string]any) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	patch, _ := canonjson.MarshalClean(map[string]any{"backgroundResponse": checkpoint})
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.lease(tx, job); err != nil {
		return err
	}
	res, err := tx.Exec(`UPDATE inzh.agent_calls SET response_json=COALESCE(response_json,'{}'::jsonb) || $1
		WHERE job_id=$2 AND phase=$3 AND state='requested' AND request_sha256=$4 AND NOT (COALESCE(response_json,'{}'::jsonb) ? 'backgroundResponse')`,
		patch, job.ID, phase, digest)
	if err == nil {
		if n, _ := res.RowsAffected(); n == 1 {
			return tx.Commit()
		}
	}
	// Конфликт повторной доставки: проверяем, что записано именно это.
	var savedDigest string
	var resp []byte
	if err := tx.QueryRow(`SELECT request_sha256,response_json FROM inzh.agent_calls WHERE job_id=$1 AND phase=$2`, job.ID, phase).Scan(&savedDigest, &resp); err != nil {
		return err
	}
	var m map[string]any
	if err := json.Unmarshal(resp, &m); err != nil {
		return err
	}
	br, _ := m["backgroundResponse"].(map[string]any)
	if savedDigest != digest || fmt.Sprint(br) != fmt.Sprint(checkpoint) {
		return errors.New("immutable_background_response_conflict")
	}
	return tx.Commit()
}

// ContextAuditCalls — порт context_audit_calls.
func (q *Queue) ContextAuditCalls(db *sql.DB, offset, limit int) ([]map[string]any, error) {
	if limit <= 0 {
		limit = 25
	}
	rows, err := db.Query(`SELECT c.job_id,c.phase,c.request_sha256,c.model,c.stage_name,c.state,c.duration_ms,c.error_code,c.created_at::text,j.manifest_hash
		FROM inzh.agent_calls c JOIN inzh.jobs j ON j.id=c.job_id
		WHERE c.response_json ? 'contextAudit' ORDER BY c.created_at DESC,c.job_id,c.phase LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]any
	for rows.Next() {
		var jobID, phase, reqSHA, model, stageName, state, created, manifestHash string
		var duration int
		var errorCode string
		if err := rows.Scan(&jobID, &phase, &reqSHA, &model, &stageName, &state, &duration, &errorCode, &created, &manifestHash); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"jobId": jobID, "phase": phase, "requestSha256": reqSHA, "model": model,
			"stageName": stageName, "state": state, "durationMs": duration,
			"errorCode": errorCode, "createdAt": created, "manifestHash": manifestHash,
		})
	}
	return out, rows.Err()
}

// UsageSent — порт usage_sent.
func (q *Queue) UsageSent(db *sql.DB, job *Job, phase string) error {
	_, err := db.Exec(`UPDATE inzh.agent_calls SET usage_sent=true WHERE job_id=$1 AND phase=$2`, job.ID, phase)
	return err
}

// ExecutionOutcome — порт execution_outcome.
func (q *Queue) ExecutionOutcome(db *sql.DB, job *Job) (map[string]any, error) {
	var raw []byte
	err := db.QueryRow(`SELECT outcome_json FROM inzh.execution_outcomes WHERE job_id=$1`, job.ID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// SaveExecutionOutcome — порт save_execution_outcome: неизменяемый итог.
func (q *Queue) SaveExecutionOutcome(db *sql.DB, job *Job, outcome map[string]any) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	raw, err := canonjson.MarshalClean(outcome)
	if err != nil {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.lease(tx, job); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO inzh.execution_outcomes(job_id,outcome_json) VALUES($1,$2) ON CONFLICT DO NOTHING`, job.ID, raw); err != nil {
		return err
	}
	var saved []byte
	if err := tx.QueryRow(`SELECT outcome_json FROM inzh.execution_outcomes WHERE job_id=$1`, job.ID).Scan(&saved); err != nil {
		return err
	}
	var a, b any
	_ = json.Unmarshal(saved, &a)
	_ = json.Unmarshal(raw, &b)
	if canonjson.MustCanonical(a) != canonjson.MustCanonical(b) {
		return errors.New("immutable_execution_outcome_conflict")
	}
	return tx.Commit()
}

// ThreeRoleCheckpointSequence — порт three_role_checkpoint_sequence:
// максимальный номер checkpoint.three.NNNNNNNN (0, если нет).
func (q *Queue) ThreeRoleCheckpointSequence(db *sql.DB, job *Job) (int, error) {
	var n sql.NullInt64
	err := db.QueryRow(`SELECT max(substring(stage from 18)::integer) FROM inzh.stage_artifacts
		WHERE job_id=$1 AND stage ~ '^checkpoint\.three\.[0-9]{8}$'`, job.ID).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !n.Valid {
		return 0, nil
	}
	return int(n.Int64), nil
}

// SortedReplayPhases — детерминированный порядок фаз для воспроизведения
// (python dict preserves insertion order; здесь явно сортируем вызывающий код,
// если порядок важен — см. pipeline).
func SortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ResetExecutionOutcome — удаление сохранённого исхода исполнения.
// Нужен при транзиентной остановке: Execute сохраняет blocked-исход, и без
// удаления ретрай задания реплеил бы его вместо продолжения работы.
func (q *Queue) ResetExecutionOutcome(db *sql.DB, job *Job) error {
	_, err := db.Exec(`DELETE FROM inzh.execution_outcomes WHERE job_id=$1`, job.ID)
	return err
}
