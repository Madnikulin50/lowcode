package aiworker

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

type memSource struct {
	mu   sync.Mutex
	defs map[string]*Definition
}

func (s *memSource) Get(_ context.Context, handle string) (*Definition, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.defs[handle]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *d
	cp.Namespaces = append([]string(nil), d.Namespaces...)
	return &cp, nil
}

func (s *memSource) setNamespaces(handle string, ns ...string) {
	s.mu.Lock()
	s.defs[handle].Namespaces = ns
	s.mu.Unlock()
}

type memJournal struct {
	recs      []*Record
	beginErr  error
	finishErr error
}

func (j *memJournal) Begin(_ context.Context, r *Record) error {
	if j.beginErr != nil {
		return j.beginErr
	}
	r.ID = uint64(len(j.recs) + 1)
	cp := *r
	j.recs = append(j.recs, &cp)
	return nil
}

func (j *memJournal) Finish(_ context.Context, r *Record) error {
	if j.finishErr != nil {
		return j.finishErr
	}
	cp := *r
	j.recs[r.ID-1] = &cp
	return nil
}

func (j *memJournal) last() *Record { return j.recs[len(j.recs)-1] }

func newRunner(src *memSource, j *memJournal, agent AgentFunc) *Runner {
	return &Runner{
		Source:  src,
		Gate:    Gate{CanCall: allowAll, License: licenseOff()},
		Journal: j,
		Agent:   agent,
	}
}

func baseSource() *memSource {
	return &memSource{defs: map[string]*Definition{
		"w": {ID: 5, Handle: "w", Name: "Работник", SystemPrompt: "p", Model: "main", Enabled: true, Namespaces: []string{"42"}, MaxSteps: 3},
	}}
}

var testCaller = Caller{UserID: 7, NamespaceID: 42, NamespaceSlug: "stroyka"}

func okAgent(model string) AgentFunc {
	return func(context.Context, aiagent.AgentConfig, string, map[string]interface{}) *aiagent.AgentResult {
		return &aiagent.AgentResult{
			Success: true, Output: "ответ", Model: model, LLMCalls: 2, PromptTokens: 100, CompletionTokens: 20,
			Steps: []aiagent.AgentStep{{Tools: []chat.ToolCall{{Name: "search_records"}, {Name: "search_records"}, {Name: "search_documents"}}}},
		}
	}
}

func TestRunSuccessRecordsCostAndTools(t *testing.T) {
	j := &memJournal{}
	res, err := newRunner(baseSource(), j, okAgent("main")).Run(context.Background(), Request{Handle: "W", Input: "вопрос", Caller: testCaller})
	if err != nil {
		t.Fatal(err)
	}
	rec := j.last()
	if rec.Status != StatusDone || res.Record.Status != StatusDone {
		t.Fatalf("status = %q", rec.Status)
	}
	if rec.Model != "main" || rec.Fallback || rec.LLMCalls != 2 || rec.TokensIn != 100 || rec.TokensOut != 20 {
		t.Fatalf("cost not recorded: %+v", rec)
	}
	if len(rec.Tools) != 2 || rec.Tools[0] != "search_records" || rec.Tools[1] != "search_documents" {
		t.Fatalf("tools = %v", rec.Tools)
	}
	if rec.UserID != 7 || rec.NamespaceID != 42 || rec.WorkerID != 5 || rec.Request != "вопрос" || rec.FinishedAt.IsZero() {
		t.Fatalf("identity/time not recorded: %+v", rec)
	}
}

func TestRunMarksFallback(t *testing.T) {
	j := &memJournal{}
	if _, err := newRunner(baseSource(), j, okAgent("backup")).Run(context.Background(), Request{Handle: "w", Caller: testCaller}); err != nil {
		t.Fatal(err)
	}
	if !j.last().Fallback || j.last().Model != "backup" {
		t.Fatalf("fallback not marked: %+v", j.last())
	}
}

func TestRunFailureKeepsSpentResources(t *testing.T) {
	agent := func(context.Context, aiagent.AgentConfig, string, map[string]interface{}) *aiagent.AgentResult {
		return &aiagent.AgentResult{Error: "boom", Model: "main", LLMCalls: 1, PromptTokens: 10}
	}
	j := &memJournal{}
	res, err := newRunner(baseSource(), j, agent).Run(context.Background(), Request{Handle: "w", Caller: testCaller})
	if err != nil {
		t.Fatal(err)
	}
	if rec := j.last(); rec.Status != StatusFailed || rec.Error != "boom" || rec.LLMCalls != 1 || rec.TokensIn != 10 {
		t.Fatalf("failed record = %+v", rec)
	}
	if res.Record.Status != StatusFailed {
		t.Fatal("result must carry the failure")
	}
}

func TestRunStepLimit(t *testing.T) {
	agent := func(context.Context, aiagent.AgentConfig, string, map[string]interface{}) *aiagent.AgentResult {
		return &aiagent.AgentResult{Error: "max steps exceeded", LLMCalls: 3, PromptTokens: 30}
	}
	j := &memJournal{}
	if _, err := newRunner(baseSource(), j, agent).Run(context.Background(), Request{Handle: "w", Caller: testCaller}); err != nil {
		t.Fatal(err)
	}
	if rec := j.last(); rec.Status != StatusFailed || rec.DenyCode != DenyLimit || rec.LLMCalls != 3 {
		t.Fatalf("step limit record = %+v", rec)
	}
}

func TestRunTokenLimit(t *testing.T) {
	src := baseSource()
	src.defs["w"].MaxTokens = 50
	j := &memJournal{}
	if _, err := newRunner(src, j, okAgent("main")).Run(context.Background(), Request{Handle: "w", Caller: testCaller}); err != nil {
		t.Fatal(err)
	}
	rec := j.last()
	if rec.Status != StatusFailed || rec.DenyCode != DenyLimit || rec.TokensIn != 100 {
		t.Fatalf("token limit record = %+v", rec)
	}
}

func TestRunSharedBudgetExhaustedDoesNotCallModel(t *testing.T) {
	called := false
	agent := func(context.Context, aiagent.AgentConfig, string, map[string]interface{}) *aiagent.AgentResult {
		called = true
		return &aiagent.AgentResult{Success: true}
	}
	b := aiagent.NewBudget(10, 0)
	b.Charge(1, 10)
	j := &memJournal{}
	if _, err := newRunner(baseSource(), j, agent).Run(context.Background(), Request{Handle: "w", Caller: testCaller, Budget: b}); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("model must not be called with an exhausted budget")
	}
	if rec := j.last(); rec.Status != StatusFailed || rec.DenyCode != DenyLimit {
		t.Fatalf("record = %+v", rec)
	}
}

func TestRunDeniedIsJournaledWithCode(t *testing.T) {
	called := false
	agent := func(context.Context, aiagent.AgentConfig, string, map[string]interface{}) *aiagent.AgentResult {
		called = true
		return nil
	}
	src := baseSource()
	j := &memJournal{}
	r := newRunner(src, j, agent)
	r.Gate.CanCall = allowNone

	res, err := r.Run(context.Background(), Request{Handle: "w", Caller: testCaller})
	if res != nil || DenyCodeOf(err) != DenyNoPermission {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if called {
		t.Fatal("denied run must not reach the model")
	}
	if rec := j.last(); rec.Status != StatusDenied || rec.DenyCode != DenyNoPermission || rec.UserID != 7 {
		t.Fatalf("denial record = %+v", rec)
	}
}

func TestRunUnknownWorker(t *testing.T) {
	j := &memJournal{}
	_, err := newRunner(baseSource(), j, okAgent("main")).Run(context.Background(), Request{Handle: "nope", Caller: testCaller})
	if !errors.Is(err, ErrNotFound) || len(j.recs) != 0 {
		t.Fatalf("err=%v recs=%d", err, len(j.recs))
	}
}

func TestRunStopsWhenJournalUnavailable(t *testing.T) {
	called := false
	agent := func(context.Context, aiagent.AgentConfig, string, map[string]interface{}) *aiagent.AgentResult {
		called = true
		return &aiagent.AgentResult{Success: true}
	}
	j := &memJournal{beginErr: errors.New("db down")}
	if _, err := newRunner(baseSource(), j, agent).Run(context.Background(), Request{Handle: "w", Caller: testCaller}); err == nil {
		t.Fatal("want error")
	}
	if called {
		t.Fatal("no run without a journal entry")
	}
}

// narrowing the worker's namespace list while a run is in progress does not
// interrupt it, but the next run is denied
func TestRunContinuesWhenNamespacesNarrowedMidRun(t *testing.T) {
	src := baseSource()
	j := &memJournal{}
	agent := func(context.Context, aiagent.AgentConfig, string, map[string]interface{}) *aiagent.AgentResult {
		src.setNamespaces("w", "99")
		return &aiagent.AgentResult{Success: true, Output: "готово", Model: "main", LLMCalls: 1}
	}
	r := newRunner(src, j, agent)

	if _, err := r.Run(context.Background(), Request{Handle: "w", Caller: testCaller}); err != nil {
		t.Fatalf("in-flight run must finish: %v", err)
	}
	if j.last().Status != StatusDone {
		t.Fatalf("status = %q", j.last().Status)
	}
	_, err := r.Run(context.Background(), Request{Handle: "w", Caller: testCaller})
	if DenyCodeOf(err) != DenyNamespace {
		t.Fatalf("next run must be denied, got %v", err)
	}
	if j.last().Status != StatusDenied || j.last().DenyCode != DenyNamespace {
		t.Fatalf("record = %+v", j.last())
	}
}

func TestRunPinsCallerNamespaceInContext(t *testing.T) {
	var got interface{}
	agent := func(ctx context.Context, _ aiagent.AgentConfig, _ string, _ map[string]interface{}) *aiagent.AgentResult {
		got = ctx.Value(chat.EnvNamespaceID)
		return &aiagent.AgentResult{Success: true}
	}
	if _, err := newRunner(baseSource(), &memJournal{}, agent).Run(context.Background(), Request{Handle: "w", Caller: testCaller}); err != nil {
		t.Fatal(err)
	}
	if id, ok := got.(uint64); !ok || id != 42 {
		t.Fatalf("namespace in ctx = %#v, want uint64(42)", got)
	}
}

func TestRunReadOnlyDropsMutatingTools(t *testing.T) {
	var got []chat.ToolDef
	agent := func(_ context.Context, cfg aiagent.AgentConfig, _ string, _ map[string]interface{}) *aiagent.AgentResult {
		got = cfg.Tools
		return &aiagent.AgentResult{Success: true}
	}
	src := baseSource()
	src.defs["w"].Tools.Mutating = true
	r := newRunner(src, &memJournal{}, agent)
	r.Tools = func(context.Context, Definition, Caller) []chat.ToolDef {
		return []chat.ToolDef{{Name: "search_records"}, {Name: "update_record", Mutating: true}}
	}
	if _, err := r.Run(context.Background(), Request{Handle: "w", Caller: testCaller, ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "search_records" {
		t.Fatalf("tools = %v", got)
	}
}
