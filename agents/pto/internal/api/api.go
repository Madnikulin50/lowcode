// Package api — HTTP API агента ПТО: файлы комплектов (MinIO), запуск
// обработки (очередь), приём результатов (worker-results), выгрузка Excel.
// Записи compose пишутся через sdk.Client; маппинг полей — compose/apply.mjs.
package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/madnikulin50/lowcode/agents/pto/internal/queue"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
	"github.com/madnikulin50/lowcode/agents/pto/internal/xlsx"
	"github.com/madnikulin50/lowcode/agents/sdk"
	"github.com/madnikulin50/lowcode/agents/sdk/storage"
)

// Config — зависимости API.
type Config struct {
	Store     *storage.ObjectStore
	Queue     *queue.Queue
	DB        *sql.DB // nil — очередь выключена
	Compose   *sdk.Client
	ComposeNS uint64
	Bucket    string
	PublicURL string
}

// Server — HTTP handlers.
type Server struct {
	cfg Config
}

// New — конструктор.
func New(cfg Config) *Server { return &Server{cfg: cfg} }

// Routes — маршруты агента.
func (s *Server) Routes(r chi.Router) {
	r.Route("/kits/{kitID}", func(r chi.Router) {
		r.Post("/files", s.uploadFile)
		r.Get("/files/*", s.downloadFile)
		r.Post("/processing", s.startProcessing)
		r.Post("/restart", s.restartProcessing)
		r.Post("/worker-results", s.workerResults)
		r.Get("/vor.xlsx", s.vorXlsx)
		r.Get("/vor.json", s.vorJSON)
		r.Get("/extraction", s.extraction)
		r.Get("/status", s.kitStatus)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]any{"error": code})
}

const maxUploadBytes = 2 << 30 // 2 ГиБ комплект

// uploadFile — загрузка оригинала: multipart или сырой body; сохранение в MinIO.
func (s *Server) uploadFile(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		// Не multipart — читаем body как файл.
		r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
		data, err := io.ReadAll(r.Body)
		if err != nil {
			writeErr(w, http.StatusRequestEntityTooLarge, "file_too_large")
			return
		}
		s.saveFile(w, r, kitID, r.URL.Query().Get("path"), data)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "file_required")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(http.MaxBytesReader(w, file, maxUploadBytes))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "file_too_large")
		return
	}
	s.saveFile(w, r, kitID, header.Filename, data)
}

func (s *Server) saveFile(w http.ResponseWriter, r *http.Request, kitID, path string, data []byte) {
	if path == "" {
		writeErr(w, http.StatusBadRequest, "path_required")
		return
	}
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	key, err := storage.SafeKey("kits/" + kitID + "/originals/" + digest + "/" + path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_path")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	if _, err := s.cfg.Store.Put(ctx, key, strings.NewReader(string(data)), int64(len(data)), "application/octet-stream"); err != nil {
		writeErr(w, http.StatusInternalServerError, "store_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"kitId": kitID, "path": path, "size": len(data), "sha256": digest, "key": key,
	})
}

// downloadFile — выдача оригинала/страницы из MinIO (Range поддерживается store).
// fileID — остаток пути после /files/: "<sha256>/<имя>" (wildcard, т.к. содержит '/').
// chi при наличии RawPath (напр. %2B в имени) отдаёт wildcard в percent-encoded виде.
func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	fileID := chi.URLParam(r, "*")
	if strings.Contains(fileID, "%") {
		if dec, err := url.PathUnescape(fileID); err == nil {
			fileID = dec
		}
	}
	key, err := storage.SafeKey("kits/" + kitID + "/originals/" + fileID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_key")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	obj, err := s.cfg.Store.Get(ctx, key)
	if err != nil {
		writeErr(w, http.StatusNotFound, "file_not_found")
		return
	}
	defer obj.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = io.Copy(w, obj)
}

// startProcessing — приём манифеста комплекта и постановка задания в очередь.
// Тело: {manifest: <объект>} — manifest_hash считается каноническим sha256.
func (s *Server) startProcessing(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Manifest map[string]any `json:"manifest"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_body")
		return
	}
	raw, err := canonJSON(body.Manifest)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "manifest_invalid")
		return
	}
	jobID, _ := body.Manifest["jobId"].(string)
	if jobID == "" {
		writeErr(w, http.StatusBadRequest, "jobId_required")
		return
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	if s.cfg.Queue == nil || s.cfg.DB == nil {
		writeErr(w, http.StatusServiceUnavailable, "queue_disabled")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	key := fmt.Sprintf("kits/%s/manifests/%s.json", chi.URLParam(r, "kitID"), digest)
	if _, err := s.cfg.Store.Put(ctx, key, strings.NewReader(string(raw)), int64(len(raw)), "application/json"); err != nil {
		writeErr(w, http.StatusInternalServerError, "store_error")
		return
	}
	if _, err := s.cfg.Queue.ImportJob(s.cfg.DB, queue.ManifestJob{ID: jobID, Manifest: string(raw), Hash: digest}); err != nil {
		writeErr(w, http.StatusConflict, "job_import_failed: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobId": jobID, "manifestHash": digest, "queued": true})
}

// restartProcessing — повторная постановка последнего манифеста комплекта:
// манифест неизменяем, поэтому jobId заменяется на новый (остальное —
// байт-в-байт), задание встаёт в очередь заново. Сохранённые ответы модели
// привязаны к jobId, поэтому вызовы будут выполнены заново.
func (s *Server) restartProcessing(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	if s.cfg.Queue == nil || s.cfg.DB == nil {
		writeErr(w, http.StatusServiceUnavailable, "queue_disabled")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	// Последний валидный манифест — из очереди (ListBucket лексикографичен,
	// а среди последних заданий могут быть неудачные рестарты старых манифестов).
	rows, err := s.cfg.DB.QueryContext(ctx,
		`SELECT manifest_json, id FROM inzh.jobs WHERE kit_id=$1 ORDER BY created_at DESC LIMIT 20`, kitID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "queue_error")
		return
	}
	var raw, latestJobID string
	for rows.Next() {
		var candidate, candidateJob string
		if err := rows.Scan(&candidate, &candidateJob); err != nil {
			continue
		}
		var probe map[string]any
		if json.Unmarshal([]byte(candidate), &probe) == nil &&
			probe["cabinetProtocol"] == three.CabinetProtocol {
			raw = candidate
			latestJobID = candidateJob
			break
		}
	}
	rows.Close()
	if raw == "" {
		writeErr(w, http.StatusNotFound, "manifest_not_found")
		return
	}
	var manifest map[string]any
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		writeErr(w, http.StatusInternalServerError, "manifest_invalid")
		return
	}
	jobID := fmt.Sprintf("%s-restart-%d", kitID, time.Now().Unix())
	manifest["jobId"] = jobID
	canonical, err := canonJSON(manifest)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "manifest_invalid")
		return
	}
	sum := sha256.Sum256(canonical)
	digest := hex.EncodeToString(sum[:])
	key := fmt.Sprintf("kits/%s/manifests/%s.json", kitID, digest)
	if _, err := s.cfg.Store.Put(ctx, key, strings.NewReader(string(canonical)), int64(len(canonical)), "application/json"); err != nil {
		writeErr(w, http.StatusInternalServerError, "store_error")
		return
	}
	if _, err := s.cfg.Queue.ImportJob(s.cfg.DB, queue.ManifestJob{ID: jobID, Manifest: string(canonical), Hash: digest}); err != nil {
		writeErr(w, http.StatusConflict, "job_import_failed: "+err.Error())
		return
	}
	// Перезапуск = продолжение, а не потеря оплаченной работы: журнал
	// вызовов прошлого задания комплекта копируется новому (дайджесты
	// запросов совпадают — части реплеятся, несовпавшие сбросит
	// replay-guard). Иначе кнопка «Перезапустить» заново читала бы весь
	// комплект часами.
	if _, err := s.cfg.DB.Exec(`INSERT INTO inzh.agent_calls(job_id,phase,request_sha256,model,stage_name,state,artifact_json,raw_output_json,response_json,duration_ms,error_code,usage_sent,created_at,finished_at,reused_from_job_id)
		SELECT $1,phase,request_sha256,model,stage_name,state,artifact_json,raw_output_json,response_json,duration_ms,error_code,usage_sent,created_at,finished_at,job_id
		FROM inzh.agent_calls WHERE job_id=$2 ON CONFLICT DO NOTHING`, jobID, latestJobID); err != nil {
		log.Printf("restart: journal copy %s → %s: %v", latestJobID, jobID, err)
	}
	// Комплект снова в работе.
	if s.cfg.Compose != nil && s.cfg.Compose.HasToken() {
		go func() {
			mctx, mcancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer mcancel()
			_ = s.mirrorJobStatus(mctx, kitID, map[string]any{"jobId": jobID, "status": "pending"})
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobId": jobID, "manifestHash": digest, "queued": true})
}

// workerResults — приём результата обработки (three.Body) и запись в compose.
func (s *Server) workerResults(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "body_too_large")
		return
	}
	if err := s.AcceptWorkerResults(r.Context(), kitID, body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accepted": true})
}

// AcceptWorkerResults — общий путь приёма результата: HTTP-handler и
// внутренний воркер пишут через одну точку (store + зеркало в compose).
func (s *Server) AcceptWorkerResults(ctx context.Context, kitID string, body []byte) error {
	var value map[string]any
	if err := json.Unmarshal(body, &value); err != nil {
		return errors.New("invalid_json")
	}
	sctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	key := fmt.Sprintf("kits/%s/results/%d.json", kitID, time.Now().UnixNano())
	if _, err := s.cfg.Store.Put(sctx, key, strings.NewReader(string(body)), int64(len(body)), "application/json"); err != nil {
		return errors.New("store_error")
	}
	if s.cfg.Compose != nil && s.cfg.Compose.HasToken() {
		_ = s.mirrorJobStatus(sctx, kitID, value)
	}
	return nil
}

// mirrorJobStatus — зеркалирование результата обработки в compose:
// запись pto_job (по job_id), статус/фаза/итог pto_kit, вопросы pto_question.
func (s *Server) mirrorJobStatus(ctx context.Context, kitID string, value map[string]any) error {
	result, _ := value["result"].(map[string]any)
	status, _ := value["status"].(string)
	issue, _ := value["issue"].(string)
	jobID, _ := value["jobId"].(string)
	phase, _ := value["phase"].(string)
	note, _ := value["note"].(string)
	progress, _ := value["progress"].(string)
	ns, err := s.cfg.Compose.ResolveNamespace(ctx)
	if err != nil {
		return err
	}
	s.cfg.Compose.WithNamespace(ns)

	jobState := jobStatus(status, result != nil)
	issueText, actionText := humanizeIssue(issue)
	values := map[string]string{
		"status":      jobState,
		"issue":       issue,
		"issue_text":  issueText,
		"action_text": actionText,
	}
	if jobID != "" {
		values["job_id"] = jobID
	}
	if phase != "" {
		values["phase"] = phase
	}
	if note != "" {
		values["progress_note"] = note
	}
	if progress != "" {
		values["progress"] = progress
	}

	kitStatus := kitStateFor(status, jobState)
	if issue == "three_agent_partial_result" && result != nil {
		// Пайплайн дошёл до конца: черновик составлен частично (модель
		// задала вопросы вместо строк) — это «на проверке», а не остановка.
		kitStatus = "review"
	}
	if kits, err := s.cfg.Compose.FilterRecords(ctx, "pto_kit", "kit_id = "+sdk.QuoteFilterString(kitID)); err == nil && len(kits) > 0 {
		values["kit"] = fmt.Sprint(kits[0].ID)
		kitValues := map[string]string{"status": kitStatus}
		if phase != "" {
			kitValues["phase"] = phase
		}
		if note != "" {
			kitValues["progress_note"] = note
		}
		if progress != "" {
			kitValues["progress"] = progress
		}
		if issue != "" {
			kitValues["issue_text"] = issueText
			kitValues["action_text"] = actionText
		} else if kitStatus == "processing" || kitStatus == "review" || kitStatus == "done" {
			// Комплект снова в работе/готов — причина прошлой остановки
			// неактуальна и не должна висеть рядом со статусом «В обработке».
			kitValues["issue_text"] = ""
			kitValues["action_text"] = ""
		}
		if kitStatus == "processing" {
			// «Итог обработки» прошлого прогона («Техническая остановка…»)
			// странно смотрится рядом с «В обработке» — очищается до нового.
			if result == nil {
				kitValues["summary"] = ""
			}
		}
		if result != nil {
			if raw, err := json.Marshal(result); err == nil {
				kitValues["result"] = string(raw)
			}
			if chief, ok := value["chief"].(map[string]any); ok {
				if summary, ok := chief["summary"].(string); ok && summary != "" {
					kitValues["summary"] = summary
				}
			}
		}
		switch kitStatus {
		case "review", "done", "blocked":
			kitValues["finished_at"] = time.Now().UTC().Format(time.RFC3339)
			kitValues["phase"] = "done"
			kitValues["progress_note"] = ""
			if kitStatus != "blocked" {
				kitValues["progress"] = "100"
			}
		}
		_ = s.cfg.Compose.UpdateValues(ctx, "pto_kit", kits[0].ID, kitValues)
		if result != nil {
			s.mirrorAICalls(ctx, kits[0].ID, result)
			s.mirrorQuestions(ctx, kits[0].ID, result, value)
		}
	}

	if jobState == "done" || jobState == "failed" || jobState == "cancelled" {
		values["finished_at"] = time.Now().UTC().Format(time.RFC3339)
		if jobState == "done" {
			values["phase"] = "done"
			values["progress"] = "100"
			values["progress_note"] = ""
		}
	}
	if jobID != "" {
		if existing, err := s.cfg.Compose.FilterRecords(ctx, "pto_job", "job_id = "+sdk.QuoteFilterString(jobID)); err == nil && len(existing) > 0 {
			return s.cfg.Compose.UpdateValues(ctx, "pto_job", existing[0].ID, values)
		}
	}
	_, err = s.cfg.Compose.CreateValues(ctx, "pto_job", values)
	return err
}

// kitStateFor — честный статус комплекта: итог обработки важнее факта
// завершения задания (blocked_draft — это «требует внимания», не «готово»).
func kitStateFor(outcomeStatus, jobState string) string {
	switch outcomeStatus {
	case "calculated_draft":
		return "review"
	case "blocked", "blocked_draft":
		return "blocked"
	}
	switch jobState {
	case "done":
		return "done"
	case "failed", "cancelled":
		return "blocked"
	}
	return "processing"
}

// mirrorQuestions — материализация вопросов пайплайна (unknowns) в модуль
// pto_question; дедупликация по тексту вопроса в рамках комплекта.
func (s *Server) mirrorQuestions(ctx context.Context, kitRecordID uint64, result, body map[string]any) {
	questions := []map[string]any{}
	for _, key := range []string{"unknowns", "readerUnknowns", "composerUnknowns"} {
		for _, qAny := range sliceOf(result[key]) {
			if q, ok := qAny.(map[string]any); ok {
				questions = append(questions, q)
			}
		}
	}
	// chief.questions — сведённый список (ReconcileQuestions): часть вопросов
	// живёт только там и раньше не доходила до inbox.
	if chief, ok := body["chief"].(map[string]any); ok {
		for _, qAny := range sliceOf(chief["questions"]) {
			if q, ok := qAny.(map[string]any); ok {
				questions = append(questions, q)
			}
		}
	}
	if len(questions) == 0 {
		return
	}
	nonActionable := map[string]bool{}
	if qr, ok := result["questionReconciliation"].(map[string]any); ok {
		for _, dAny := range sliceOf(qr["decisions"]) {
			if d, ok := dAny.(map[string]any); ok {
				switch st, _ := d["status"].(string); st {
				case "internal_check", "source_note", "found_in_project", "document_note", "resolved":
					nonActionable[firstString(d, "questionId")] = true
				}
			}
		}
	}
	existing := map[string]bool{}
	if records, err := s.cfg.Compose.ListRecords(ctx, "pto_question", ""); err == nil {
		for _, r := range records {
			m := map[string]string{}
			for _, v := range r.Values {
				m[v.Name] = v.Value
			}
			if m["kit"] == fmt.Sprint(kitRecordID) {
				existing[m["question"]] = true
			}
		}
	}
	for _, q := range questions {
		if nonActionable[firstString(q, "id")] || !actionableQuestion(q) {
			continue
		}
		text := firstString(q, "question", "text", "summary", "description")
		if text == "" {
			text = firstString(q, "missingItem")
			if req := firstString(q, "requestedDocumentOrParameter"); req != "" {
				text += "\nЧто нужно: " + req
			}
			if reason := firstString(q, "reason"); reason != "" {
				text += "\nПричина: " + reason
			}
		}
		text = strings.TrimSpace(text)
		if text == "" || existing[text] {
			continue
		}
		refs := map[string]any{}
		for _, k := range []string{"rowIds", "checkedSourceRefs", "sourceRefs", "area", "impact", "requiredDecision", "decisionKey"} {
			if v, ok := q[k]; ok && v != nil {
				refs[k] = v
			}
		}
		refsRaw, _ := json.Marshal(refs)
		_, _ = s.cfg.Compose.CreateValues(ctx, "pto_question", map[string]string{
			"kit":         fmt.Sprint(kitRecordID),
			"question":    text,
			"status":      "open",
			"source_refs": string(refsRaw),
		})
		existing[text] = true
	}
}

// actionableQuestion — в inbox инженера попадают только вопросы, требующие его
// решения; внутренние проверки системы и информационные заметки не создают задач.
func actionableQuestion(q map[string]any) bool {
	if s, _ := q["status"].(string); s != "" && s != "open" && s != "needs_engineer" {
		return false
	}
	if eff, _ := q["effect"].(string); eff == "information" {
		return false
	}
	switch cause, _ := q["cause"].(string); cause {
	case "not_relevant", "reference_lookup", "source_unreadable", "extraction_error", "measurement_not_performed", "source_excluded":
		return false
	}
	for _, holder := range []map[string]any{q, mapOf(q["reconciliation"])} {
		switch st, _ := holder["reviewStatus"].(string); st {
		case "internal_check", "source_note", "found_in_project", "document_note", "resolved":
			return false
		}
		switch st, _ := holder["status"].(string); st {
		case "internal_check", "source_note", "found_in_project", "document_note", "resolved":
			return false
		}
	}
	return true
}

func mapOf(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func sliceOf(v any) []any {
	if l, ok := v.([]any); ok {
		return l
	}
	return nil
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

// MirrorProgress — зеркалирование хода обработки (фаза + заметка) в compose.
func (s *Server) MirrorProgress(ctx context.Context, kitID, jobID, phase, state, summary string, percent int) {
	if s.cfg.Compose == nil || !s.cfg.Compose.HasToken() {
		return
	}
	value := map[string]any{"jobId": jobID, "status": "running"}
	if percent >= 0 {
		value["progress"] = strconv.Itoa(percent)
	}
	switch state {
	case "failed":
		value["status"] = "failed"
		value["issue"] = summary
	case "waiting":
		// Ретрай с backoff: задание в очереди, заметка о причине повтора.
		value["status"] = "pending"
		value["note"] = summary
	case "running":
		if phase != "" {
			value["phase"] = phase
		}
		value["note"] = summary
	default:
		// completed фазы; итог зеркалит доставка результата.
		if phase == "" {
			return
		}
		value["phase"] = phase
	}
	sctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_ = s.mirrorJobStatus(sctx, kitID, value)
}

// mirrorAICalls — журнал вызовов ИИ (модуль pto_ai_call): роль, модель,
// токены и длительность каждого платного вызова из cabinetProof.roleCalls.
func (s *Server) mirrorAICalls(ctx context.Context, kitRecordID uint64, result map[string]any) {
	proof, _ := result["cabinetProof"].(map[string]any)
	calls, _ := proof["roleCalls"].([]any)
	for _, callAny := range calls {
		call, _ := callAny.(map[string]any)
		if call == nil {
			continue
		}
		receipt, _ := call["receipt"].(map[string]any)
		metrics, _ := receipt["metrics"].(map[string]any)
		usage, _ := metrics["usage"].(map[string]any)
		num := func(v any) string {
			switch t := v.(type) {
			case float64:
				return strconv.FormatInt(int64(t), 10)
			case string:
				if t == "" {
					return "0"
				}
				return t
			}
			return "0"
		}
		str := func(v any) string {
			if s, ok := v.(string); ok {
				return s
			}
			return ""
		}
		values := map[string]string{
			"kit":           strconv.FormatUint(kitRecordID, 10),
			"role":          str(call["role"]),
			"phase":         str(call["role"]) + "." + str(call["partId"]),
			"model":         str(metrics["model"]),
			"input_tokens":  num(usage["input_tokens"]),
			"output_tokens": num(usage["output_tokens"]),
			"duration_ms":   num(receipt["durationMs"]),
		}
		_, _ = s.cfg.Compose.CreateValues(ctx, "pto_ai_call", values)
	}
}

// jobStatus — маппинг статуса воркера на Select-опции pto_job.
func jobStatus(status string, hasResult bool) string {
	switch status {
	case "pending", "running", "delivering", "done", "failed", "cancelled":
		return status
	case "calculated_draft", "blocked_draft":
		// Итог обработки (даже с остановкой) — задание своё отработало;
		// бизнес-статус живёт на комплекте.
		return "done"
	case "blocked":
		if hasResult {
			return "done"
		}
		return "failed"
	case "completed", "finished", "success":
		return "done"
	case "error", "stopped", "needs_review":
		return "failed"
	}
	if hasResult {
		return "done"
	}
	return "running"
}

// vorXlsx — выгрузка Excel по сохранённому результату.
func (s *Server) vorXlsx(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	keys, err := s.cfg.Store.ListBucket(ctx, s.cfg.Bucket, "kits/"+kitID+"/results/")
	if err != nil || len(keys) == 0 {
		writeErr(w, http.StatusNotFound, "result_not_found")
		return
	}
	// Последний по имени (UnixNano в ключе).
	last := keys[len(keys)-1]
	obj, err := s.cfg.Store.Get(ctx, last)
	if err != nil {
		writeErr(w, http.StatusNotFound, "result_not_found")
		return
	}
	defer obj.Close()
	raw, err := io.ReadAll(obj)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "read_error")
		return
	}
	var outcome map[string]any
	if err := json.Unmarshal(raw, &outcome); err != nil {
		writeErr(w, http.StatusInternalServerError, "invalid_result")
		return
	}
	book := buildWorkbook(outcome)
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=vor-%s.xlsx", kitID))
	_, _ = w.Write(book)
}

// vorJSON — JSON-представление строк ВОР для UI-блока PtoVor.
func (s *Server) vorJSON(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	// Идёт новая обработка — старый результат (в т.ч. прошлая остановка)
	// не показываем: блок получает честное «в работе».
	if s.cfg.DB != nil {
		var state string
		if err := s.cfg.DB.QueryRowContext(ctx,
			`SELECT state FROM inzh.jobs WHERE kit_id=$1 ORDER BY created_at DESC LIMIT 1`, kitID).Scan(&state); err == nil {
			if state == "pending" || state == "running" || state == "delivering" {
				writeJSON(w, http.StatusOK, map[string]any{"rows": []any{}, "chief": map[string]any{}, "processing": true})
				return
			}
		}
	}
	keys, err := s.cfg.Store.ListBucket(ctx, s.cfg.Bucket, "kits/"+kitID+"/results/")
	if err != nil || len(keys) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{"rows": []any{}, "chief": map[string]any{}})
		return
	}
	last := keys[len(keys)-1]
	obj, err := s.cfg.Store.Get(ctx, last)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"rows": []any{}, "chief": map[string]any{}})
		return
	}
	defer obj.Close()
	raw, err := io.ReadAll(obj)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "read_error")
		return
	}
	var outcome map[string]any
	if err := json.Unmarshal(raw, &outcome); err != nil {
		writeErr(w, http.StatusInternalServerError, "invalid_result")
		return
	}
	result, _ := outcome["result"].(map[string]any)
	writeJSON(w, http.StatusOK, map[string]any{
		"rows":       result["rows"],
		"chief":      outcome["chief"],
		"comparison": result["vorComparison"],
	})
}

// normalizePreview — превью без layout-паддинга pdftotext (-layout
// добивает строки пробелами до колонок): схлопываем пробельные серии и
// отбрасываем пустые строки с краёв.
func normalizePreview(text string, budget int) string {
	fields := strings.Fields(text)
	out := strings.Join(fields, " ")
	if len(out) > budget {
		out = out[:budget] + "…"
	}
	return out
}

// extraction — что выделено из файлов комплекта при подготовке: по каждой
// странице источник текста (нативный/OCR), качество и сам текст. UI-блок
// показывает это инженеру: видно мусорный текст, страницы без текста,
// сработавший OCR — до того, как это станет «пустой ВОР».
func (s *Server) extraction(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	if s.cfg.DB == nil {
		writeErr(w, http.StatusServiceUnavailable, "queue_disabled")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var raw []byte
	err := s.cfg.DB.QueryRowContext(ctx, `SELECT metadata_json FROM inzh.document_preparations p
		JOIN inzh.jobs j ON j.id=p.job_id WHERE j.kit_id=$1
		ORDER BY p.created_at DESC LIMIT 1`, kitID).Scan(&raw)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"documents": []any{}, "pages": []any{}, "prepared": false})
		return
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		writeErr(w, http.StatusInternalServerError, "invalid_metadata")
		return
	}
	documents := []any{}
	for _, dAny := range meta["documents"].([]any) {
		if dm, ok := dAny.(map[string]any); ok {
			documents = append(documents, map[string]any{
				"id": dm["id"], "fileId": dm["fileId"], "path": dm["path"],
				"format": dm["format"], "pages": dm["expectedPages"],
			})
		}
	}
	pages := []any{}
	for _, pAny := range meta["pages"].([]any) {
		pm, ok := pAny.(map[string]any)
		if !ok {
			continue
		}
		native, _ := pm["nativeText"].(string)
		ocr, _ := pm["ocr"].(map[string]any)
		ocrText, _ := ocr["text"].(string)
		ocrStatus, _ := ocr["status"].(string)
		decision, _ := pm["ocrDecision"].(map[string]any)
		reason, _ := decision["reason"].(string)
		garbled := strings.Contains(native, "\uFFFD") || reason == "garbled_native_text"
		source, text := "native", native
		if garbled && strings.TrimSpace(ocrText) != "" {
			source, text = "ocr", ocrText
		} else if strings.TrimSpace(text) == "" && strings.TrimSpace(ocrText) != "" {
			source, text = "ocr", ocrText
		}
		quality := "ok"
		switch {
		case strings.TrimSpace(text) == "":
			quality = "empty"
		case garbled:
			quality = "garbled_replaced"
		}
		preview := normalizePreview(text, 400)
		full := text
		if len(full) > 12*1024 {
			full = full[:12*1024] + "\n… [обрезано]"
		}
		pages = append(pages, map[string]any{
			"fileId": pm["fileId"], "page": pm["page"],
			"source": source, "quality": quality, "ocrStatus": ocrStatus,
			"nativeChars": len(native), "ocrChars": len(ocrText),
			"preview": preview, "text": full,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"prepared": true, "status": meta["status"],
		"documents": documents, "pages": pages,
	})
}

func (s *Server) kitStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "kitId": chi.URLParam(r, "kitID")})
}

// buildWorkbook — сборка книги из результата (threeAgent result → xlsx).
func buildWorkbook(outcome map[string]any) []byte {
	result, _ := outcome["result"].(map[string]any)
	meta := xlsx.Meta{
		Title:       "ПТО · ВОР",
		Project:     strOf(result["projectBrief"]),
		Discipline:  "ОКН",
		Status:      strOf(outcome["status"]),
		CreatedAt:   time.Now().Format("2006-01-02 15:04"),
		JobID:       strOf(outcome["jobId"]),
		RuleVersion: strOf(outcome["ruleVersion"]),
		Summary:     strOf(m(result, "chief", "summary")),
	}
	wb := xlsx.NewWorkbook(meta)
	work := wb.AddSheet("ВОР", "Ведомость объёмов работ · черновик",
		[]string{"№", "Позиция", "Раздел", "Объём", "Ед.", "Основание", "Примечание", "Готовность"},
		[]int{6, 48, 16, 18, 10, 62, 70, 32}, true)
	rows, _ := result["rows"].([]any)
	for i, rowAny := range rows {
		row, _ := rowAny.(map[string]any)
		if row == nil {
			continue
		}
		work.Append([]any{i + 1, strOf(row["name"]), strOf(row["section"]), strOf(row["quantity"]),
			strOf(row["unit"]), "", strOf(row["status"]), ""}, 0, nil)
	}
	if len(rows) == 0 {
		work.Append([]any{"", "Работы ещё не рассчитаны"}, 0, nil)
	}
	return wb.Bytes()
}

func m(maps map[string]any, key, sub string) any {
	if v, ok := maps[key].(map[string]any); ok {
		return v[sub]
	}
	return nil
}

func strOf(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		return fmt.Sprint(t)
	}
}

func canonJSON(v any) ([]byte, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return []byte(strings.TrimSuffix(buf.String(), "\n")), nil
}

var _ = errors.Is
var _ = strconv.Itoa
var _ = three.CabinetProtocol
