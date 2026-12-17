package service

import (
	"context"
	"errors"
	"testing"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type stubRAGRecordService struct {
	RecordService
	report func(ctx context.Context, namespaceID, moduleID uint64, metrics, dimensions, filter string) (any, error)
}

func (s stubRAGRecordService) Report(ctx context.Context, namespaceID, moduleID uint64, metrics, dimensions, filter string) (any, error) {
	return s.report(ctx, namespaceID, moduleID, metrics, dimensions, filter)
}

func TestPagesRAGMetricErrorsDoNotPanic(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()
	core, logs := observer.New(zap.WarnLevel)

	svc := &PagesRAGService{
		log: zap.New(core),
		record: stubRAGRecordService{report: func(context.Context, uint64, uint64, string, string, string) (any, error) {
			return nil, errors.New("model {42 100 corteza::compose:module map[]} does not exist")
		}},
	}

	page := &types.Page{ID: 1, NamespaceID: 2, Title: "Overview"}
	block := types.PageBlock{
		BlockID: 1,
		Kind:    "Metric",
		Options: map[string]any{
			"metrics": []any{
				map[string]any{"moduleID": "100", "metricField": "count", "operation": "count"},
			},
		},
	}

	req.NotPanics(func() {
		out := svc.fetchBlockData(ctx, page, block)
		req.Empty(out)
	})
	req.Empty(logs.All())

	// Даже неожиданная паника внутри отчёта не должна ронять фоновый crawl
	svc.record = stubRAGRecordService{report: func(context.Context, uint64, uint64, string, string, string) (any, error) {
		panic("nil datasource connection")
	}}
	req.NotPanics(func() {
		out := svc.fetchBlockData(ctx, page, block)
		req.Empty(out)
	})
	req.Equal(1, logs.Len())
	req.Contains(logs.All()[0].Message, "panicked")
}
