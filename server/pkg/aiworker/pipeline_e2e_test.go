package aiworker

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
)

// Сквозной сценарий конвейера (add-ai-workers, задача 9.2) с поддельной
// моделью: три шага, сбой на втором, сводка с расхождением; журнал фиксирует
// запуск и шаги.

func pipelineE2ESource() *memSource {
	return &memSource{defs: map[string]*Definition{
		"eng": {ID: 1, Handle: "eng", Name: "Инженер", SystemPrompt: "p", Enabled: true, Namespaces: []string{"42"}},
		"est": {ID: 2, Handle: "est", Name: "Сметчик", SystemPrompt: "p", Enabled: true, Namespaces: []string{"42"}},
		"law": {ID: 3, Handle: "law", Name: "Юрист", SystemPrompt: "p", Enabled: true, Namespaces: []string{"42"}},
	}}
}

func TestEndToEndPipelineFailureKeepsStepsAndJournal(t *testing.T) {
	ctx := context.Background()
	src := pipelineE2ESource()

	var stepPrompts []string
	agent := &recordingAgent{
		outs: []string{"срок строительства 6 месяцев"},
		errs: []string{"", "превышен лимит токенов"},
	}
	runner := &Runner{
		Source:  src,
		Gate:    Gate{CanCall: allowAll, License: licenseOff()},
		Journal: &memJournal{},
		Agent: func(c context.Context, cfg aiagent.AgentConfig, input string, d map[string]interface{}) *aiagent.AgentResult {
			stepPrompts = append(stepPrompts, input)
			return agent.run(c, cfg, input, d)
		},
	}

	journal := newMemPipelineJournal()
	var synthPrompt string
	m := &Manager{
		Executor: &Executor{
			Runner: runner,
			Synthesize: func(_ context.Context, _ string, prompt string) (string, error) {
				synthPrompt = prompt
				return "сводка", nil
			},
		},
		Journal:       journal,
		MaxConcurrent: 1,
	}

	p := Pipeline{
		ID: 7, Handle: "review", Name: "Оценка проекта", Enabled: true,
		Steps: []PipelineStep{
			{Worker: "eng", Instruction: "оцени сроки"},
			{Worker: "est", Instruction: "посчитай смету"},
			{Worker: "law", Instruction: "проверь договор"},
		},
	}

	runID, err := m.Start(ctx, p, "Строительство склада", testCaller)
	if err != nil {
		t.Fatal(err)
	}
	waitJournalTerminal(t, journal, runID)

	run := journal.get(runID)
	if run.Status != StatusFailed {
		t.Fatalf("run = %+v", run)
	}
	if !strings.Contains(run.Error, "шаг 2") {
		t.Fatalf("error must name the failed step: %q", run.Error)
	}
	// сводка не собиралась: конвейер упал до синтезатора
	if run.Synthesis != "" || synthPrompt != "" {
		t.Fatalf("synthesizer must not run after a step failure")
	}
	// первый шаг видел только тему; шагов больше двух нет
	if len(stepPrompts) != 2 {
		t.Fatalf("model calls = %d", len(stepPrompts))
	}
	if strings.Contains(stepPrompts[0], "[шаг 1,") {
		t.Fatal("first step must not see previous results")
	}
	if !strings.Contains(stepPrompts[1], "срок строительства 6 месяцев") {
		t.Fatal("second step must see the first result")
	}
}

func TestEndToEndPipelineSuccessWithDiscrepancySummary(t *testing.T) {
	ctx := context.Background()
	src := pipelineE2ESource()

	agent := &recordingAgent{outs: []string{
		"заключение инженера: срок 6 месяцев",
		"заключение сметчика: бюджет 40 млн, согласен со сроком",
		"заключение юриста: договор допускает 4 месяца — расхождение со сроком инженера",
	}}
	runner := &Runner{
		Source:  src,
		Gate:    Gate{CanCall: allowAll, License: licenseOff()},
		Journal: &memJournal{},
		Agent:   agent.run,
	}

	journal := newMemPipelineJournal()
	var synthPrompt, synthModel string
	m := &Manager{
		Executor: &Executor{
			Runner: runner,
			Synthesize: func(_ context.Context, model, prompt string) (string, error) {
				synthModel, synthPrompt = model, prompt
				return "Общие выводы: …\nРасхождения: инженер — 6 месяцев, юрист — 4 месяца\nОткрытые вопросы: …", nil
			},
		},
		Journal:       journal,
		MaxConcurrent: 1,
	}

	p := Pipeline{
		ID: 8, Handle: "review", Name: "Оценка проекта", Enabled: true,
		Steps: []PipelineStep{
			{Worker: "eng"}, {Worker: "est"}, {Worker: "law"},
		},
	}

	runID, err := m.Start(ctx, p, "Склад 2000 м²", testCaller)
	if err != nil {
		t.Fatal(err)
	}
	waitJournalTerminal(t, journal, runID)

	run := journal.get(runID)
	if run.Status != StatusDone || run.Synthesis == "" {
		t.Fatalf("run = %+v", run)
	}
	if synthModel != "mcp.agent" {
		t.Fatalf("synthesis model = %q", synthModel)
	}
	// в запросе синтезатора все шаги с авторами и расхождение
	for _, author := range []string{"[Инженер]", "[Сметчик]", "[Юрист]"} {
		if !strings.Contains(synthPrompt, author) {
			t.Fatalf("synthesis prompt misses %q:\n%s", author, synthPrompt)
		}
	}
	if !strings.Contains(synthPrompt, "Расхождения") {
		t.Fatal("synthesis prompt must demand disagreements")
	}
}

func waitJournalTerminal(t *testing.T, j *memPipelineJournal, id uint64) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		run := j.get(id)
		if run != nil && run.Status != StatusRunning {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %d did not finish", id)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
