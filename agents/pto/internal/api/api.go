// Package api — HTTP API агента ПТО: файлы комплектов (MinIO), запуск
// обработки (очередь), приём результатов (worker-results), выгрузка Excel.
// Записи compose пишутся через sdk.Client; маппинг полей — compose/apply.mjs.
package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/madnikulin50/lowcode/agents/sdk"
	"github.com/madnikulin50/lowcode/agents/sdk/storage"
	"github.com/madnikulin50/lowcode/agents/pto/internal/queue"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
	"github.com/madnikulin50/lowcode/agents/pto/internal/xlsx"
)

// Config — зависимости API.
type Config struct {
	Store      *storage.ObjectStore
	Queue      *queue.Queue
	DB         interface{} // *sql.DB после подключения (опционально)
	Compose    *sdk.Client
	ComposeNS  uint64
	Bucket     string
	PublicURL  string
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
		r.Get("/files/{fileID}", s.downloadFile)
		r.Post("/processing", s.startProcessing)
		r.Post("/worker-results", s.workerResults)
		r.Get("/vor.xlsx", s.vorXlsx)
		r.Get("/vor.json", s.vorJSON)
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
func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	fileID := chi.URLParam(r, "fileID")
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
	if s.cfg.Queue == nil {
		writeErr(w, http.StatusServiceUnavailable, "queue_disabled")
		return
	}
	db, ok := s.cfg.DB.(interface {
		Begin() (interface{ Commit() error }, error)
	})
	_ = db
	_ = ok
	// Очередь требует *sql.DB; при отсутствии — сохраняем манифест в store.
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	key := fmt.Sprintf("kits/%s/manifests/%s.json", chi.URLParam(r, "kitID"), digest)
	if _, err := s.cfg.Store.Put(ctx, key, strings.NewReader(string(raw)), int64(len(raw)), "application/json"); err != nil {
		writeErr(w, http.StatusInternalServerError, "store_error")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobId": jobID, "manifestHash": digest, "queued": false})
}

// workerResults — приём результата обработки (three.Body) и запись в compose.
func (s *Server) workerResults(w http.ResponseWriter, r *http.Request) {
	kitID := chi.URLParam(r, "kitID")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<20))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "body_too_large")
		return
	}
	var value map[string]any
	if err := json.Unmarshal(body, &value); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_json")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	key := fmt.Sprintf("kits/%s/results/%d.json", kitID, time.Now().UnixNano())
	if _, err := s.cfg.Store.Put(ctx, key, strings.NewReader(string(body)), int64(len(body)), "application/json"); err != nil {
		writeErr(w, http.StatusInternalServerError, "store_error")
		return
	}
	// Зеркалирование статуса в compose (модуль processing_jobs настраивается apply.mjs).
	if s.cfg.Compose != nil && s.cfg.Compose.HasToken() {
		_ = s.mirrorJobStatus(ctx, kitID, value)
	}
	writeJSON(w, http.StatusOK, map[string]any{"accepted": true})
}

func (s *Server) mirrorJobStatus(ctx context.Context, kitID string, value map[string]any) error {
	result, _ := value["result"].(map[string]any)
	status, _ := value["status"].(string)
	issue, _ := value["issue"].(string)
	values := map[string]string{
		"kit_id": kitID,
		"status": status,
		"issue":  issue,
	}
	if result != nil {
		if raw, err := json.Marshal(result); err == nil {
			values["result_json"] = string(raw)
		}
	}
	module := "processing_jobs"
	ns, err := s.cfg.Compose.ResolveNamespace(ctx)
	if err != nil {
		return err
	}
	s.cfg.Compose.WithNamespace(ns)
	existing, err := s.cfg.Compose.ListRecords(ctx, module, fmt.Sprintf("kit_id = %q", kitID))
	if err == nil && len(existing) > 0 {
		return s.cfg.Compose.UpdateValues(ctx, module, existing[0].ID, values)
	}
	_, err = s.cfg.Compose.CreateValues(ctx, module, values)
	return err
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
		"rows":  result["rows"],
		"chief": outcome["chief"],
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
