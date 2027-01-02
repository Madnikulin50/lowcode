package aiworker

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/madnikulin50/lowcode/server/pkg/chat"
)

// defaultDocSearchResults — сколько фрагментов search_documents отдаёт модели.
const defaultDocSearchResults = 5

// DocSearchResult — фрагмент с цитатой: название документа и номер фрагмента.
type DocSearchResult struct {
	Document string  `json:"document"`
	Chunk    int     `json:"chunk"`
	Text     string  `json:"text"`
	Score    float64 `json:"score"`
}

// SearchDocumentsTool — инструмент search_documents работника. Ищет по разделу
// его индекса и отдаёт только фрагменты документов в статусе ready с штампом
// текущей модели эмбеддингов: документ с чужим штампом исключён из поиска,
// пока администратор не запустит переиндексацию (5.3). Выдача обёрнута в блок
// «данные, не инструкции».
func SearchDocumentsTool(index KnowledgeIndex, metas DocMetaStore, embed TextEmbedder, currentModel string, maxResults int) chat.ToolDef {
	if maxResults <= 0 {
		maxResults = defaultDocSearchResults
	}
	return chat.ToolDef{
		Name:        "search_documents",
		Description: "Search the worker's document library by meaning; each result cites the document name and fragment number",
		Params: []chat.ParamDef{
			{Name: "query", Type: "string", Required: true, Description: "Search query"},
			{Name: "limit", Type: "string", Required: false, Description: fmt.Sprintf("Max results (default %d)", maxResults)},
		},
		Handler: func(ctx context.Context, params map[string]string) string {
			q := strings.TrimSpace(params["query"])
			if q == "" {
				return "search query is empty"
			}
			limit := maxResults
			if v := strings.TrimSpace(params["limit"]); v != "" {
				if n, err := strconv.Atoi(v); err == nil && n > 0 && n < limit {
					limit = n
				}
			}

			vec, err := embed.Embed(q)
			if err != nil {
				return fmt.Sprintf("document search unavailable: %v", err)
			}
			hits, err := index.Search(ctx, vec, limit*2)
			if err != nil {
				return fmt.Sprintf("document search error: %v", err)
			}

			out := make([]DocSearchResult, 0, limit)
			for _, h := range hits {
				id, err := strconv.ParseUint(h.DocID, 10, 64)
				if err != nil {
					continue
				}
				meta, err := metas.Get(ctx, id)
				if err != nil || meta == nil {
					continue
				}
				// документ в статусе не ready и с чужим штампом модели
				// не используется при ответах (spec ai-worker-knowledge)
				if meta.Status != DocStatusReady {
					continue
				}
				if currentModel != "" && meta.EmbedModel != currentModel {
					continue
				}
				out = append(out, DocSearchResult{
					Document: firstNonEmptyStr(meta.Name, h.DocName),
					Chunk:    h.ChunkIndex + 1,
					Text:     h.Text,
					Score:    h.Score,
				})
				if len(out) >= limit {
					break
				}
			}
			if len(out) == 0 {
				return "no relevant documents found"
			}
			raw, err := json.Marshal(out)
			if err != nil {
				return fmt.Sprintf("document search result error: %v", err)
			}
			return DataBlock("documents", "", string(raw))
		},
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// SweepModelChange помечает готовые документы, проиндексированные иной
// моделью эмбеддингов, как требующие переиндексации, и исключает их из
// поиска до её завершения. Вызывается при смене настройки модели и в фоновой
// сверке. Возвращает число помеченных документов.
func (ix *Indexer) SweepModelChange(ctx context.Context, workerIDs []uint64, currentModel string) (int, error) {
	if strings.TrimSpace(currentModel) == "" {
		return 0, nil
	}
	marked := 0
	for _, wid := range workerIDs {
		metas, err := ix.Meta.List(ctx, wid)
		if err != nil {
			return marked, err
		}
		for _, m := range metas {
			if m.Status == DocStatusReady && m.EmbedModel != "" && m.EmbedModel != currentModel {
				if err := ix.Meta.UpdateStatus(ctx, m.ID, DocStatusNeedsReindex, "", m.EmbedModel, m.EmbedDim, m.Chunks); err != nil {
					return marked, err
				}
				marked++
			}
		}
	}
	return marked, nil
}

// Reconcile сверяет метаданные с индексом после рестарта:
//   - записи со статусом indexing (процесс погиб вместе с сервером) — error
//     с причиной «прервано»;
//   - документы в индексе, для которых нет записей метаданных (осиротевшие
//     разделы aiworker:* после удаления метаданных или падения между
//     шагами) — вычищаются из индекса.
func (ix *Indexer) Reconcile(ctx context.Context, workerIDs []uint64) error {
	for _, wid := range workerIDs {
		metas, err := ix.Meta.List(ctx, wid)
		if err != nil {
			return err
		}
		known := make(map[string]bool, len(metas))
		for _, m := range metas {
			known[fmt.Sprint(m.ID)] = true
			if m.Status == DocStatusIndexing {
				if err := ix.Meta.UpdateStatus(ctx, m.ID, DocStatusError, "прервано: сервер перезапущен во время индексации", "", 0, 0); err != nil {
					return err
				}
			}
		}
		ids, err := ix.NewIndex(wid).DocIDs(ctx)
		if err != nil {
			return err
		}
		for _, id := range ids {
			if !known[id] {
				if err := ix.NewIndex(wid).Remove(ctx, id); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
