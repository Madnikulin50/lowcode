package aiworker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

// Статусы записи журнала.
const (
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
	StatusDenied  = "denied"
)

// ErrNotFound — работника с таким handle нет.
var ErrNotFound = errors.New("работник не найден")

// Record — запись журнала об одном запуске.
type Record struct {
	ID uint64
	// ParentID — запись запуска конвейера, если это шаг.
	ParentID uint64

	// Kind — "worker" (по умолчанию) или "pipeline_step".
	Kind      string
	StepNo    int
	SubjectID uint64

	UserID       uint64
	NamespaceID  uint64
	WorkerID     uint64
	Handle       string
	Name         string
	Request      string
	Status       string
	DenyCode     string
	Error        string
	Model        string
	Fallback     bool
	LLMCalls     int
	TokensIn     int
	TokensOut    int
	Tools        []string
	ConfirmNeeds bool
	Output       string
	StartedAt    time.Time
	FinishedAt   time.Time
}

// Journal сохраняет записи. Begin вызывается до выполнения и присваивает ID,
// Finish — после и дописывает итог. Ошибка Begin останавливает запуск:
// выполнение без следа в журнале недопустимо.
type Journal interface {
	Begin(ctx context.Context, rec *Record) error
	Finish(ctx context.Context, rec *Record) error
}

// Source отдаёт сохранённое определение по handle (ErrNotFound, если нет).
type Source interface {
	Get(ctx context.Context, handle string) (*Definition, error)
}

// ToolBuilder собирает инструменты под identity запуска.
type ToolBuilder func(ctx context.Context, def Definition, caller Caller) []chat.ToolDef

// AgentFunc выполняет агента. Продакшн-реализация оборачивает aiagent.New.
type AgentFunc func(ctx context.Context, cfg aiagent.AgentConfig, input string, data map[string]interface{}) *aiagent.AgentResult

// Request — один запуск работника.
type Request struct {
	Handle string
	Input  string
	Caller Caller

	// ParentID — запись журнала запуска конвейера; ставится на записи шагов.
	ParentID uint64

	// Kind и StepNo — для шагов конвейера: "pipeline_step" и номер шага.
	Kind   string
	StepNo int

	// Budget — общий бюджет, если запуск часть конвейера; nil — только лимит
	// самого работника.
	Budget *aiagent.Budget

	// ReadOnly убирает изменяющие инструменты (конвейер).
	ReadOnly bool

	// Data — дополнительный контекст для агента (namespace, пользователь).
	Data map[string]interface{}
}

// Result — итог запуска. Отказ и неизвестный работник возвращаются ошибкой, а
// выполненный запуск — результатом, даже если он завершился ошибкой.
type Result struct {
	Record Record
	Agent  *aiagent.AgentResult
}

// Runner выполняет запуски одного работника с записью в журнал.
type Runner struct {
	Source  Source
	Gate    Gate
	Journal Journal
	Tools   ToolBuilder
	Agent   AgentFunc
	Now     func() time.Time
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Run выполняет работника. Определение читается один раз на старте и дальше
// не перечитывается, поэтому сужение списка namespace во время запуска его не
// прерывает, а на следующий запуск действует.
func (r *Runner) Run(ctx context.Context, req Request) (*Result, error) {
	stored, err := r.Source.Get(ctx, NormalizeHandle(req.Handle))
	if err != nil {
		return nil, err
	}
	if stored == nil {
		return nil, ErrNotFound
	}
	def := stored.Clone()

	rec := Record{
		ParentID:    req.ParentID,
		Kind:        req.Kind,
		StepNo:      req.StepNo,
		SubjectID:   def.ID,
		UserID:      req.Caller.UserID,
		NamespaceID: req.Caller.NamespaceID,
		WorkerID:    def.ID,
		Handle:      def.Handle,
		Name:        def.DisplayName(),
		Request:     req.Input,
		Status:      StatusRunning,
		StartedAt:   r.now(),
	}

	if err := r.Gate.Authorize(ctx, def, req.Caller); err != nil {
		rec.Status = StatusDenied
		rec.DenyCode = DenyCodeOf(err)
		rec.Error = err.Error()
		rec.FinishedAt = r.now()
		// the denial itself must be traceable; if the journal is down the
		// caller still gets the denial, not a journal error
		_ = r.Journal.Begin(ctx, &rec)
		return nil, err
	}

	if err := r.Journal.Begin(ctx, &rec); err != nil {
		return nil, fmt.Errorf("журнал запусков недоступен: %w", err)
	}

	res := &Result{Record: rec}
	res.Agent = r.execute(ctx, def, req, &res.Record)
	res.Record.FinishedAt = r.now()

	if err := r.Journal.Finish(ctx, &res.Record); err != nil {
		return res, fmt.Errorf("запись итога в журнал: %w", err)
	}
	return res, nil
}

func (r *Runner) execute(ctx context.Context, def Definition, req Request, rec *Record) *aiagent.AgentResult {
	fail := func(code, msg string) *aiagent.AgentResult {
		rec.Status = StatusFailed
		rec.DenyCode = code
		rec.Error = msg
		return nil
	}

	if err := req.Budget.Check(); err != nil {
		return fail(DenyLimit, err.Error())
	}

	// compose tools take the namespace from ctx first and only then from model-
	// supplied arguments, so pinning it here keeps a prompt-injected
	// "namespaceID" argument from steering the worker into another namespace
	ctx = context.WithValue(ctx, chat.EnvNamespaceID, req.Caller.NamespaceID)

	var tools []chat.ToolDef
	if r.Tools != nil {
		tools = r.Tools(ctx, def, req.Caller)
	}
	cfg := Compile(def, CompileOptions{Tools: tools, ReadOnly: req.ReadOnly})

	res := r.Agent(ctx, cfg, req.Input, req.Data)
	if res == nil {
		return fail("", "агент не вернул результат")
	}

	rec.Model = res.Model
	rec.Fallback = IsFallback(def, res.Model)
	rec.LLMCalls = res.LLMCalls
	rec.TokensIn = res.PromptTokens
	rec.TokensOut = res.CompletionTokens
	rec.Tools = usedToolNames(res)
	rec.ConfirmNeeds = res.ConfirmNeeded
	rec.Output = res.Output
	req.Budget.Charge(res.LLMCalls, res.PromptTokens+res.CompletionTokens)

	// the budget is checked before a call and charged after it, so the token
	// limit shows up once the run is over; the spent resources stay recorded
	used := res.PromptTokens + res.CompletionTokens
	switch {
	case strings.Contains(res.Error, "max steps exceeded"):
		rec.Status, rec.DenyCode = StatusFailed, DenyLimit
		rec.Error = fmt.Sprintf("превышен лимит шагов (%d)", cfg.MaxSteps)
	case def.MaxTokens > 0 && used > def.MaxTokens:
		rec.Status, rec.DenyCode = StatusFailed, DenyLimit
		rec.Error = fmt.Sprintf("превышен лимит токенов: потрачено %d из %d", used, def.MaxTokens)
	case res.Error != "" || !res.Success && !res.ConfirmNeeded:
		rec.Status = StatusFailed
		rec.Error = firstNonEmpty(res.Error, "запуск не завершён")
	default:
		rec.Status = StatusDone
	}
	return res
}

func usedToolNames(res *aiagent.AgentResult) []string {
	seen := map[string]bool{}
	var out []string
	for _, st := range res.Steps {
		for _, t := range st.Tools {
			if !seen[t.Name] {
				seen[t.Name] = true
				out = append(out, t.Name)
			}
		}
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
