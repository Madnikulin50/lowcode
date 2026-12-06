package queue

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

// testDSN — ОТДЕЛЬНАЯ БД для интеграционных тестов очереди: тесты сеют
// задания, которые воркеры реального стенда подхватывали бы первыми
// (ORDER BY available_at), блокируя боевые комплекты.
// Пропускаем тест, если БД недоступна.
func testDSN() string {
	if d := os.Getenv("PTO_TEST_DSN"); d != "" {
		return d
	}
	return "postgres://postgres:Zse45rdx@127.0.0.1:5432/pto_queue_test?sslmode=disable"
}

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", testDSN())
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	if err := db.Ping(); err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func uniqueID(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("%d-%s", time.Now().UnixNano(), t.Name())
}

func seedJob(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	manifest := map[string]any{
		"version": 1, "jobId": id,
		"kit": map[string]any{"id": "kit-" + id},
	}
	raw, _ := json.Marshal(manifest)
	q := New(testDSN())
	_, err := q.ImportJob(db, ManifestJob{ID: id, Manifest: string(raw), Hash: sha256Hex(raw)})
	if err != nil {
		t.Fatalf("import: %v", err)
	}
}

func TestMigrateIdempotent(t *testing.T) {
	db := testDB(t)
	q := New(testDSN())
	if err := q.Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := q.Migrate(db); err != nil {
		t.Fatalf("migrate 2nd: %v", err)
	}
	if err := q.Check(db); err != nil {
		t.Fatalf("check: %v", err)
	}
}

func TestImportImmutableManifest(t *testing.T) {
	db := testDB(t)
	q := New(testDSN())
	if err := q.Migrate(db); err != nil {
		t.Fatal(err)
	}
	id := uniqueID(t)
	seedJob(t, db, id)
	// Повторный import того же манифеста — ок.
	manifest := map[string]any{"version": 1, "jobId": id, "kit": map[string]any{"id": "kit-" + id}}
	raw, _ := json.Marshal(manifest)
	if _, err := q.ImportJob(db, ManifestJob{ID: id, Manifest: string(raw), Hash: sha256Hex(raw)}); err != nil {
		t.Fatalf("reimport: %v", err)
	}
	// Конфликтующий хеш — отказ.
	bad := map[string]any{"version": 1, "jobId": id, "kit": map[string]any{"id": "other"}}
	badRaw, _ := json.Marshal(bad)
	if _, err := q.ImportJob(db, ManifestJob{ID: id, Manifest: string(badRaw), Hash: sha256Hex(badRaw)}); err == nil || err.Error() != "immutable_manifest_conflict" {
		t.Fatalf("expected immutable_manifest_conflict, got %v", err)
	}
}

func TestClaimRenewResultDone(t *testing.T) {
	db := testDB(t)
	q := New(testDSN())
	if err := q.Migrate(db); err != nil {
		t.Fatal(err)
	}
	id := uniqueID(t)
	seedJob(t, db, id)
	job, err := q.Claim(db, id)
	if err != nil || job == nil {
		t.Fatalf("claim: %v %v", job, err)
	}
	if job.State != "running" {
		t.Fatalf("state: %s", job.State)
	}
	if err := q.Renew(db, job); err != nil {
		t.Fatalf("renew: %v", err)
	}
	// Чужая аренда не продлевается.
	other := *job
	other.LeaseOwner = "not-the-owner"
	if err := q.Renew(db, &other); err != ErrLeaseLost {
		t.Fatalf("expected lease_lost, got %v", err)
	}
	if err := q.Result(db, job, map[string]any{"ok": true}); err != nil {
		t.Fatalf("result: %v", err)
	}
	if err := q.Done(db, job); err != nil {
		t.Fatalf("done: %v", err)
	}
	// Повторный claim завершённого задания не происходит.
	again, err := q.Claim(db, id)
	if err != nil || again != nil {
		t.Fatalf("claim done: %v %v", again, err)
	}
}

func TestRetryBackoffAndFailures(t *testing.T) {
	db := testDB(t)
	q := New(testDSN())
	if err := q.Migrate(db); err != nil {
		t.Fatal(err)
	}
	id := uniqueID(t)
	seedJob(t, db, id)
	job, err := q.Claim(db, id)
	if err != nil || job == nil {
		t.Fatal(err)
	}
	if err := q.Retry(db, job, "boom"); err != nil {
		t.Fatal(err)
	}
	failures, err := q.Failures(db)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range failures {
		if f.ID == id {
			found = true
		}
	}
	if found {
		t.Fatal("retry should leave job pending, not failed")
	}
	// attempts>=10 с протухшей арендой → attempts_exhausted при следующем claim.
	if _, err := db.Exec(`UPDATE inzh.jobs SET attempts=10,state='running',lease_until=now()-interval '1 minute',lease_owner='gone',available_at=now() WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	_, _ = q.Claim(db, "")
	failures, err = q.Failures(db)
	if err != nil {
		t.Fatal(err)
	}
	found = false
	for _, f := range failures {
		if f.ID == id && f.ErrorCode == "attempts_exhausted" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected attempts_exhausted failure")
	}
	if err := q.FailureSent(db, id, false); err != nil {
		t.Fatal(err)
	}
}

func TestAgentCallLifecycle(t *testing.T) {
	db := testDB(t)
	q := New(testDSN())
	if err := q.Migrate(db); err != nil {
		t.Fatal(err)
	}
	id := uniqueID(t)
	seedJob(t, db, id)
	job, err := q.Claim(db, id)
	if err != nil || job == nil {
		t.Fatal(err)
	}
	call, added, err := q.ReserveAgentCall(db, job, "extractor-a.p1", "sha-1", "model-x", "Разбор ПД")
	if err != nil || !added {
		t.Fatalf("reserve: %v %v", call, err)
	}
	if call.State != "requested" {
		t.Fatalf("state %s", call.State)
	}
	// Повторное бронирование той же фазы не дублирует.
	_, added, err = q.ReserveAgentCall(db, job, "extractor-a.p1", "sha-1", "model-x", "Разбор ПД")
	if err != nil || added {
		t.Fatalf("reserve again: %v", err)
	}
	if err := q.ReceiveAgentResponse(db, job, "extractor-a.p1", map[string]any{"raw": true}, map[string]any{"part": 1}, 100); err != nil {
		t.Fatal(err)
	}
	if err := q.FinishAgentCall(db, job, "extractor-a.p1", "completed", map[string]any{"entities": []any{}}, map[string]any{}, 100, ""); err != nil {
		t.Fatal(err)
	}
	calls, err := q.AgentCalls(db, job)
	if err != nil || len(calls) != 1 {
		t.Fatalf("calls: %v %v", calls, err)
	}
	if calls[0].State != "completed" {
		t.Fatalf("final state %s", calls[0].State)
	}
	// Конфликт неизменяемости: повторный finish отклоняется.
	if err := q.FinishAgentCall(db, job, "extractor-a.p1", "completed", map[string]any{}, map[string]any{}, 1, ""); err == nil || err.Error() != "immutable_agent_call_conflict" {
		t.Fatalf("expected immutable_agent_call_conflict, got %v", err)
	}
	if err := q.UsageSent(db, job, "extractor-a.p1"); err != nil {
		t.Fatal(err)
	}
}

func TestStageArtifactsAndOutcomes(t *testing.T) {
	db := testDB(t)
	q := New(testDSN())
	if err := q.Migrate(db); err != nil {
		t.Fatal(err)
	}
	id := uniqueID(t)
	seedJob(t, db, id)
	job, err := q.Claim(db, id)
	if err != nil || job == nil {
		t.Fatal(err)
	}
	artifact := map[string]any{"outputs": []any{"x"}, "n": 1}
	validation := map[string]any{"passed": true, "artifactSha256": "deadbeef"}
	if err := q.SaveStageArtifact(db, job, "inventory", artifact, validation); err != nil {
		t.Fatal(err)
	}
	arts, err := q.ReaderArtifacts(db, job)
	if err != nil || len(arts) != 0 {
		t.Fatalf("reader artifacts should exclude inventory: %v %v", arts, err)
	}
	outcome := map[string]any{"result": map[string]any{"verifiedEntitiesSha256": "abc"}}
	if err := q.SaveExecutionOutcome(db, job, outcome); err != nil {
		t.Fatal(err)
	}
	got, err := q.ExecutionOutcome(db, job)
	if err != nil || fmt.Sprint(got["result"]) == "" {
		t.Fatalf("outcome: %v %v", got, err)
	}
	// Конфликтующий итог отклоняется.
	bad := map[string]any{"result": map[string]any{"verifiedEntitiesSha256": "xyz"}}
	if err := q.SaveExecutionOutcome(db, job, bad); err == nil || err.Error() != "immutable_execution_outcome_conflict" {
		t.Fatalf("expected immutable_execution_outcome_conflict, got %v", err)
	}
}

func TestRepairBudgetAncestry(t *testing.T) {
	db := testDB(t)
	q := New(testDSN())
	if err := q.Migrate(db); err != nil {
		t.Fatal(err)
	}
	root := uniqueID(t) + "-root"
	child := uniqueID(t) + "-child"
	stranger := uniqueID(t) + "-stranger"
	seedJob(t, db, root)
	// child — продолжение root.
	manifest := map[string]any{
		"version": 1, "jobId": child,
		"kit":    map[string]any{"id": "kit-" + root},
		"resume": map[string]any{"parentJobId": root},
	}
	raw, _ := json.Marshal(manifest)
	if _, err := q.ImportJob(db, ManifestJob{ID: child, Manifest: string(raw), Hash: sha256Hex(raw)}); err != nil {
		t.Fatal(err)
	}
	seedJob(t, db, stranger)
	childJob, err := q.Claim(db, child)
	if err != nil || childJob == nil {
		t.Fatal(err)
	}
	got, err := q.ClaimThreeRepair(db, childJob, root, "plan-sha")
	if err != nil {
		t.Fatalf("claim repair: %v", err)
	}
	if fmt.Sprint(got["rootJobId"]) != root {
		t.Fatalf("repair root: %v", got)
	}
	// Повторный claim возвращает сохранённое значение.
	again, err := q.ClaimThreeRepair(db, childJob, root, "plan-sha")
	if err != nil || fmt.Sprint(again["rootJobId"]) != root {
		t.Fatalf("claim repair again: %v %v", again, err)
	}
	// Чужой корень (нет родословной) — отказ.
	if _, err := q.ClaimThreeRepair(db, childJob, stranger, "plan-sha"); err == nil || err.Error() != "three_agent_repair_root_invalid" {
		t.Fatalf("expected three_agent_repair_root_invalid, got %v", err)
	}
}
