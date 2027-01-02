package service

// Лицензионные тесты guards модулей/страниц/раскладок/графиков
// (data-model.md §11): entry-guard по namespaceID аргумента/объекта,
// off-режим пропускает.

import (
	"context"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/stretchr/testify/require"
)

func setupModuleLic(t *testing.T, mode string, slots map[uint64]license.SlotInfo) *module {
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

	return &module{store: st}
}

func TestModuleLicenseGuards(t *testing.T) {
	svc := setupModuleLic(t, "enforce", map[uint64]license.SlotInfo{
		101: {NamespaceID: 101, Slug: "a"},
	})
	ctx := context.Background()
	req := require.New(t)

	// Нелицензированное пространство → namespace_not_licensed.
	_, err := svc.FindByID(ctx, 202, 5)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	_, err = svc.FindByName(ctx, 202, "x")
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	_, err = svc.FindByHandle(ctx, 202, "x")
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	_, err = svc.Create(ctx, &types.Module{NamespaceID: 202, Handle: "h1"})
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	err = svc.DeleteByID(ctx, 202, 5)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	err = svc.UndeleteByID(ctx, 202, 5)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	// Лицензированное: guard пропускает (далее штатные ошибки, не license).
	_, err = svc.FindByID(ctx, 101, 5)
	if err != nil {
		req.NotEqual("namespace_not_licensed", license.CodeOf(err))
	}

	// В off не блокируется.
	st := makeComposeLicTestStore(t)
	rtOff := license.NewRuntime("off", nil)
	orig := license.Default()
	license.SetDefault(rtOff)
	t.Cleanup(func() { license.SetDefault(orig) })
	svcOff := &module{store: st}
	_, err = svcOff.FindByID(ctx, 202, 5)
	if err != nil {
		req.Empty(license.CodeOf(err))
	}
}

func TestPageChartLicenseGuards(t *testing.T) {
	// page/pageLayout/chart entry-guards — одинаковый контракт.
	setup := func() {
		st := makeComposeLicTestStore(t)
		rt := license.NewRuntime("enforce", nil)
		exp := time.Now().UTC().Add(time.Hour)
		rt.Replace(&license.Snapshot{
			Mode: "enforce", HasToken: true,
			IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(), ExpiresAt: &exp, GraceHours: 72,
			Slots:  map[uint64]license.SlotInfo{101: {NamespaceID: 101, Slug: "a"}},
			Agents: map[string][]string{},
		})
		orig := license.Default()
		license.SetDefault(rt)
		t.Cleanup(func() { license.SetDefault(orig) })
		_ = st
	}
	setup()
	req := require.New(t)
	ctx := context.Background()

	pg := &page{}
	_, err := pg.FindByID(ctx, 202, 5)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	_, err = pg.Tree(ctx, 202)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	err = pg.Reorder(ctx, 202, 0, []uint64{1})
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	_, err = pg.Create(ctx, &types.Page{NamespaceID: 202})
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	pl := &pageLayout{}
	_, err = pl.FindByID(ctx, 202, 5)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	ch := &chart{}
	_, err = ch.FindByID(ctx, 202, 5)
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))

	_, err = ch.Create(ctx, &types.Chart{NamespaceID: 202})
	req.Error(err)
	req.Equal("namespace_not_licensed", license.CodeOf(err))
}
