package service

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/aiworker"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
	"github.com/madnikulin50/lowcode/server/pkg/rag"
	"github.com/madnikulin50/lowcode/server/store"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
	systemTypes "github.com/madnikulin50/lowcode/server/system/types"
	"go.uber.org/zap"
)

// aiWorkerContentDir — каталог исходников документов библиотек работников.
const aiWorkerContentDir = "data/aiworker-docs"

// defaultConcurrentPipelines — семафор одновременных конвейеров по умолчанию.
const defaultConcurrentPipelines = 2

func timeSeconds(v int) time.Duration {
	if v <= 0 {
		return 0
	}
	return time.Duration(v) * time.Second
}

func timeHourTicker() *time.Ticker {
	return time.NewTicker(time.Hour)
}

// ollamaReachable — быстрая проверка доступности Ollama (GET /api/tags).
func ollamaReachable(ctx context.Context, baseURL string) bool {
	if baseURL == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/tags", nil)
	if err != nil {
		return false
	}
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode < 500
}

// InitAiWorkerRuntime собирает рантайм ИИ-работников: раннер (запуски
// работников), менеджер (асинхронные конвейеры) и индексер (библиотеки
// документов). Живёт в compose, потому что ToolBuilder замыкается на
// compose-инструменты и rag.Store; системный слой хранит глобалы.
func InitAiWorkerRuntime(ctx context.Context, log *zap.Logger, ragStore *rag.Store) {
	if ragStore == nil || systemService.DefaultStore == nil {
		return
	}

	runner := &aiworker.Runner{
		Source:  systemService.DefaultAiWorkers,
		Gate:    aiWorkerGate(),
		Journal: systemService.DefaultAiWorkerRuns.Journal(),
		Tools:   aiWorkerToolBuilder(ragStore),
		Agent:   aiWorkerAgent(log),
	}
	systemService.DefaultAiWorkerRunner = runner

	systemService.DefaultAiWorkerManager = &aiworker.Manager{
		Executor: &aiworker.Executor{
			Runner:     runner,
			Synthesize: aiWorkerSynthesize(log),
		},
		Journal:       systemService.DefaultAiWorkerRuns.PipelineJournal(),
		MaxConcurrent: effectiveConcurrentPipelines(),
	}
	if n, err := systemService.DefaultAiWorkerManager.Recover(ctx); err == nil && n > 0 && log != nil {
		log.Info("ai-worker pipelines interrupted by restart marked failed", zap.Int("runs", n))
	}

	systemService.DefaultAiWorkerIndexer = &aiworker.Indexer{
		Meta:    systemService.AiWorkerDocMetaStore(systemService.DefaultStore),
		Content: &aiworker.DirContentStore{Dir: aiWorkerContentDir},
		NewIndex: func(workerID uint64) aiworker.KnowledgeIndex {
			return aiworker.NewRAGKnowledgeIndex(ragStore, workerID)
		},
		Embedder: func(ctx context.Context) (aiworker.KnowledgeEmbedder, error) {
			return effectiveKnowledgeEmbedder(ctx)
		},
	}

	// фоновая сверка индексов и свип штампов модели — раз в час
	startAiWorkerIndexMaintenance(ctx, log, ragStore)
}

func effectiveConcurrentPipelines() int {
	if n := systemService.CurrentSettings.AI.MaxConcurrentPipelines; n > 0 {
		return n
	}
	return defaultConcurrentPipelines
}

// aiWorkerToolBuilder собирает инструменты работника под identity запуска:
// данные namespace оборачиваются допуском по списку модулей, агенты платформы
// идут из каталога с лицензионной проверкой, интернет-поиск — по глобальному
// выключателю и флагу работника, библиотека документов — по флагу.
func aiWorkerToolBuilder(ragStore *rag.Store) aiworker.ToolBuilder {
	return func(ctx context.Context, def aiworker.Definition, caller aiworker.Caller) []chat.ToolDef {
		var out []chat.ToolDef

		if len(def.Tools.Modules) > 0 {
			out = append(out, aiworker.RestrictToModules(
				[]chat.ToolDef{chatRecordSearchToolDef()},
				def.Tools.Modules, caller.NamespaceID)...)
		}

		if len(def.Tools.Agents) > 0 {
			out = append(out, aiworker.AgentTools(aiagent.DefaultCatalog(), license.Default(), def.Tools.Agents, caller)...)
		}

		if def.Tools.WebSearch {
			cfg := aiworker.WebSearchConfig{
				Enabled:    systemService.CurrentSettings.AI.WebSearch.Enabled,
				URL:        systemService.CurrentSettings.AI.WebSearch.URL,
				Token:      systemService.CurrentSettings.AI.WebSearch.Token,
				Timeout:    timeSeconds(systemService.CurrentSettings.AI.WebSearch.Timeout),
				MaxResults: systemService.CurrentSettings.AI.WebSearch.MaxResults,
			}
			out = append(out, aiworker.WebSearchTools(cfg, &aiworker.SearXNGProvider{
				BaseURL: cfg.URL,
				Token:   cfg.Token,
			}, true)...)
		}

		if def.Tools.Documents {
			out = append(out, aiworker.SearchDocumentsTool(
				aiworker.NewRAGKnowledgeIndex(ragStore, def.ID),
				systemService.AiWorkerDocMetaStore(systemService.DefaultStore),
				effectiveKnowledgeEmbedderQuiet(),
				EffectiveEmbedModel(),
				0,
			))
		}

		return out
	}
}

// aiWorkerAgent — продакшн-исполнитель: компиляция работника уже собрала
// AgentConfig, осталось выполнить её штатным рантаймом агентов.
func aiWorkerAgent(log *zap.Logger) aiworker.AgentFunc {
	return func(ctx context.Context, cfg aiagent.AgentConfig, input string, data map[string]interface{}) *aiagent.AgentResult {
		client, err := chat.NewClient(cfg.Model)
		if err != nil {
			return &aiagent.AgentResult{Error: fmt.Sprintf("модель недоступна: %v", err)}
		}
		msgs := []*schema.Message{
			schema.SystemMessage(cfg.SystemPrompt),
			schema.UserMessage(input),
		}
		return aiagent.Run(ctx, aiagent.Options{
			Client:       client,
			Messages:     msgs,
			Tools:        cfg.Tools,
			MaxSteps:     cfg.MaxSteps,
			NeedsConfirm: aiagent.NeedsConfirmFromToolDefs(cfg.Tools),
			SkipWarm:     true,
		})
	}
}

// aiWorkerSynthesize — сводное заключение конвейера: прямой вызов модели без
// инструментов на модели роли (по умолчанию mcp.agent).
func aiWorkerSynthesize(log *zap.Logger) aiworker.SynthesisFunc {
	return func(ctx context.Context, model, prompt string) (string, error) {
		resolved := aiagent.ResolveSpecModel(model)
		client, err := chat.NewClient(resolved)
		if err != nil {
			return "", err
		}
		out := aiagent.Run(ctx, aiagent.Options{
			Client: client,
			Messages: []*schema.Message{
				schema.SystemMessage("Ты формируешь сводное заключение по заключениям экспертов."),
				schema.UserMessage(prompt),
			},
			SkipWarm: true,
		})
		if out.Error != "" {
			return "", fmt.Errorf("%s", out.Error)
		}
		return out.Output, nil
	}
}

// effectiveKnowledgeEmbedder — эмбеддер библиотек документов с проверкой
// доступности: загрузка документа отклоняется, если модель не отвечает.
func effectiveKnowledgeEmbedder(ctx context.Context) (aiworker.KnowledgeEmbedder, error) {
	emb := EffectiveRAGEmbedder(llmpool.Default)
	if _, direct := emb.(*rag.Embedder); direct {
		// прежний резервный путь: проверяем доступность Ollama, иначе
		// загрузку отклоняем со сценарием «модель эмбеддингов недоступна»
		if !ollamaReachable(ctx, chat.EffectiveOllamaURL()) {
			return nil, fmt.Errorf("модель эмбеддингов не отвечает")
		}
	}
	return stampedEmbedder{TextEmbedder: emb, model: EffectiveEmbedModel()}, nil
}

func effectiveKnowledgeEmbedderQuiet() aiworker.TextEmbedder {
	emb, err := effectiveKnowledgeEmbedder(context.Background())
	if err != nil {
		return nil
	}
	return emb
}

// stampedEmbedder добавляет штамп модели rag.TextEmbedder для метаданных
// документов (aiworker.KnowledgeEmbedder).
type stampedEmbedder struct {
	aiworker.TextEmbedder
	model string
}

func (e stampedEmbedder) Model() string { return e.model }

// startAiWorkerIndexMaintenance — фоновая сверка осиротевших разделов и
// свип штампов модели эмбеддингов.
func startAiWorkerIndexMaintenance(ctx context.Context, log *zap.Logger, ragStore *rag.Store) {
	go func() {
		ticker := timeHourTicker()
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			ix := systemService.DefaultAiWorkerIndexer
			if ix == nil {
				continue
			}
			workers, _, err := store.SearchAiWorkers(ctx, systemService.DefaultStore, systemTypes.AiWorkerFilter{Deleted: filter.StateExcluded})
			if err != nil {
				continue
			}
			ids := make([]uint64, 0, len(workers))
			for _, w := range workers {
				ids = append(ids, w.ID)
			}
			if _, err := ix.SweepModelChange(ctx, ids, EffectiveEmbedModel()); err != nil && log != nil {
				log.Warn("ai-worker embed-model sweep failed", zap.Error(err))
			}
			if err := ix.Reconcile(ctx, ids); err != nil && log != nil {
				log.Warn("ai-worker index reconcile failed", zap.Error(err))
			}
		}
	}()
}
