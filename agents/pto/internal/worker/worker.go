// Package worker — цикл разбора очереди inzh.jobs: задание → инвентаризация
// оригиналов (MinIO) → подготовка документов (prep) → three-agent пайплайн
// (платформенный AI-транспорт) → доставка результата (worker-results).
// Порт worker.py + three_agent_queue.process референса.
package worker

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
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
	"github.com/madnikulin50/lowcode/agents/pto/internal/contracts"
	"github.com/madnikulin50/lowcode/agents/pto/internal/prep"
	"github.com/madnikulin50/lowcode/agents/pto/internal/processing"
	"github.com/madnikulin50/lowcode/agents/pto/internal/pyx"
	"github.com/madnikulin50/lowcode/agents/pto/internal/queue"
	"github.com/madnikulin50/lowcode/agents/pto/internal/three"
	"github.com/madnikulin50/lowcode/agents/sdk/storage"
)

// Config — зависимости воркера.
type Config struct {
	Queue     *queue.Queue
	DB        *sql.DB
	Store     *storage.ObjectStore
	Bucket    string
	Transport three.Transport
	// Deliver — приём итогового тела (тот же путь, что POST /kits/{id}/worker-results).
	Deliver func(ctx context.Context, kitID string, body []byte) error
	// Progress — необязательное зеркалирование фаз (compose pto_job/pto_kit).
	Progress func(ctx context.Context, kitID, jobID, phase, state, summary string, percent int)
	Poll     time.Duration
	UseOcr   bool
	TempDir  string
	// ReaderParallel — сколько reader-частей вызывать одновременно (default 2).
	ReaderParallel int
	// AIStatus — загруженные модели Ollama (для heartbeat-наблюдаемости).
	AIStatus func(ctx context.Context) ([]string, error)
}

// Worker — цикл обработки.
type Worker struct {
	cfg Config
}

// New — конструктор.
func New(cfg Config) *Worker {
	if cfg.Poll <= 0 {
		cfg.Poll = 5 * time.Second
	}
	return &Worker{cfg: cfg}
}

func logEvent(event string, fields map[string]any) {
	fields["event"] = event
	raw, err := json.Marshal(fields)
	if err != nil {
		return
	}
	log.Printf("%s", raw)
}

// Run — цикл claim → process до отмены ctx.
func (w *Worker) Run(ctx context.Context) {
	logEvent("pto_worker_started", map[string]any{"poll": w.cfg.Poll.String()})
	for {
		if ctx.Err() != nil {
			logEvent("pto_worker_stopped", map[string]any{})
			return
		}
		cctx, ccancel := context.WithTimeout(ctx, 15*time.Second)
		job, err := w.cfg.Queue.ClaimContext(cctx, w.cfg.DB, "")
		ccancel()
		if err != nil {
			logEvent("pto_worker_claim_error", map[string]any{"error": err.Error()})
			if !sleep(ctx, w.cfg.Poll) {
				return
			}
			continue
		}
		if job == nil {
			if !sleep(ctx, w.cfg.Poll) {
				return
			}
			continue
		}
		w.runJob(ctx, job)
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// runJob — обработка одного задания с маппингом ошибок на состояния очереди.
func (w *Worker) runJob(ctx context.Context, job *queue.Job) {
	logEvent("pto_job_claimed", map[string]any{"jobId": job.ID, "kitId": job.KitID, "attempts": job.Attempts})
	started := time.Now()
	// LLM-вызовы на локальной модели идут десятками минут — аренду (5 мин)
	// продлеваем фоном, иначе ответ не запишется (lease_lost) и вызов потеряется.
	renewStop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(2 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-renewStop:
				return
			case <-ticker.C:
				_ = w.cfg.Queue.Renew(w.cfg.DB, job)
			}
		}
	}()
	outcome, err := w.process(ctx, job)
	close(renewStop)
	elapsed := time.Since(started).Milliseconds()
	if err == nil {
		status := pyx.GetS(outcome, "status")
		if derr := w.cfg.Queue.Done(w.cfg.DB, job); derr != nil {
			logEvent("pto_job_done_error", map[string]any{"jobId": job.ID, "error": derr.Error()})
			return
		}
		logEvent("pto_job_done", map[string]any{"jobId": job.ID, "status": status, "durationMs": elapsed})
		// Финальный статус зеркалит доставка (AcceptWorkerResults); отдельный
		// progress здесь перезаписывал бы его промежуточным «running».
		return
	}
	var stopped *processing.ProcessingStopped
	if errors.As(err, &stopped) || errors.Is(err, context.Canceled) {
		logEvent("pto_job_stopped", map[string]any{"jobId": job.ID})
		return
	}
	code := "worker_error"
	var rbErr *contracts.RuleBlock
	var limitErr *processing.ProcessingLimit
	switch {
	case errors.As(err, &rbErr):
		code = rbErr.Code
	case errors.As(err, &limitErr):
		code = limitErr.Code
	default:
		if err.Error() == "original_hash_mismatch" || strings.HasPrefix(err.Error(), "immutable_") {
			code = err.Error()
		}
	}
	logEvent("pto_job_failed", map[string]any{"jobId": job.ID, "code": code, "error": err.Error(), "durationMs": elapsed})
	if rerr := w.cfg.Queue.Retry(w.cfg.DB, job, code); rerr != nil {
		logEvent("pto_job_retry_error", map[string]any{"jobId": job.ID, "error": rerr.Error()})
	} else if w.cfg.Progress != nil {
		w.cfg.Progress(ctx, job.KitID, job.ID, "", "waiting",
			fmt.Sprintf("Повтор после «%s» (попытка %d из 10)", code, job.Attempts+1), -1)
	}
	if job.Attempts+1 >= 10 {
		// Терминальный «failed» — только при реальном исчерпании попыток
		// (лимит очереди 10); преждевременный mirror писал «Причину
		// остановки» в комплект, который на деле продолжал ретраиться.
		w.progress(ctx, job, "", "failed", code)
	}
}

// process — порт three_agent_queue.process (базовый путь без продолжений).
func (w *Worker) process(ctx context.Context, job *queue.Job) (outcome pyx.M, err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = e
			} else {
				err = fmt.Errorf("%v", r)
			}
			outcome = nil
		}
	}()

	manifest, err := checkedManifest(job)
	if err != nil {
		return nil, err
	}
	if pyx.Get(manifest, "resume") != nil {
		return nil, &contracts.RuleBlock{Code: "three_agent_resume_not_supported"}
	}
	three.Enabled(manifest)

	adapter := &queueAdapter{q: w.cfg.Queue, db: w.cfg.DB, job: job}
	jobMap := pyx.M{"id": job.ID, "manifestHash": job.ManifestHash, "manifest_hash": job.ManifestHash}
	jobMap["_control"] = func() error { return w.control(ctx, job) }
	// Прогресс для UI: весовая модель стадий; чтение (70–80% времени) —
	// пропорционально завершённым частям из job_parts, с ETA по среднему
	// времени части. readerTotal заполняется после подготовки документов.
	readerTotal := 0
	readStarted := time.Now()
	readBaseline := 0
	// Heartbeat: во время долгих вызовов модели карточка не должна выглядеть
	// зависшей — раз в минуту обновляем заметку («вызов идёт N мин», занятость
	// Ollama соседями), если события прогресса молчат дольше 90 секунд.
	hb := &struct {
		sync.Mutex
		phase   string
		note    string
		percent int
		last    time.Time
	}{percent: -1, last: time.Now()}
	hbDone := make(chan struct{})
	defer close(hbDone)
	go func() {
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-hbDone:
				return
			case <-ticker.C:
			}
			hb.Lock()
			phase, note, pct, last := hb.phase, hb.note, hb.percent, hb.last
			hb.Unlock()
			if note == "" || time.Since(last) < 90*time.Second {
				continue
			}
			// Живой пересчёт чтения: пул фиксирует части по ходу, заметка
			// из последнего события устаревает за долгим вызовом.
			if phase == "reader" && readerTotal > 0 {
				done := w.readerPartsDone(job)
				pct = 5 + 75*done/readerTotal
				if pct > 80 {
					pct = 80
				}
				note = fmt.Sprintf("Чтение: часть %d из %d", done, readerTotal)
			}
			suffix := fmt.Sprintf(" · вызов идёт %d мин", int(time.Since(last).Minutes())+1)
			if w.cfg.AIStatus != nil {
				sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
				if models, err := w.cfg.AIStatus(sctx); err == nil && len(models) > 1 {
					suffix += " · Ollama занята: " + strings.Join(models, ", ")
				}
				cancel()
			}
			w.progressPct(ctx, job, "", "running", note+suffix, pct)
		}
	}()
	jobMap["_progress"] = func(phase, state, summary string, resumePhase any) {
		percent := -1
		note := summary
		// Прогресс монотонный: ретрай задания заново проходит intake/
		// extraction, но завершённые части чтения не исчезают — пол
		// процента считается от них (иначе UI «падал» на 2% при каждом
		// транзиентном ретрае).
		readerFloor := func() int {
			if readerTotal > 0 {
				return 5 + 75*w.readerPartsDone(job)/readerTotal
			}
			return 0
		}
		switch phase {
		case "intake":
			percent = 2
			if f := readerFloor(); f > percent {
				percent = f
			}
		case "extraction":
			percent = 4
			if f := readerFloor(); f > percent {
				percent = f
			}
		case "reader":
			done := w.readerPartsDone(job)
			if readerTotal > 0 {
				percent = 5 + 75*done/readerTotal
				if percent > 80 {
					percent = 80
				}
				note = fmt.Sprintf("Чтение: часть %d из %d", done, readerTotal)
				// ETA по частям, завершённым в ЭТОМ заходе (baseline на старте):
				// счётчик в job_parts переживает рестарты, время — нет.
				if fresh := done - readBaseline; fresh > 0 && done < readerTotal {
					eta := time.Since(readStarted) / time.Duration(fresh) * time.Duration(readerTotal-done)
					note += " · осталось ≈ " + humanDuration(eta)
				}
			}
		case "composer":
			percent = 85
			note = "Составление ВОР"
		case "reviewer":
			percent = 93
			note = "Проверка ВОР"
		}
		hb.Lock()
		hb.phase, hb.note, hb.percent, hb.last = phase, note, percent, time.Now()
		hb.Unlock()
		w.progressPct(ctx, job, phase, state, note, percent)
	}
	jobMap["_three_agent_sequence"] = int64(0)
	jobMap["_three_agent_checkpoint"] = func(sequence int64, view pyx.M) {
		_ = adapter.SaveStageArtifact(jobMap, fmt.Sprintf("checkpoint.three.%08d", sequence), view,
			pyx.M{"passed": true, "artifactSha256": three.Digest(view), "programOnly": true})
	}

	// План правил — пины методологии трёх ролей.
	contract := three.LoadContract()
	if err := w.cfg.Queue.SaveRulePlan(w.cfg.DB, job, map[string]any{
		"version": pyx.GetS(contract, "methodologyVersion"), "bundleSha256": pyx.GetS(contract, "methodologySha256"),
		"roles": roleIDs(contract), "programRules": pyx.Get(contract, "technicalRules"),
	}); err != nil {
		return nil, err
	}

	w.progress(ctx, job, "intake", "running", "Проверка сохранённых оригиналов.")
	inventory, err := w.intake(ctx, job, manifest)
	if err != nil {
		return nil, err
	}
	w.progress(ctx, job, "intake", "completed", "")

	w.progress(ctx, job, "extraction", "running", "Подготовка документов.")
	prepared, err := w.prepare(ctx, job, manifest, inventory)
	if err != nil {
		return nil, err
	}
	if pyx.GetS(prepared, "status") != "prepared" {
		return nil, &contracts.RuleBlock{Code: "document_preparation_blocked"}
	}
	w.progress(ctx, job, "extraction", "completed", "")
	readerTotal = len(processing.Parts(prepared, nil))
	readStarted = time.Now()
	readBaseline = w.readerPartsDone(job)

	// Повторный заход после рестарта: вызовы, убитые вместе с прошлым
	// процессом (ответ не записан), сбрасываем — иначе immutable-журнал
	// блокирует повторное бронирование (three_agent_saved_response_not_confirmed).
	if n, err := w.cfg.Queue.ResetUnconfirmedCalls(w.cfg.DB, job); err != nil {
		return nil, err
	} else if n > 0 {
		logEvent("pto_unconfirmed_calls_reset", map[string]any{"jobId": job.ID, "count": n})
	}

	comparisonFiles := w.loadComparisonFiles(ctx, job.KitID)
	outcome = three.Execute(adapter, jobMap, manifest, prepared, three.ExecuteOptions{
		Transport:       w.cfg.Transport,
		ReaderParallel:  w.cfg.ReaderParallel,
		ComparisonFiles: comparisonFiles,
	})

	// Транзиентная остановка (шлюз/модель были недоступны): это не итог
	// обработки — сохранённый blocked-исход удаляется, задание уходит на
	// ретрай с backoff; журнал вызовов сохранён, оплаченные части реплеятся.
	if issue := pyx.GetS(outcome, "issue"); issue == "ai_call_failed" || issue == "openai_response_unknown" {
		if err := w.cfg.Queue.ResetExecutionOutcome(w.cfg.DB, job); err != nil {
			return nil, err
		}
		return nil, &contracts.RuleBlock{Code: issue}
	}

	summary := pyx.GetS(pyx.GetM(outcome, "chief"), "summary")
	if pyx.GetS(outcome, "issue") == "three_agent_saved_work_missing" {
		summary = "Сохранённые данные обработаны. Отсутствует ответ роли; новый вызов не запускался."
	}
	w.progress(ctx, job, "reviewer", "running", summary)

	seq := pyx.Num(jobMap["_three_agent_sequence"])
	body := three.Body(jobMap, manifest, outcome, seq, true, prepared)
	raw := []byte(canonjson.MustCanonical(body))
	if err := w.cfg.Deliver(ctx, job.KitID, raw); err != nil {
		return nil, fmt.Errorf("delivery_failed: %w", err)
	}
	logEvent("three_agent_delivery_prepared", map[string]any{"jobId": job.ID, "bytes": len(raw)})
	return outcome, nil
}

// control — порт control(): остановка при отмене задания снаружи.
func (w *Worker) control(ctx context.Context, job *queue.Job) error {
	var state string
	if err := w.cfg.DB.QueryRowContext(ctx, `SELECT state FROM inzh.jobs WHERE id=$1`, job.ID).Scan(&state); err != nil {
		return err
	}
	if state == "cancelled" || state == "cancel_requested" || state == "failed" {
		return &processing.ProcessingStopped{}
	}
	return w.cfg.Queue.Renew(w.cfg.DB, job)
}

// readerPartsDone — завершённые reader-части из ledger.
func (w *Worker) readerPartsDone(job *queue.Job) int {
	var n int
	if err := w.cfg.DB.QueryRow(`SELECT count(*) FROM inzh.job_parts WHERE job_id=$1 AND kind='reader' AND state='done'`, job.ID).Scan(&n); err != nil {
		return 0
	}
	return n
}

func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return "1 мин"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d мин", int(d.Minutes())+1)
	}
	return fmt.Sprintf("%d ч %02d мин", int(d.Hours()), int(d.Minutes())%60)
}

func (w *Worker) progress(ctx context.Context, job *queue.Job, phase, state, summary string) {
	w.progressPct(ctx, job, phase, state, summary, -1)
}

func (w *Worker) progressPct(ctx context.Context, job *queue.Job, phase, state, summary string, percent int) {
	if w.cfg.Progress == nil {
		return
	}
	if len(summary) > 1400 {
		summary = summary[:1400]
	}
	w.cfg.Progress(ctx, job.KitID, job.ID, phase, state, summary, percent)
}

// checkedManifest — порт checked_manifest: хеш, идентичность, протокол.
func checkedManifest(job *queue.Job) (pyx.M, error) {
	sum := sha256.Sum256([]byte(job.ManifestJSON))
	if hex.EncodeToString(sum[:]) != job.ManifestHash {
		return nil, &contracts.RuleBlock{Code: "three_agent_queue_manifest_hash"}
	}
	var manifest pyx.M
	dec := json.NewDecoder(strings.NewReader(job.ManifestJSON))
	dec.UseNumber()
	if err := dec.Decode(&manifest); err != nil {
		return nil, &contracts.RuleBlock{Code: "three_agent_queue_manifest_invalid"}
	}
	manifest = normalize(manifest).(pyx.M)
	if pyx.GetS(manifest, "jobId") != job.ID || pyx.GetS(pyx.GetM(manifest, "kit"), "id") != job.KitID {
		return nil, &contracts.RuleBlock{Code: "three_agent_queue_identity"}
	}
	if pyx.GetS(manifest, "cabinetProtocol") != three.CabinetProtocol {
		return nil, &contracts.RuleBlock{Code: "three_agent_site_delivery_adapter_required"}
	}
	return manifest, nil
}

func roleIDs(contract pyx.M) []any {
	out := []any{}
	for _, r := range pyx.GetL(contract, "roles") {
		out = append(out, pyx.Get(r.(pyx.M), "id"))
	}
	return out
}

// intake — порт инвентаризации: сверка оригиналов из MinIO с манифестом.
func (w *Worker) intake(ctx context.Context, job *queue.Job, manifest pyx.M) ([]any, error) {
	if saved := jobResultJSON(job); saved != nil {
		if inv, ok := saved["inventory"].([]any); ok && len(inv) > 0 {
			return inv, nil
		}
	}
	known, err := w.cfg.Queue.KnownFiles(w.cfg.DB, job)
	if err != nil {
		return nil, err
	}
	inventory := []any{}
	total := int64(0)
	for _, fAny := range pyx.GetL(manifest, "files") {
		if err := w.control(ctx, job); err != nil {
			return nil, err
		}
		file := fAny.(pyx.M)
		id := pyx.GetS(file, "id")
		if saved, ok := known[id]; ok {
			if saved.Size != pyx.Num(pyx.Get(file, "size")) || saved.Path != pyx.GetS(file, "path") {
				return nil, errors.New("immutable_file_conflict")
			}
			inventory = append(inventory, pyx.M{"id": saved.FileID, "path": saved.Path, "size": saved.Size, "sha256": saved.SHA256})
			total += saved.Size
			continue
		}
		item, err := w.digestOriginal(ctx, job.KitID, file)
		if err != nil {
			return nil, err
		}
		if err := w.cfg.Queue.SaveFile(w.cfg.DB, job, queue.KnownFile{
			FileID: pyx.GetS(item, "id"), Path: pyx.GetS(item, "path"),
			Size: pyx.Num(pyx.Get(item, "size")), SHA256: pyx.GetS(item, "sha256"),
		}); err != nil {
			return nil, err
		}
		inventory = append(inventory, item)
		total += pyx.Num(pyx.Get(item, "size"))
	}
	if err := w.cfg.Queue.Result(w.cfg.DB, job, map[string]any{"inventory": inventory, "bytes": total}); err != nil {
		return nil, err
	}
	job.ResultJSON, _ = json.Marshal(map[string]any{"inventory": inventory, "bytes": total})
	return inventory, nil
}

func jobResultJSON(job *queue.Job) map[string]any {
	if len(job.ResultJSON) == 0 {
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(job.ResultJSON, &m); err != nil {
		return nil
	}
	return m
}

// digestOriginal — потоковый sha256 оригинала из MinIO + сверка с манифестом.
func (w *Worker) digestOriginal(ctx context.Context, kitID string, file pyx.M) (pyx.M, error) {
	key, err := storage.SafeKey(fmt.Sprintf("kits/%s/originals/%s/%s",
		kitID, pyx.GetS(file, "sha256"), pyx.GetS(file, "path")))
	if err != nil {
		return nil, err
	}
	obj, err := w.cfg.Store.Get(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("original_fetch_failed: %w", err)
	}
	defer obj.Close()
	h := sha256.New()
	size, err := io.Copy(h, obj)
	if err != nil {
		return nil, fmt.Errorf("original_fetch_failed: %w", err)
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if size != pyx.Num(pyx.Get(file, "size")) || digest != pyx.GetS(file, "sha256") {
		return nil, errors.New("original_hash_mismatch")
	}
	return pyx.M{"id": pyx.GetS(file, "id"), "path": pyx.GetS(file, "path"), "size": size, "sha256": digest}, nil
}

// loadComparisonFiles — эталонные ВОР/ЛСР заказчика (.xlsx) из originals
// комплекта: не являются входом геометрического пайплайна, используются
// только для детерминированной сверки итоговой ВОР.
func (w *Worker) loadComparisonFiles(ctx context.Context, kitID string) []three.ComparisonFile {
	if w.cfg.Store == nil {
		return nil
	}
	keys, err := w.cfg.Store.ListBucket(ctx, w.cfg.Bucket, "kits/"+kitID+"/originals/")
	if err != nil {
		return nil
	}
	var out []three.ComparisonFile
	for _, key := range keys {
		if !strings.HasSuffix(strings.ToLower(key), ".xlsx") {
			continue
		}
		obj, err := w.cfg.Store.Get(ctx, key)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(obj, 32<<20))
		obj.Close()
		if err == nil && len(data) > 0 {
			out = append(out, three.ComparisonFile{Name: filepath.Base(key), Data: data})
		}
	}
	return out
}

// prepare — порт preparation_runner.prepare_job (базовый путь, без office/rar).
func (w *Worker) prepare(ctx context.Context, job *queue.Job, manifest pyx.M, inventory []any) (pyx.M, error) {
	limits := prep.DefaultLimits()
	if processing.BatchEnabled(manifest) {
		limits.MaxPages = int(pyx.Num(pyx.Get(processing.BatchPolicy, "maxPages")))
	}
	key := pyx.M{"inventory": inventory, "limits": limitsKey(limits), "ocr": "rus+eng",
		"contract": "INZH-PREPARED-2026.10-03.1"}
	if prep.PageReadingEnabled(manifest) {
		key["pageReadingPolicy"] = prep.PageReadingPolicy
	}
	if processing.BatchEnabled(manifest) {
		key["batchProcessing"] = processing.BatchPolicy
	}
	inputSHA, err := canonjson.Sha256(key)
	if err != nil {
		return nil, err
	}
	cached, err := w.cfg.Queue.Prepared(w.cfg.DB, job, inputSHA)
	if err != nil {
		return nil, err
	}
	if cached != nil && pyx.GetS(normalize(cached).(pyx.M), "status") == "prepared" {
		return normalize(cached).(pyx.M), nil
	}

	dir, err := os.MkdirTemp(w.cfg.TempDir, "pto-preparation-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)

	originals := []prep.Original{}
	downloaded := int64(0)
	for i, itemAny := range inventory {
		item := itemAny.(pyx.M)
		if pyx.Num(pyx.Get(item, "size")) > limits.MaxOriginalBytes ||
			downloaded+pyx.Num(pyx.Get(item, "size")) > limits.MaxUnpackedBytes {
			return nil, &contracts.RuleBlock{Code: "pilot_original_size_limit"}
		}
		downloaded += pyx.Num(pyx.Get(item, "size"))
		local := filepath.Join(dir, fmt.Sprintf("%d", i))
		if err := w.downloadOriginal(ctx, job.KitID, item, local); err != nil {
			return nil, err
		}
		originals = append(originals, prep.Original{
			ID: pyx.GetS(item, "id"), Path: pyx.GetS(item, "path"), LocalPath: local,
			Size: pyx.Num(pyx.Get(item, "size")), SHA256: pyx.GetS(item, "sha256"),
		})
	}

	metadata, blobs, err := prep.Prepare(originals, prep.Options{
		Limits: limits, UseOcr: w.cfg.UseOcr,
		Progress: func() { _ = w.cfg.Queue.Renew(w.cfg.DB, job) },
	})
	if err != nil {
		return nil, err
	}
	metadata["inputSha256"] = inputSHA
	if err := w.cfg.Queue.SavePreparation(w.cfg.DB, job, inputSHA, metadata, blobs); err != nil {
		return nil, err
	}
	return metadata, nil
}

func (w *Worker) downloadOriginal(ctx context.Context, kitID string, item pyx.M, dest string) error {
	key, err := storage.SafeKey(fmt.Sprintf("kits/%s/originals/%s/%s",
		kitID, pyx.GetS(item, "sha256"), pyx.GetS(item, "path")))
	if err != nil {
		return err
	}
	obj, err := w.cfg.Store.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("original_fetch_failed: %w", err)
	}
	defer obj.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := io.Copy(out, obj); err != nil {
		return fmt.Errorf("original_fetch_failed: %w", err)
	}
	return nil
}

// limitsKey — vars(Limits) референса (snake_case) для стабильного input_sha.
func limitsKey(l prep.Limits) pyx.M {
	return pyx.M{
		"max_original_bytes": l.MaxOriginalBytes, "max_unpacked_bytes": l.MaxUnpackedBytes,
		"max_documents": l.MaxDocuments, "max_pages": l.MaxPages, "max_depth": l.MaxDepth,
		"max_page_pdf_bytes": l.MaxPagePDFBytes, "max_native_text_chars": l.MaxNativeTextChars,
		"max_ocr_pixels": l.MaxOcrPixels, "ocr_timeout_seconds": l.OcrTimeoutSeconds,
	}
}
