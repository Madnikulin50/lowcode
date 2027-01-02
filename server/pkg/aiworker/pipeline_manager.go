package aiworker

import (
	"context"
	"sync"
	"time"
)

// PipelineRun — запись журнала об одном запуске конвейера. Шаги журналируются
// отдельными записями работников с ParentID равным ID запуска.
type PipelineRun struct {
	ID             uint64
	PipelineID     uint64
	PipelineHandle string
	PipelineName   string
	UserID         uint64
	NamespaceID    uint64
	Topic          string
	Status         string
	Error          string
	Synthesis      string
	TokensTotal    int
	StartedAt      time.Time
	FinishedAt     time.Time
}

// PipelineJournal — хранилище записей запусков конвейеров. Реализация — SQL
// (system_ai_worker_runs, kind=pipeline); aiworker про SQL не знает.
type PipelineJournal interface {
	Begin(ctx context.Context, r *PipelineRun) error
	Finish(ctx context.Context, r *PipelineRun) error
	// MarkInterrupted переводит незавершённые запуски (running/queued) в
	// failed с причиной «прервано»: процесс умер вместе с сервером, гортин
	// для их продолжения нет. Вызывается после рестарта; возвращает число
	// помеченных записей.
	MarkInterrupted(ctx context.Context) (int, error)
}

// Manager — асинхронный исполнитель конвейеров: запуск в горутине, семафор
// одновременных запусков, отмена по запросу, восстановление после рестарта.
type Manager struct {
	Executor *Executor
	Journal  PipelineJournal

	// MaxConcurrent — семафор одновременных запусков; <= 0 — 1.
	MaxConcurrent int

	// Now — для тестов; nil — time.Now.
	Now func() time.Time

	sem chan struct{}

	mu      sync.Mutex
	running map[uint64]context.CancelFunc
}

func (m *Manager) maxConcurrent() int {
	if m.MaxConcurrent <= 0 {
		return 1
	}
	return m.MaxConcurrent
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Manager) semaphore() chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sem == nil {
		m.sem = make(chan struct{}, m.maxConcurrent())
		m.running = map[uint64]context.CancelFunc{}
	}
	return m.sem
}

// Running — число выполняющихся запусков.
func (m *Manager) Running() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.running)
}

// Start проверяет доступ по всем работникам до старта, берёт слот семафора,
// создаёт запись журнала и запускает конвейер в горутине. Возвращает ID
// записи; клиент опрашивает статус запуска.
func (m *Manager) Start(ctx context.Context, p Pipeline, topic string, caller Caller) (uint64, error) {
	if err := m.Executor.Precheck(ctx, p, caller); err != nil {
		return 0, err
	}
	if m.Journal == nil {
		return 0, ErrNotFound
	}

	sem := m.semaphore()
	select {
	case sem <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}

	run := &PipelineRun{
		PipelineID:     p.ID,
		PipelineHandle: p.Handle,
		PipelineName:   p.Name,
		UserID:         caller.UserID,
		NamespaceID:    caller.NamespaceID,
		Topic:          topic,
		Status:         StatusRunning,
		StartedAt:      m.now(),
	}
	if err := m.Journal.Begin(ctx, run); err != nil {
		<-sem
		return 0, err
	}

	runCtx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	m.running[run.ID] = cancel
	m.mu.Unlock()

	go m.run(runCtx, sem, p, topic, caller, run)
	return run.ID, nil
}

func (m *Manager) run(ctx context.Context, sem chan struct{}, p Pipeline, topic string, caller Caller, run *PipelineRun) {
	defer func() {
		<-sem
		m.mu.Lock()
		delete(m.running, run.ID)
		m.mu.Unlock()
	}()

	out, err := m.Executor.Execute(ctx, ExecRequest{
		Pipeline:    p,
		Topic:       topic,
		Caller:      caller,
		ParentRunID: run.ID,
	})
	run.FinishedAt = m.now()
	if err != nil {
		run.Status = StatusFailed
		run.Error = err.Error()
	} else {
		run.Status = out.Status
		run.Error = out.Error
		run.Synthesis = out.Synthesis
		run.TokensTotal = out.TokensTotal
	}
	// ошибка Finish не обращает запуск: запись уже в журнале, итог виден по
	// статусу записи
	_ = m.Journal.Finish(context.Background(), run)
}

// Cancel отменяет выполняющийся запуск: текущий шаг обрывается по контексту,
// следующие шаги и синтезатор не стартуют, запись переводится в статус
// «отменён». Возвращает false, если запуск не выполняется или уже отменён.
func (m *Manager) Cancel(runID uint64) bool {
	m.mu.Lock()
	cancel, ok := m.running[runID]
	if ok {
		delete(m.running, runID)
	}
	m.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

// Recover помечает незавершённые запуски прерванными после рестарта сервера.
func (m *Manager) Recover(ctx context.Context) (int, error) {
	if m.Journal == nil {
		return 0, nil
	}
	return m.Journal.MarkInterrupted(ctx)
}
