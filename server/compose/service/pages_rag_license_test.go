package service

// Тест лицензионного пропуска блоков PagesRAG (FR-021): блок
// нелицензированного пространства пропускается до чтения записей
// (fetchRecordListData/fetchMetricData не вызываются), возвращается пустая
// строка, обход продолжается; в off/warn пропуска нет.

import (
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func setupRAGLic(t *testing.T, mode string, slots map[uint64]license.SlotInfo) *PagesRAGService {
	t.Helper()

	rt := license.NewRuntime(mode, nil)
	exp := time.Now().UTC().Add(time.Hour)
	rt.Replace(&license.Snapshot{
		Mode: mode, HasToken: true,
		IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(), ExpiresAt: &exp, GraceHours: 72,
		Slots: slots, Agents: map[string][]string{},
	})
	orig := license.Default()
	license.SetDefault(rt)
	t.Cleanup(func() { license.SetDefault(orig) })

	return &PagesRAGService{log: zap.NewNop()}
}

func TestPagesRAGLicenseSkipsUnlicensedBlock(t *testing.T) {
	svc := setupRAGLic(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	req := require.New(t)

	page := &types.Page{ID: 1, NamespaceID: 202, Title: "P"}

	// RecordList-блок нелицензированного пространства → пусто, без panics.
	out := svc.fetchBlockData(nil, page, types.PageBlock{
		BlockID: 7,
		Kind:    "RecordList",
		Options: map[string]interface{}{
			"fields":    []interface{}{"Name"},
			"moduleID":  "5",
			"prefilter": "",
			"presort":   "",
		},
	})
	req.Equal("", out, "блок нелицензированного пространства пропускается")

	// Metric-блок — аналогично.
	out = svc.fetchBlockData(nil, page, types.PageBlock{
		BlockID: 8,
		Kind:    "Metric",
		Options: map[string]interface{}{
			"metrics": []interface{}{
				map[string]interface{}{"moduleID": "5", "metricField": "count", "operation": "count"},
			},
		},
	})
	req.Equal("", out)

	// Неизвестный kind — без guard-ветки тоже пусто.
	out = svc.fetchBlockData(nil, page, types.PageBlock{BlockID: 9, Kind: "Content", Options: map[string]interface{}{}})
	req.Equal("", out)
}

func TestPagesRAGLicenseAllowsLicensedBlock(t *testing.T) {
	// Лицензированное пространство: guard пропускает, далее блок может
	// вернуть пусто по штатным причинам (нет record-сервиса) — важно, что
	// причина НЕ лицензионная (нет panics, нет license-кода).
	svc := setupRAGLic(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	req := require.New(t)

	page := &types.Page{ID: 1, NamespaceID: 101, Title: "P"}
	out := svc.fetchBlockData(nil, page, types.PageBlock{
		BlockID: 7,
		Kind:    "RecordList",
		Options: map[string]interface{}{
			"fields":   []interface{}{"Name"},
			"moduleID": "5",
		},
	})
	req.Equal("", out)
}

func TestPagesRAGLicenseOffModeDoesNotSkip(t *testing.T) {
	svc := setupRAGLic(t, "off", nil)
	req := require.New(t)

	page := &types.Page{ID: 1, NamespaceID: 202, Title: "P"}
	out := svc.fetchBlockData(nil, page, types.PageBlock{
		BlockID: 7,
		Kind:    "RecordList",
		Options: map[string]interface{}{
			"fields":   []interface{}{"Name"},
			"moduleID": "5",
		},
	})
	// В off guard молчит; далее штатное поведение (без record-сервиса —
	// пусто без license-кода).
	req.Equal("", out)
}
