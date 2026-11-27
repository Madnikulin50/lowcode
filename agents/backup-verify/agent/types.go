package agent

import (
	"sync"
	"time"

	"github.com/madnikulin50/lowcode/agents/sdk"
)

// JobKind — вид запуска проверки/учения.
type JobKind string

const (
	KindCheck    JobKind = "check"
	KindDrill    JobKind = "drill"
	KindCanary   JobKind = "canary"
	KindDiscover JobKind = "discover"
)

// Verdict — итоговый вердикт контент-проверки (FR-3.8 ТЗ).
type Verdict string

const (
	VerdictClean      Verdict = "clean"
	VerdictInfected   Verdict = "infected"
	VerdictEncrypted  Verdict = "encrypted"
	VerdictCorrupt    Verdict = "corrupt"
	VerdictSuspicious Verdict = "suspicious"
	VerdictMixed      Verdict = "mixed"
	VerdictUnknown    Verdict = "unknown"
)

// JobStatus — доменная джоба агента (in-memory, как у backup).
type JobStatus struct {
	mu       sync.RWMutex
	ID       string
	Kind     JobKind
	Status   sdk.Status
	Progress float64
	Message  string
	Error    string

	RecordID    string // запись checks (создаётся цепочкой, А5)
	NamespaceID string
	Token       string
	CallbackURL string

	StartedAt  time.Time
	FinishedAt *time.Time
	Result     map[string]any
	Items      any // объекты защиты при discover
}

func (st *JobStatus) snapshot() (sdk.Status, float64, string, string) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.Status, st.Progress, st.Message, st.Error
}

func (st *JobStatus) setMessage(msg string) {
	st.mu.Lock()
	st.Message = msg
	st.mu.Unlock()
}

func (st *JobStatus) setResult(v map[string]any) {
	st.mu.Lock()
	st.Result = v
	st.mu.Unlock()
}

func (st *JobStatus) setItems(v any) {
	st.mu.Lock()
	st.Items = v
	st.mu.Unlock()
}

// finish фиксирует финальный статус и возвращает envelope-событие.
func (st *JobStatus) finish(err error) sdk.EventKind {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	st.FinishedAt = &now
	st.Progress = 100
	if err != nil {
		st.Status = sdk.StatusFailed
		st.Error = err.Error()
		return sdk.KindFailed
	}
	st.Status = sdk.StatusCompleted
	return sdk.KindComplete
}
