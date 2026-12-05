// Адаптер *queue.Queue (+ *sql.DB, *Job) к интерфейсу three.Queue:
// исполнитель работает с pyx-записями без знания о SQL.
package worker

import (
	"bytes"
	"database/sql"
	"encoding/json"

	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/queue"
)

// queueAdapter связывает очередь с одним заданием.
type queueAdapter struct {
	q   *queue.Queue
	db  *sql.DB
	job *queue.Job
}

func rawToM(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	return normalize(v)
}

func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			t[k] = normalize(x)
		}
		return t
	case []any:
		for i, x := range t {
			t[i] = normalize(x)
		}
		return t
	case json.Number:
		if n, err := t.Int64(); err == nil {
			return n
		}
		f, _ := t.Float64()
		return f
	default:
		return v
	}
}

func callToM(c *queue.AgentCall) pyx.M {
	var artifact, raw any
	if len(c.ArtifactJSON) > 0 {
		artifact = rawToM(c.ArtifactJSON)
	}
	if len(c.RawOutputJSON) > 0 {
		raw = rawToM(c.RawOutputJSON)
	}
	var response any
	if c.ResponseJSON != nil {
		response = normalize(map[string]any(c.ResponseJSON))
	}
	return pyx.M{
		"job_id": c.JobID, "phase": c.Phase, "request_sha256": c.RequestSHA256,
		"model": c.Model, "stage_name": c.StageName, "state": c.State,
		"artifact_json": artifact, "raw_output_json": raw, "response_json": response,
		"duration_ms": int64(c.DurationMs), "error_code": c.ErrorCode,
		"reused_from_job_id": c.ReusedFromJobID,
	}
}

// PartState — состояние части (PartLedger исполнителя).
func (a *queueAdapter) PartState(job pyx.M, kind, partID string) (string, int, error) {
	return a.q.PartState(a.db, a.job, kind, partID)
}

// PartAttempt — неудачная попытка части (PartLedger).
func (a *queueAdapter) PartAttempt(job pyx.M, kind, partID, errCode string, maxAttempts int) (int, error) {
	return a.q.PartAttempt(a.db, a.job, kind, partID, errCode, maxAttempts)
}

// PartDone — часть завершена (PartLedger).
func (a *queueAdapter) PartDone(job pyx.M, kind, partID string) error {
	return a.q.PartDone(a.db, a.job, kind, partID)
}

// ResetAgentCall — сброс записи вызова при расхождении дайджеста запроса
// (восстановленный из JSONB контекст меняет каноническую форму чисел).
// Локальная модель: повторный вызов бесплатен, несовпавшая запись
// бесполезна — её ответ нельзя проверить против другого запроса.
func (a *queueAdapter) ResetAgentCall(job pyx.M, phase string) error {
	_, err := a.db.Exec(`DELETE FROM inzh.agent_calls WHERE job_id=$1 AND phase=$2`, a.job.ID, phase)
	return err
}

// AgentCalls — все вызовы задания.
func (a *queueAdapter) AgentCalls(job pyx.M) []pyx.M {
	calls, err := a.q.AgentCalls(a.db, a.job)
	if err != nil {
		panic(err)
	}
	out := make([]pyx.M, 0, len(calls))
	for _, c := range calls {
		out = append(out, callToM(c))
	}
	return out
}

// ReserveAgentCall — идемпотентное бронирование платного вызова.
func (a *queueAdapter) ReserveAgentCall(job pyx.M, phase, digest, model, stage string) (pyx.M, bool, error) {
	c, added, err := a.q.ReserveAgentCall(a.db, a.job, phase, digest, model, stage)
	if err != nil {
		return nil, false, err
	}
	return callToM(c), added, nil
}

// ReceiveAgentResponse — сохранение сырого ответа до разбора.
func (a *queueAdapter) ReceiveAgentResponse(job pyx.M, phase string, output, response pyx.M, duration int) error {
	return a.q.ReceiveAgentResponse(a.db, a.job, phase, output, response, duration)
}

// FinishAgentCall — финальное состояние вызова.
func (a *queueAdapter) FinishAgentCall(job pyx.M, phase, state string, artifact, response pyx.M, duration int, code string) error {
	return a.q.FinishAgentCall(a.db, a.job, phase, state, artifact, response, duration, code)
}

// RecordAgentContext — квитанция контекста вызова.
func (a *queueAdapter) RecordAgentContext(job pyx.M, phase string, receipt pyx.M) error {
	return a.q.RecordAgentContext(a.db, a.job, phase, receipt)
}

// RecordContext — опциональный QueueRecorder исполнителя.
func (a *queueAdapter) RecordContext(job pyx.M, phase string, receipt pyx.M) error {
	return a.q.RecordAgentContext(a.db, a.job, phase, receipt)
}

// PreparedBlob — страница подготовки по идентификатору.
func (a *queueAdapter) PreparedBlob(job pyx.M, inputSHA, pageID string) ([]byte, error) {
	return a.q.PreparedBlob(a.db, a.job, inputSHA, pageID)
}

// ExecutionOutcome — сохранённый итог исполнения (replay).
func (a *queueAdapter) ExecutionOutcome(job pyx.M) pyx.M {
	outcome, err := a.q.ExecutionOutcome(a.db, a.job)
	if err != nil || outcome == nil {
		return nil
	}
	return normalize(outcome).(pyx.M)
}

// SaveExecutionOutcome — сохранение итога исполнения.
func (a *queueAdapter) SaveExecutionOutcome(job pyx.M, outcome pyx.M) error {
	return a.q.SaveExecutionOutcome(a.db, a.job, outcome)
}

// SaveStageArtifact — артефакт этапа (чекпоинты чтения и т.п.).
func (a *queueAdapter) SaveStageArtifact(job pyx.M, stage string, artifact, validation pyx.M) error {
	return a.q.SaveStageArtifact(a.db, a.job, stage, artifact, validation)
}

// GetThreeRepair — журнал восстановления.
func (a *queueAdapter) GetThreeRepair(job pyx.M, rootID string) (pyx.M, error) {
	v, err := a.q.GetThreeRepair(a.db, a.job, rootID)
	if err != nil || v == nil {
		return nil, err
	}
	return normalize(v).(pyx.M), nil
}

// ClaimThreeRepair — аренда восстановления.
func (a *queueAdapter) ClaimThreeRepair(job pyx.M, rootID, planSHA string) (pyx.M, error) {
	v, err := a.q.ClaimThreeRepair(a.db, a.job, rootID, planSHA)
	if err != nil || v == nil {
		return nil, err
	}
	return normalize(v).(pyx.M), nil
}
