package service

// Лицензионные тесты жизненного цикла namespace (data-model.md §7, §11):
// авторезерв слота, откаты при квоте/slug, переходы Enabled, освобождение
// при мягком удалении, F-фильтрация списков. Тестирует лицензионную логику
// (helper'ы guards) напрямую — полный Create-путь дополнительно покрыт
// middleware-тестами pkg/license.

import (
	"context"
	"fmt"
	"testing"
	"time"

	composeType "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type nsLicFixture struct {
	st store.Storer
	rt *license.Runtime
}

func setupNSLicFixture(t *testing.T, mode string) *nsLicFixture {
	t.Helper()
	st := makeComposeLicTestStore(t)
	rt := license.NewRuntime(mode, nil)
	orig := license.Default()
	license.SetDefault(rt)
	t.Cleanup(func() { license.SetDefault(orig) })
	return &nsLicFixture{st: st, rt: rt}
}

// makeComposeLicTestStore — именованная in-memory БД с cache=shared
// (уникальное имя на тест; pool соединений видит одну БД).
func makeComposeLicTestStore(t *testing.T) store.Storer {
	t.Helper()
	req := require.New(t)
	s, err := sqlite.Connect(context.Background(), fmt.Sprintf("sqlite3://file:compose-lic-%d?mode=memory&cache=shared", time.Now().UnixNano()))
	req.NoError(err)
	req.NoError(store.Upgrade(context.Background(), zap.NewNop(), s))
	return s
}

func (f *nsLicFixture) mkNs(t *testing.T, id uint64, slug string, enabled bool) *composeType.Namespace {
	t.Helper()
	ns := &composeType.Namespace{ID: id, Name: slug, Slug: slug, Enabled: enabled}
	require.NoError(t, store.CreateComposeNamespace(context.Background(), f.st, ns))
	return ns
}

func (f *nsLicFixture) activate(t *testing.T, maxNs *uint64, slugs []string) {
	t.Helper()
	exp := time.Now().UTC().Add(time.Hour)
	f.rt.Replace(&license.Snapshot{
		Mode: "enforce", HasToken: true,
		IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(), ExpiresAt: &exp, GraceHours: 72,
		Slots: map[uint64]license.SlotInfo{},
		Claims: &license.Claims{
			ExpiresAt:     time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
			MaxNamespaces: maxNs, NamespaceSlugs: slugs,
		},
		HasNamespaceLimit: maxNs != nil,
		MaxNamespaces:     derefUint64(maxNs),
		NamespaceSlugList: slugs,
	})
}

func derefUint64(v *uint64) uint64 {
	if v == nil {
		return 0
	}
	return *v
}

func TestNamespaceLicenseAutoReserve(t *testing.T) {
	f := setupNSLicFixture(t, "enforce")
	ctx := context.Background()
	req := require.New(t)

	max2 := uint64(2)
	f.activate(t, &max2, []string{"backup", "cmdb", "extra"})

	// Авторезерв валидного пространства.
	ns1 := f.mkNs(t, 501, "backup", true)
	req.NoError(licenseAutoReserveSlot(ctx, f.st, ns1))
	res, _, err := store.SearchLicenseNamespaces(ctx, f.st, systemType.LicenseNamespaceFilter{NamespaceID: 501})
	req.NoError(err)
	req.Len(res, 1)
	req.Equal("s:0", res[0].SlotKey)

	// Идемпотентность: повтор не дублирует.
	req.NoError(licenseAutoReserveSlot(ctx, f.st, ns1))
	res, _, err = store.SearchLicenseNamespaces(ctx, f.st, systemType.LicenseNamespaceFilter{NamespaceID: 501})
	req.NoError(err)
	req.Len(res, 1)

	// Второе пространство — s:1.
	ns2 := f.mkNs(t, 502, "cmdb", true)
	req.NoError(licenseAutoReserveSlot(ctx, f.st, ns2))
	res, _, err = store.SearchLicenseNamespaces(ctx, f.st, systemType.LicenseNamespaceFilter{NamespaceID: 502})
	req.NoError(err)
	req.Equal("s:1", res[0].SlotKey)

	// Третье — квота исчерпана.
	ns3 := f.mkNs(t, 503, "extra", true)
	err = licenseAutoReserveSlot(ctx, f.st, ns3)
	req.Error(err)
	req.Equal(license.CodeNamespaceQuotaExceeded, license.CodeOf(err))

	// Slug вне списка.
	ns4 := f.mkNs(t, 504, "other", true)
	err = licenseAutoReserveSlot(ctx, f.st, ns4)
	req.Error(err)
	req.Equal(license.CodeNamespaceSlugNotLicensed, license.CodeOf(err))

	// Глобальный отказ: истёкшая лицензия.
	f.rt.Replace(&license.Snapshot{Mode: "enforce", HasToken: true, StaticDenyCode: license.CodeExpired})
	err = licenseAutoReserveSlot(ctx, f.st, f.mkNs(t, 505, "backup2", true))
	req.Error(err)
	req.Equal(license.CodeExpired, license.CodeOf(err))
}

func TestNamespaceLicenseUpdaterHook(t *testing.T) {
	f := setupNSLicFixture(t, "enforce")
	ctx := context.Background()
	req := require.New(t)

	max1 := uint64(1)
	f.activate(t, &max1, []string{"backup", "backup2"})

	ns := f.mkNs(t, 501, "backup", true)
	req.NoError(licenseAutoReserveSlot(ctx, f.st, ns))

	// Включение Enabled=false→true у зарезервированного — без слота не нужен.
	off := *ns
	off.Enabled = false
	on := *ns
	on.Enabled = true
	err := licenseHookOnNamespaceUpdate(ctx, f.st, &off, &on)
	req.NoError(err)

	// Включение у НЕзарезервированного при полной квоте → отказ.
	ns2 := f.mkNs(t, 502, "backup2", false)
	on2 := *ns2
	on2.Enabled = true
	err = licenseHookOnNamespaceUpdate(ctx, f.st, ns2, &on2)
	req.Error(err)
	req.Equal(license.CodeNamespaceQuotaExceeded, license.CodeOf(err))

	// Выключение true→false — всегда разрешено, слот остаётся.
	err = licenseHookOnNamespaceUpdate(ctx, f.st, ns, &off)
	req.NoError(err)
	res, _, _ := store.SearchLicenseNamespaces(ctx, f.st, systemType.LicenseNamespaceFilter{NamespaceID: 501})
	req.Len(res, 1, "слот сохраняется за выключенным пространством")

	// Смена slug зарезервированного на запрещённый → отказ.
	bad := *ns
	bad.Slug = "other"
	err = licenseHookOnNamespaceUpdate(ctx, f.st, ns, &bad)
	req.Error(err)
	req.Equal(license.CodeNamespaceSlugNotLicensed, license.CodeOf(err))

	// Смена на допустимый slug — проходит.
	okSlug := *ns
	okSlug.Slug = "backup"
	err = licenseHookOnNamespaceUpdate(ctx, f.st, ns, &okSlug)
	req.NoError(err)

	// Мягкое удаление → слот освобождён.
	deleted := *ns
	now := time.Now().UTC()
	deleted.DeletedAt = &now
	err = licenseHookOnNamespaceUpdate(ctx, f.st, ns, &deleted)
	req.NoError(err)
	res, _, _ = store.SearchLicenseNamespaces(ctx, f.st, systemType.LicenseNamespaceFilter{NamespaceID: 501})
	req.Len(res, 0, "слот освобождён при мягком удалении")

	// Восстановление из корзины → авторезерв снова (квота свободна).
	restored := *ns
	restored.DeletedAt = nil
	err = licenseHookOnNamespaceUpdate(ctx, f.st, &deleted, &restored)
	req.NoError(err)
	res, _, _ = store.SearchLicenseNamespaces(ctx, f.st, systemType.LicenseNamespaceFilter{NamespaceID: 501})
	req.Len(res, 1)
}

func TestNamespaceFindLicenseFilter(t *testing.T) {
	f := setupNSLicFixture(t, "enforce")
	ctx := context.Background()
	req := require.New(t)

	max2 := uint64(2)
	f.activate(t, &max2, nil)

	f.mkNs(t, 501, "licensed", true)
	f.mkNs(t, 502, "unlicensed", true)

	// Слот только у 501 (и в БД, и в снимке — F-фильтр читает снимок).
	ns1, _ := store.LookupComposeNamespaceByID(ctx, f.st, 501)
	req.NoError(licenseAutoReserveSlot(ctx, f.st, ns1))
	f.rt.Replace(&license.Snapshot{
		Mode: "enforce", HasToken: true,
		IssuedAt: time.Now().UTC(), NotBefore: time.Now().UTC(),
		ExpiresAt: &[]time.Time{time.Now().UTC().Add(time.Hour)}[0], GraceHours: 72,
		Slots:  map[uint64]license.SlotInfo{501: {NamespaceID: 501, Slug: "licensed"}},
		Agents: map[string][]string{},
	})

	// withLicenseListFilter: элемент без слота отброшен, исходный Check сохранён.
	origCalled := false
	orig := func(*composeType.Namespace) (bool, error) {
		origCalled = true
		return true, nil
	}
	wrapped := withLicenseListFilter(ctx, orig, func(ns *composeType.Namespace) uint64 { return ns.ID })

	ok1, err := wrapped(&composeType.Namespace{ID: 501})
	req.NoError(err)
	req.True(ok1)

	ok2, err := wrapped(&composeType.Namespace{ID: 502})
	req.NoError(err)
	req.False(ok2)

	ok0, err := wrapped(&composeType.Namespace{ID: 0})
	req.NoError(err)
	req.False(ok0, "элементы без пространства не проходят F-фильтр")
	req.True(origCalled)

	// licenseCanSeeAllNamespaces: фейк без CanReadLicense → false.
	req.False(licenseCanSeeAllNamespaces(ctx, struct{}{}))
	type withRead struct{}
	req.False(licenseCanSeeAllNamespaces(ctx, withRead{}))
}

var _ = filter.StateExcluded
