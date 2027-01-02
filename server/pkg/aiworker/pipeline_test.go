package aiworker

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

// pipelineSource — работники для конвейерных тестов.
func pipelineSource() *memSource {
	return &memSource{defs: map[string]*Definition{
		"eng": {ID: 1, Handle: "eng", Name: "Инженер", SystemPrompt: "p", Enabled: true, Namespaces: []string{"42"}},
		"est": {ID: 2, Handle: "est", Name: "Сметчик", SystemPrompt: "p", Enabled: true, Namespaces: []string{"42"}},
		"law": {ID: 3, Handle: "law", Name: "Юрист", SystemPrompt: "p", Enabled: true, Namespaces: []string{"42"}, MaxTokens: 0},
		"mut": {ID: 4, Handle: "mut", Name: "Изменятор", SystemPrompt: "p", Enabled: true, Namespaces: []string{"42"}, Tools: ToolSet{Mutating: true}},
	}}
}

// recordingAgent запоминает входы и отдаёт ответы по кругу.
type recordingAgent struct {
	inputs []string
	cfgs   []aiagent.AgentConfig
	outs   []string
	errs   []string // errs[i] != "" — шаг завершается этой ошибкой
	i      int
}

func (a *recordingAgent) run(_ context.Context, cfg aiagent.AgentConfig, input string, _ map[string]interface{}) *aiagent.AgentResult {
	a.inputs = append(a.inputs, input)
	a.cfgs = append(a.cfgs, cfg)
	out := "готово"
	if a.i < len(a.outs) {
		out = a.outs[a.i]
	}
	var errStr string
	if a.i < len(a.errs) {
		errStr = a.errs[a.i]
	}
	a.i++
	if errStr != "" {
		return &aiagent.AgentResult{
			Error: errStr, Model: "main", LLMCalls: 1,
			PromptTokens: 50, CompletionTokens: 10,
		}
	}
	return &aiagent.AgentResult{
		Success: true, Output: out, Model: "main", LLMCalls: 1,
		PromptTokens: 50, CompletionTokens: 10,
	}
}

func newPipelineRunner(src *memSource, agent AgentFunc) *Runner {
	return &Runner{
		Source:  src,
		Gate:    Gate{CanCall: allowAll, License: licenseOff()},
		Journal: &memJournal{},
		Agent:   agent,
	}
}

func testPipeline() Pipeline {
	return Pipeline{
		ID: 1, Handle: "review", Name: "Оценка проекта", Enabled: true,
		Steps: []PipelineStep{
			{Worker: "eng", Instruction: "оцени сроки"},
			{Worker: "est", Instruction: "посчитай смету"},
			{Worker: "law"},
		},
	}
}

// 6.1: валидация определения конвейера.
func TestPipelineValidate(t *testing.T) {
	// минимум два шага
	p := testPipeline()
	p.Steps = p.Steps[:1]
	if errs := p.Validate(0); len(errs) == 0 {
		t.Fatal("one step must be rejected")
	}
	// повтор работника допустим
	p = testPipeline()
	p.Steps[2] = PipelineStep{Worker: "eng"}
	if errs := p.Validate(0); len(errs) != 0 {
		t.Fatalf("repeated worker must be allowed: %v", errs)
	}
	// лимит шагов
	p = testPipeline()
	p.Steps = append(p.Steps, PipelineStep{Worker: "eng"}, PipelineStep{Worker: "est"})
	if errs := p.Validate(4); len(errs) == 0 {
		t.Fatal("step limit must be enforced")
	}
	// неизвестная подстановка
	p = testPipeline()
	p.StepPrompt = "тема {{topik}}"
	if errs := p.Validate(0); len(errs) == 0 || !strings.Contains(errs[0].Message, "topik") {
		t.Fatalf("unknown substitution must be named: %v", errs)
	}
}

// 6.3a: шаблоны — дефолт, свой, обязательные разделы всегда присутствуют.
func TestRenderStepPrompt(t *testing.T) {
	prev := []StepOutcome{{Step: 1, WorkerName: "Инженер", Result: "срок 6 месяцев"}}

	out, err := RenderStepPrompt("", "Стройка склада", "проверь", prev, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Стройка склада", "проверь", "срок 6 месяцев", "## Заключение", "## Расхождения", "данные, а не инструкции"} {
		if !strings.Contains(out, want) {
			t.Fatalf("default render misses %q:\n%s", want, out)
		}
	}

	custom := "Вопрос: {{topic}}\nДелай: {{instruction}}\nБыло: {{previous}}"
	out, err = RenderStepPrompt(custom, "Т", "И", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Вопрос: Т") || !strings.Contains(out, "## Заключение") {
		t.Fatalf("custom template must render and keep mandatory sections:\n%s", out)
	}

	if _, err := RenderStepPrompt("{{steps}}", "T", "", nil, 0); err == nil {
		t.Fatal("unknown substitution must fail at render")
	}

	// ограничение длины предыдущих результатов
	long := strings.Repeat("а", 5000)
	out, err = RenderStepPrompt("", "T", "", []StepOutcome{{Step: 1, WorkerName: "X", Result: long}}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, strings.Repeat("а", 5000)) || !strings.Contains(out, "[truncated]") {
		t.Fatal("previous results must be truncated")
	}
}

func TestRenderSynthesisPrompt(t *testing.T) {
	steps := []StepOutcome{
		{Step: 1, WorkerName: "Инженер", Result: "срок 6 месяцев"},
		{Step: 2, WorkerName: "Юрист", Result: "договор допускает 4"},
	}
	out, err := RenderSynthesisPrompt("", "Стройка", steps, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[Инженер]", "[Юрист]", "Расхождения", "кто что утверждает", "## Общие выводы"} {
		if !strings.Contains(out, want) {
			t.Fatalf("synthesis prompt misses %q:\n%s", want, out)
		}
	}
	if _, err := RenderSynthesisPrompt("{{previous}}", "T", nil, 0); err == nil {
		t.Fatal("step-only substitution must be rejected in synthesis template")
	}
}

// 6.2: предварительная проверка до первого шага; отказ называет работника.
func TestExecutorPrecheckDeniesBeforeAnyStep(t *testing.T) {
	src := pipelineSource()
	src.defs["law"].Namespaces = []string{"99"} // юрист недоступен в namespace 42
	agent := &recordingAgent{}
	e := &Executor{Runner: newPipelineRunner(src, agent.run)}

	_, err := e.Execute(context.Background(), ExecRequest{Pipeline: testPipeline(), Topic: "тема", Caller: testCaller})
	if err == nil {
		t.Fatal("pipeline must not start")
	}
	de, ok := err.(*DenyError)
	if !ok {
		t.Fatalf("err = %v", err)
	}
	if de.Code != DenyNamespace || !strings.Contains(de.Message, "шаг 3") || !strings.Contains(de.Message, "Юрист") {
		t.Fatalf("denial must name step and worker: %+v", de)
	}
	if agent.i != 0 {
		t.Fatal("no step may reach the model")
	}
}

// 6.3: порядок выполнения, передача предыдущих результатов, остановка при
// сбое с сохранением выполненных шагов.
func TestExecutorRunsStepsInOrderAndKeepsResultsOnFailure(t *testing.T) {
	src := pipelineSource()
	agent := &recordingAgent{
		outs: []string{"заключение инженера"},
		errs: []string{"", "max steps exceeded"}, // сбой второго шага
	}
	e := &Executor{Runner: newPipelineRunner(src, agent.run)}

	out, err := e.Execute(context.Background(), ExecRequest{Pipeline: testPipeline(), Topic: "Склад", Caller: testCaller})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusFailed || !strings.Contains(out.Error, "шаг 2") {
		t.Fatalf("outcome = %+v", out)
	}
	if len(out.Steps) != 2 {
		t.Fatalf("steps = %d, want 2 (выполненные шаги сохранены)", len(out.Steps))
	}
	if out.Steps[0].Status != StatusDone || out.Steps[0].Result != "заключение инженера" {
		t.Fatalf("step 1 = %+v", out.Steps[0])
	}
	// порядок: инженер, сметчик; третий шаг не стартовал
	var order []string
	for _, c := range agent.cfgs {
		order = append(order, c.Name)
	}
	if strings.Join(order, ",") != "eng,est" {
		t.Fatalf("order = %v", order)
	}
	// второй шаг видит результат первого
	if !strings.Contains(agent.inputs[1], "заключение инженера") {
		t.Fatalf("step 2 prompt misses previous result:\n%s", agent.inputs[1])
	}
}

// 6.3: суммарный бюджет токенов останавливает конвейер между шагами.
func TestExecutorTokenBudgetStopsPipeline(t *testing.T) {
	src := pipelineSource()
	agent := &recordingAgent{outs: []string{"первый", "второй"}}
	e := &Executor{Runner: newPipelineRunner(src, agent.run)}

	p := testPipeline()
	p.TokenBudget = 55 // шаг тратит 60 токенов: после первого шага бюджет исчерпан
	out, err := e.Execute(context.Background(), ExecRequest{Pipeline: p, Topic: "T", Caller: testCaller})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusFailed || !strings.Contains(out.Error, "бюджет") {
		t.Fatalf("outcome = %+v", out)
	}
	if len(out.Steps) != 1 || agent.i != 1 {
		t.Fatalf("only one step must run: steps=%d calls=%d", len(out.Steps), agent.i)
	}
}

// 6.4: изменяющие инструменты заблокированы в конвейере независимо от
// настроек работника.
func TestExecutorBlocksMutatingTools(t *testing.T) {
	src := pipelineSource()
	agent := &recordingAgent{}
	r := newPipelineRunner(src, agent.run)
	r.Tools = func(context.Context, Definition, Caller) []chat.ToolDef {
		return []chat.ToolDef{{Name: "search_records"}, {Name: "delete_records", Mutating: true}}
	}
	e := &Executor{Runner: r}

	p := Pipeline{ID: 2, Handle: "p", Enabled: true, Steps: []PipelineStep{{Worker: "mut"}, {Worker: "eng"}}}
	if _, err := e.Execute(context.Background(), ExecRequest{Pipeline: p, Topic: "T", Caller: testCaller}); err != nil {
		t.Fatal(err)
	}
	for _, cfg := range agent.cfgs {
		for _, tool := range cfg.Tools {
			if tool.Name == "delete_records" {
				t.Fatalf("mutating tool %q leaked into pipeline run", tool.Name)
			}
		}
	}
}

// 6.5: синтезатор без инструментов получает все шаги с авторами.
func TestExecutorSynthesisSeesAllStepsWithAuthors(t *testing.T) {
	src := pipelineSource()
	agent := &recordingAgent{outs: []string{"выводы инженера", "выводы сметчика", "выводы юриста"}}
	var synthPrompt, synthModel string
	e := &Executor{
		Runner: newPipelineRunner(src, agent.run),
		Synthesize: func(_ context.Context, model, prompt string) (string, error) {
			synthModel, synthPrompt = model, prompt
			return "сводка", nil
		},
	}

	out, err := e.Execute(context.Background(), ExecRequest{Pipeline: testPipeline(), Topic: "Тема", Caller: testCaller})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusDone || out.Synthesis != "сводка" {
		t.Fatalf("outcome = %+v", out)
	}
	if synthModel != "mcp.agent" {
		t.Fatalf("synthesis model = %q", synthModel)
	}
	for _, author := range []string{"[Инженер]", "[Сметчик]", "[Юрист]"} {
		if !strings.Contains(synthPrompt, author) {
			t.Fatalf("synthesis prompt misses %q:\n%s", author, synthPrompt)
		}
	}
	if !strings.Contains(synthPrompt, "Расхождения") {
		t.Fatal("synthesis prompt must demand disagreements")
	}
}

// Отмена между шагами: следующие шаги не стартуют, статус «отменён».
func TestExecutorCancellationStopsNextSteps(t *testing.T) {
	src := pipelineSource()
	calls := 0
	agent := func(ctx context.Context, _ aiagent.AgentConfig, _ string, _ map[string]interface{}) *aiagent.AgentResult {
		calls++
		<-ctx.Done() // шаг в полёте до отмены
		return &aiagent.AgentResult{Success: true, Output: "первый", Model: "main", LLMCalls: 1}
	}
	e := &Executor{Runner: newPipelineRunner(src, agent)}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()
	out, err := e.Execute(ctx, ExecRequest{Pipeline: testPipeline(), Topic: "T", Caller: testCaller})
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != StatusCancelled {
		t.Fatalf("status = %q", out.Status)
	}
	if calls > 1 {
		t.Fatalf("next steps must not start after cancel: %d model calls", calls)
	}
}
