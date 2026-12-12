// Package queue — порт worker/queue_db.py: PostgreSQL-очередь ПТО.
//
// Claims атомарны; неизменяемые манифесты делают повторы безопасными.
// Аренда 5 минут, attempts < 5, экспоненциальный backoff в retry.
package queue

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	// lib/pq — тот же драйвер, что у server (store/adapters/rdbms).
	_ "github.com/lib/pq"

	"github.com/madnikulin50/lowcode/agents/pto/internal/canonjson"
)

//go:embed migrations/001_queue.sql
var migration001 string

//go:embed migrations/002_rule_plans.sql
var migration002 string

//go:embed migrations/003_preparation.sql
var migration003 string

//go:embed migrations/004_agent_execution.sql
var migration004 string

//go:embed migrations/005_agent_responses.sql
var migration005 string

//go:embed migrations/006_processing_resume.sql
var migration006 string

//go:embed migrations/007_cancel_states.sql
var migration007 string

//go:embed migrations/008_job_history.sql
var migration008 string

//go:embed migrations/009_job_parts.sql
var migration009 string

var migrationSQL = []string{
	migration001, migration002, migration003,
	migration004, migration005, migration006, migration007, migration008,
	migration009,
}

// ErrLeaseLost — аналог RuntimeError('lease_lost').
var ErrLeaseLost = errors.New("lease_lost")

// Job — строка inzh.jobs + runtime-поля, которые python носил в dict job.
type Job struct {
	ID              string
	KitID           string
	ManifestJSON    string
	ManifestHash    string
	State           string
	Attempts        int
	AvailableAt     time.Time
	LeaseUntil      sql.NullTime
	LeaseOwner      string
	ResultJSON      []byte
	ErrorCode       string
	FailureReported bool
	CreatedAt       time.Time
	UpdatedAt       time.Time

	// Runtime-вложения (python: job['_reusable_calls'] и т.п.).
	Runtime JobRuntime
}

// JobRuntime — временные данные, навешиваемые на job в процессе обработки.
type JobRuntime struct {
	ReusableCalls          map[string]ReplayRecord
	ReuseManifest          map[string]any
	InputsRestored         bool
	ParentForUsage         *Job
	TechnicalResumePaidVOR []string
	ReviewParent           map[string]any
	ParameterParent        map[string]any
	// Hooks — аналог job['_reader_journal'], job['_progress'] и т.д.
	ReaderJournalHook func(stage string, artifact, validation map[string]any)
	ProgressHook      func(phase, state, summary string)
	ControlHook       func() error
}

// ReplayRecord — запись переиспользуемого вызова (compact_responses.replay_record).
type ReplayRecord struct {
	Phase           string
	State           string
	RequestSHA256   string
	Model           string
	ArtifactJSON    json.RawMessage
	RawOutputJSON   json.RawMessage
	ResponseJSON    map[string]any
	DurationMs      int
	ReusedFromJobID string
}

// Queue — порт Queue.
type Queue struct {
	DSN string
}

// New — конструктор.
func New(dsn string) *Queue { return &Queue{DSN: dsn} }

// Connect — database/sql соединение.
func (q *Queue) Connect() (*sql.DB, error) {
	db, err := sql.Open("postgres", q.DSN)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)
	return db, nil
}

// Migrate — advisory lock + все миграции идемпотентно.
func (q *Queue) Migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(87361003)`); err != nil {
		return err
	}
	for i, m := range migrationSQL {
		if _, err := tx.Exec(m); err != nil {
			return fmt.Errorf("migration %03d: %w", i+1, err)
		}
	}
	return tx.Commit()
}

// Check — проверка связи с очередью (порт Queue.check; пустая таблица — ок).
func (q *Queue) Check(db *sql.DB) error {
	var one int
	err := db.QueryRow(`SELECT 1 FROM inzh.jobs LIMIT 1`).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	return err
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// ManifestJob — вход import_job: сырой манифест + его хеш.
type ManifestJob struct {
	ID        string
	Manifest  string
	Hash      string
	Technical bool
}

// ImportJob — порт import_job: вставка неизменяемого манифеста.
func (q *Queue) ImportJob(db *sql.DB, job ManifestJob) (map[string]any, error) {
	if sha256Hex([]byte(job.Manifest)) != job.Hash {
		return nil, errors.New("manifest_hash_mismatch")
	}
	var manifest map[string]any
	if err := json.Unmarshal([]byte(job.Manifest), &manifest); err != nil {
		return nil, err
	}
	if manifest["version"] != float64(1) && manifest["version"] != json.Number("1") && fmt.Sprint(manifest["version"]) != "1" {
		return nil, errors.New("unsupported_manifest")
	}
	if fmt.Sprint(manifest["jobId"]) != job.ID {
		return nil, errors.New("unsupported_manifest")
	}
	kitID := fmt.Sprint(manifest["kit"].(map[string]any)["id"])
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`INSERT INTO inzh.jobs(id,kit_id,manifest_json,manifest_hash) VALUES($1,$2,$3,$4) ON CONFLICT(id) DO NOTHING`,
		job.ID, kitID, job.Manifest, job.Hash); err != nil {
		return nil, err
	}
	var saved string
	if err := tx.QueryRow(`SELECT manifest_hash FROM inzh.jobs WHERE id=$1`, job.ID).Scan(&saved); err != nil {
		return nil, err
	}
	if saved != job.Hash {
		return nil, errors.New("immutable_manifest_conflict")
	}
	return manifest, tx.Commit()
}

// ClaimContext — Claim с контекстом: при сне машины или пропавшем
// соединении запрос отменяется по дедлайну, а не висит навсегда
// (висящий Claim молча блокировал весь воркер).
func (q *Queue) ClaimContext(ctx context.Context, db *sql.DB, onlyID string) (*Job, error) {
	owner := newLeaseOwner()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE inzh.jobs SET state='failed',error_code='attempts_exhausted',updated_at=now()
		WHERE attempts>=10 AND state IN ('pending','running','delivering') AND (lease_until IS NULL OR lease_until<now())`); err != nil {
		return nil, err
	}
	var j Job
	err = tx.QueryRowContext(ctx, `WITH candidate AS (
		SELECT id FROM inzh.jobs WHERE attempts<10 AND (
		 (state='pending' AND available_at<=now()) OR
		 (state IN ('running','delivering') AND lease_until<now())
		) AND ($1::text IS NULL OR id=$1) ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1
		) UPDATE inzh.jobs j SET state=CASE WHEN j.result_json IS NULL THEN 'running' ELSE 'delivering' END,
		 attempts=attempts+1,lease_owner=$2,lease_until=now()+interval '120 minutes',updated_at=now()
		 FROM candidate c WHERE j.id=c.id RETURNING j.id,j.kit_id,j.manifest_json,j.manifest_hash,j.state,
		 j.attempts,j.result_json::text,j.error_code,j.failure_reported,j.created_at,j.updated_at`,
		nullableID(onlyID), owner).Scan(&j.ID, &j.KitID, &j.ManifestJSON, &j.ManifestHash, &j.State, &j.Attempts,
		&j.ResultJSON, &j.ErrorCode, &j.FailureReported, &j.CreatedAt, &j.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Commit()
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.LeaseOwner = owner
	j.Runtime = JobRuntime{ReusableCalls: map[string]ReplayRecord{}}
	return &j, tx.Commit()
}

// Claim — атомарная аренда следующего задания.
// onlyID != "" — аренда конкретного задания. Возвращает nil, если пусто.
func (q *Queue) Claim(db *sql.DB, onlyID string) (*Job, error) {
	owner := newLeaseOwner()
	tx, err := db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	// Просроченные попытки явно падают, а не висят вечно.
	if _, err := tx.Exec(`UPDATE inzh.jobs SET state='failed',error_code='attempts_exhausted',updated_at=now()
		WHERE attempts>=10 AND state IN ('pending','running','delivering') AND (lease_until IS NULL OR lease_until<now())`); err != nil {
		return nil, err
	}
	var j Job
	err = tx.QueryRow(`WITH candidate AS (
		SELECT id FROM inzh.jobs WHERE attempts<10 AND (
		 (state='pending' AND available_at<=now()) OR
		 (state IN ('running','delivering') AND lease_until<now())
		) AND ($1::text IS NULL OR id=$1) ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1
		) UPDATE inzh.jobs j SET state=CASE WHEN j.result_json IS NULL THEN 'running' ELSE 'delivering' END,
		 attempts=attempts+1,lease_owner=$2,lease_until=now()+interval '120 minutes',updated_at=now()
		 FROM candidate c WHERE j.id=c.id RETURNING j.id,j.kit_id,j.manifest_json,j.manifest_hash,j.state,
		 j.attempts,j.result_json::text,j.error_code,j.failure_reported,j.created_at,j.updated_at`,
		nullableID(onlyID), owner).Scan(&j.ID, &j.KitID, &j.ManifestJSON, &j.ManifestHash, &j.State, &j.Attempts,
		&j.ResultJSON, &j.ErrorCode, &j.FailureReported, &j.CreatedAt, &j.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Commit()
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j.LeaseOwner = owner
	j.Runtime = JobRuntime{ReusableCalls: map[string]ReplayRecord{}}
	return &j, tx.Commit()
}

func nullableID(id string) any {
	if id == "" {
		return nil
	}
	return id
}

func newLeaseOwner() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Renew — продление аренды (порт renew).
func (q *Queue) Renew(db *sql.DB, job *Job) error {
	res, err := db.Exec(`UPDATE inzh.jobs SET lease_until=now()+interval '120 minutes',updated_at=now()
		WHERE id=$1 AND lease_owner=$2 AND lease_until>now() AND state IN ('running','delivering')`, job.ID, job.LeaseOwner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrLeaseLost
	}
	return nil
}

func (q *Queue) lease(tx *sql.Tx, job *Job) error {
	var id string
	if err := tx.QueryRow(`SELECT id FROM inzh.jobs WHERE id=$1 AND lease_owner=$2 AND lease_until>now() FOR UPDATE`,
		job.ID, job.LeaseOwner).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrLeaseLost
		}
		return err
	}
	return nil
}

// KnownFile — строка inzh.files.
type KnownFile struct {
	FileID string `json:"id"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// KnownFiles — порт known_files.
func (q *Queue) KnownFiles(db *sql.DB, job *Job) (map[string]KnownFile, error) {
	rows, err := db.Query(`SELECT file_id,path,size,sha256 FROM inzh.files WHERE job_id=$1`, job.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]KnownFile{}
	for rows.Next() {
		var f KnownFile
		if err := rows.Scan(&f.FileID, &f.Path, &f.Size, &f.SHA256); err != nil {
			return nil, err
		}
		out[f.FileID] = f
	}
	return out, rows.Err()
}

// SaveFile — порт save_file (renew + insert-conflict-do-nothing).
func (q *Queue) SaveFile(db *sql.DB, job *Job, item KnownFile) error {
	if err := q.Renew(db, job); err != nil {
		return err
	}
	_, err := db.Exec(`INSERT INTO inzh.files(job_id,file_id,path,size,sha256) VALUES($1,$2,$3,$4,$5) ON CONFLICT(job_id,file_id) DO NOTHING`,
		job.ID, item.FileID, item.Path, item.Size, item.SHA256)
	return err
}

// Result — порт result: результат + переход в delivering.
func (q *Queue) Result(db *sql.DB, job *Job, result map[string]any) error {
	raw, err := canonjson.MarshalClean(result)
	if err != nil {
		return err
	}
	res, err := db.Exec(`UPDATE inzh.jobs SET result_json=$1,state='delivering',updated_at=now()
		WHERE id=$2 AND lease_owner=$3 AND lease_until>now()`, raw, job.ID, job.LeaseOwner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrLeaseLost
	}
	return nil
}

// Done — порт done.
func (q *Queue) Done(db *sql.DB, job *Job) error {
	res, err := db.Exec(`UPDATE inzh.jobs SET state='done',lease_until=NULL,lease_owner=NULL,error_code='',updated_at=now()
		WHERE id=$1 AND lease_owner=$2 AND lease_until>now()`, job.ID, job.LeaseOwner)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrLeaseLost
	}
	return nil
}

// DeferBackground — порт defer_background: фоновый ответ ждёт опроса, attempt не тратится.
func (q *Queue) DeferBackground(db *sql.DB, job *Job) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.lease(tx, job); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE inzh.jobs SET state='pending',attempts=greatest(attempts-1,0),
		available_at=now()+interval '10 seconds',lease_until=NULL,lease_owner=NULL,error_code='',updated_at=now()
		WHERE id=$1 AND lease_owner=$2`, job.ID, job.LeaseOwner); err != nil {
		return err
	}
	return tx.Commit()
}

// Retry — порт retry: backoff min(300, 2^attempts*5) секунд.
func (q *Queue) Retry(db *sql.DB, job *Job, errorCode string) error {
	delay := 1 << min(job.Attempts, 6) * 5
	if delay > 300 {
		delay = 300
	}
	// Транзиентные перегрузки ИИ (шлюз/Ollama заняты): ретрай через 5 секунд
	// гарантированно падает снова и жжёт попытки — ждём дольше (90с → 15мин).
	if errorCode == "ai_call_failed" || errorCode == "openai_response_unknown" {
		delay = 90 << min(job.Attempts, 4)
		if delay > 900 {
			delay = 900
		}
	}
	_, err := db.Exec(`UPDATE inzh.jobs SET state=CASE WHEN attempts>=10 THEN 'failed' ELSE 'pending' END,error_code=$1,
		available_at=now()+$2*interval '1 second',lease_until=NULL,lease_owner=NULL,updated_at=now()
		WHERE id=$3 AND lease_owner=$4`, errorCode, delay, job.ID, job.LeaseOwner)
	return err
}

// Failure — строка из failures().
type Failure struct {
	ID           string
	ManifestHash string
	ErrorCode    string
}

// Failures — порт failures.
func (q *Queue) Failures(db *sql.DB) ([]Failure, error) {
	rows, err := db.Query(`SELECT id,manifest_hash,error_code FROM inzh.jobs WHERE state='failed' AND NOT failure_reported ORDER BY updated_at LIMIT 10`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Failure
	for rows.Next() {
		var f Failure
		if err := rows.Scan(&f.ID, &f.ManifestHash, &f.ErrorCode); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// FailureSent — порт failure_sent.
func (q *Queue) FailureSent(db *sql.DB, jobID string, verified bool) error {
	_, err := db.Exec(`UPDATE inzh.jobs SET failure_reported=true,state=CASE WHEN $1 THEN 'done' ELSE state END WHERE id=$2`, verified, jobID)
	return err
}

// CancelPending — порт cancel_pending; true = отменён (или уже cancelled/отсутствует).
func (q *Queue) CancelPending(db *sql.DB, id string) (bool, error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var state string
	if err := tx.QueryRow(`SELECT state FROM inzh.jobs WHERE id=$1 FOR UPDATE`, id).Scan(&state); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			_ = tx.Commit()
			return true, nil
		}
		return false, err
	}
	if state == "cancelled" {
		_ = tx.Commit()
		return true, nil
	}
	res, err := tx.Exec(`UPDATE inzh.jobs SET state='cancelled',lease_owner=NULL,lease_until=NULL,updated_at=now()
		WHERE id=$1 AND (lease_until IS NULL OR lease_until<now())`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, tx.Commit()
}

// Cancel — порт cancel (по активной аренде).
func (q *Queue) Cancel(db *sql.DB, job *Job) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := q.lease(tx, job); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE inzh.jobs SET state='cancelled',lease_owner=NULL,lease_until=NULL,updated_at=now() WHERE id=$1`, job.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// CancellationJob — порт cancellation_job.
func (q *Queue) CancellationJob(db *sql.DB, id string) (*Job, error) {
	var j Job
	err := db.QueryRow(`SELECT id,kit_id,manifest_json,manifest_hash,state,attempts,error_code,failure_reported,created_at,updated_at
		FROM inzh.jobs WHERE id=$1`, id).Scan(&j.ID, &j.KitID, &j.ManifestJSON, &j.ManifestHash, &j.State, &j.Attempts,
		&j.ErrorCode, &j.FailureReported, &j.CreatedAt, &j.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}
