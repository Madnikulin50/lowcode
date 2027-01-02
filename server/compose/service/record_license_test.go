package service

// Лицензионные тесты сервисных guards записей (data-model.md §11, FR-018):
// нелицензированное пространство отклоняется entry-guard'ами до любой работы
// DAL; режим off не блокирует.

import (
	"context"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/stretchr/testify/require"
)

func setupRecordLic(t *testing.T, mode string, slots map[uint64]license.SlotInfo) *record {
	t.Helper()

	st := makeComposeLicTestStore(t)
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

	return &record{store: st}
}

func TestRecordLicenseGuards(t *testing.T) {
	svc := setupRecordLic(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	ctx := context.Background()
	req := require.New(t)

	// Entry-guard: нелицензированное пространство → namespace_not_licensed.
	err := svc.DeleteByID(ctx, 202, 5, 1)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	err = svc.Organize(ctx, 202, 5, 1, "pos", "1", "", "", "")
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	_, _, err = svc.RestoreRevision(ctx, 202, 5, 1, 2)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	// Лицензированное пространство: guard пропускает (далее могут быть
	// штатные ошибки БД/RBAC — но НЕ лицензионные).
	err = svc.DeleteByID(ctx, 101, 5, 1)
	if err != nil {
		req.NotEqual("namespace_not_licensed", license.CodeOf(err))
	}

	// Validate: entry-guard по rec.NamespaceID.
	err = svc.Validate(ctx, &types.Record{NamespaceID: 202, ModuleID: 5})
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	// В off нелицензированное пространство не блокируется guard'ами.
	svcOff := setupRecordLic(t, "off", nil)
	err = svcOff.DeleteByID(ctx, 202, 5, 1)
	if err != nil {
		req.Empty(license.CodeOf(err))
	}
}

func TestRecordLicenseBulkPreVerify(t *testing.T) {
	svc := setupRecordLic(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	ctx := context.Background()
	req := require.New(t)

	// Bulk со смешанным пакетом: атомарный лицензионный отказ до первого
	// элемента (skipFailed=true не меняет лицензионной атомарности).
	ops := []*types.RecordBulkOperation{
		{Operation: types.OperationTypeCreate, Record: &types.Record{NamespaceID: 101, ModuleID: 5}},
		{Operation: types.OperationTypeCreate, Record: &types.Record{NamespaceID: 202, ModuleID: 5}},
	}
	_, err := svc.Bulk(ctx, true, ops...)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	_, err = svc.Bulk(ctx, false, ops...)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))
}
