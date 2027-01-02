package aiworker

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
)

// memPipelineJournal — журнал запусков конвейеров в памяти.
type memPipelineJournal struct {
	mu     sync.Mutex
	nextID uint64
	runs   map[uint64]*PipelineRun
}

func newMemPipelineJournal() *memPipelineJournal {
	return &memPipelineJournal{runs: map[uint64]*PipelineRun{}}
}

func (j *memPipelineJournal) Begin(_ context.Context, r *PipelineRun) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.nextID++
	r.ID = j.nextID
	cp := *r
	j.runs[r.ID] = &cp
	return nil
}

func (j *memPipelineJournal) Finish(_ context.Context, r *PipelineRun) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	cp := *r
	j.runs[r.ID] = &cp
	return nil
}

func (j *memPipelineJournal) MarkInterrupted(_ context.Context) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for id, r := range j.runs {
		if r.Status == StatusRunning {
			r.Status = StatusFailed
			r.Error = "прервано: сервер перезапущен"
			n++
			j.runs[id] = r
		}
	}
	return n, nil
}

func (j *memPipelineJournal) get(id uint64) *PipelineRun {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.runs[id]
}

// blockingAgent — агент, который держит шаг, пока тест не отпустит; фиксирует
// число одновременных вызовов.
type blockingAgent struct {
	mu       sync.Mutex
	inFlight int
	maxSeen  int
	release  chan struct{}
}

func (a *blockingAgent) run(_ context.Context, _ aiagent.AgentConfig, _ string, _ map[string]interface{}) *aiagent.AgentResult {
	a.mu.Lock()
	a.inFlight++
	if a.inFlight > a.maxSeen {
		a.maxSeen = a.inFlight
	}
	a.mu.Unlock()

	<-a.release

	a.mu.Lock()
	a.inFlight--
	a.mu.Unlock()
	return &aiagent.AgentResult{Success: true, Output: "готово", Model: "main", LLMCalls: 1}
}

func newBlockingManager(block *blockingAgent, maxConcurrent int) *Manager {
	r := &Runner{
		Source:  pipelineSource(),
		Gate:    Gate{CanCall: allowAll, License: licenseOff()},
		Journal: &memJournal{},
		Agent:   block.run,
	}
	return &Manager{
		Executor:      &Executor{Runner: r, Synthesize: func(context.Context, string, string) (string, error) { return "сводка", nil }},
		Journal:       newMemPipelineJournal(),
		MaxConcurrent: maxConcurrent,
	}
}

// 6.6: семафор ограничивает число одновременных конвейеров.
func TestManagerSemaphoreLimitsConcurrency(t *testing.T) {
	block := &blockingAgent{release: make(chan struct{})}
	m := newBlockingManager(block, 1)

	ctx := context.Background()
	id1, err := m.Start(ctx, testPipeline(), "тема 1", testCaller)
	if err != nil {
		t.Fatal(err)
	}
	if m.Running() != 1 {
		t.Fatalf("running = %d", m.Running())
	}

	// второй запуск ждёт слот: запускаем в горутине и убеждаемся, что он
	// заблокирован, пока первый держит семафор
	started2 := make(chan uint64, 1)
	go func() {
		id, err := m.Start(ctx, testPipeline(), "тема 2", testCaller)
		if err == nil {
			started2 <- id
		}
	}()

	select {
	case <-started2:
		t.Fatal("second pipeline must wait for a free slot")
	case <-time.After(100 * time.Millisecond):
	}

	// отпускаем первый конвейер — слот занимает второй
	close(block.release)
	select {
	case id2 := <-started2:
		if id2 == id1 {
			t.Fatal("second run must get its own record")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("second pipeline did not start after the slot freed")
	}

	// дожидаемся завершения обоих
	deadline := time.Now().Add(3 * time.Second)
	for m.Running() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if m.Running() != 0 {
		t.Fatalf("running = %d", m.Running())
	}
}

// 6.6: восстановление после рестарта помечает незавершённые запуски.
func TestManagerRecoverMarksInterrupted(t *testing.T) {
	block := &blockingAgent{release: make(chan struct{})}
	m := newBlockingManager(block, 2)

	ctx := context.Background()
	if _, err := m.Start(ctx, testPipeline(), "тема", testCaller); err != nil {
		t.Fatal(err)
	}

	// имитация рестарта: менеджер ещё «в полёте», записи — в журнале
	n, err := m.Recover(ctx)
	if err != nil || n != 1 {
		t.Fatalf("recover marked %d (%v)", n, err)
	}

	close(block.release)
	deadline := time.Now().Add(3 * time.Second)
	for m.Running() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

// Отмена запуска: текущий шаг обрывается, статус «отменён», синтезатор не
// вызывается.
func TestManagerCancel(t *testing.T) {
	block := &blockingAgent{release: make(chan struct{})}
	synthCalled := false
	r := &Runner{
		Source:  pipelineSource(),
		Gate:    Gate{CanCall: allowAll, License: licenseOff()},
		Journal: &memJournal{},
		Agent:   block.run,
	}
	j := newMemPipelineJournal()
	m := &Manager{
		Executor: &Executor{
			Runner: r,
			Synthesize: func(context.Context, string, string) (string, error) {
				synthCalled = true
				return "x", nil
			},
		},
		Journal:       j,
		MaxConcurrent: 1,
	}

	id, err := m.Start(context.Background(), testPipeline(), "тема", testCaller)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // шаг в полёте
	if !m.Cancel(id) {
		t.Fatal("cancel must find the running pipeline")
	}
	if m.Cancel(id) {
		t.Fatal("double cancel must report false")
	}
	close(block.release)

	// ждём финального статуса записи: Cancel снимает запуск из карты сразу,
	// а запись журнала дописывается горутиной запуска
	deadline := time.Now().Add(3 * time.Second)
	run := j.get(id)
	for run.Status == StatusRunning && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		run = j.get(id)
	}
	if run.Status != StatusCancelled {
		t.Fatalf("status = %q", run.Status)
	}
	if synthCalled {
		t.Fatal("synthesizer must not run after cancel")
	}
}
