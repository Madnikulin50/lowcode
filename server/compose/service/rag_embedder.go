package service

import (
	"strings"

	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/madnikulin50/lowcode/server/pkg/llmpool"
	"github.com/madnikulin50/lowcode/server/pkg/rag"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
)

// DefaultEmbedModel — модель эмбеддингов RAG по умолчанию (как было до пула).
const DefaultEmbedModel = "nomic-embed-text"

// EffectiveEmbedModel — имя модели эмбеддингов из настроек платформы.
func EffectiveEmbedModel() string {
	if m := strings.TrimSpace(systemService.CurrentSettings.AI.EmbedModel); m != "" {
		return m
	}
	return DefaultEmbedModel
}

// EffectiveRAGEmbedder выбирает эмбеддер для RAG-сервисов (страницы и
// документы namespace): модель из настроек, запросы через пул LLM-серверов,
// если в нём есть сервер с такой embedding-моделью. Иначе — прямой вызов
// Ollama по прежнему адресу, чтобы существующие установки без пула
// продолжили работать (spec 005, design D5).
func EffectiveRAGEmbedder(pool *llmpool.Pool) rag.TextEmbedder {
	model := EffectiveEmbedModel()
	if pool == nil {
		pool = llmpool.Default
	}
	if pool.HasEnabledServers() {
		if err := pool.CheckCapabilities(llmpool.RouteRequest{Model: model, NeedsEmbedding: true}); err == nil {
			return &llmpool.Embedder{Pool: pool, ModelName: model}
		}
	}
	return rag.NewEmbedder(chat.EffectiveOllamaURL(), model)
}
