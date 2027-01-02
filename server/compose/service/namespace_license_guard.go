package service

// Общие helper'ы лицензионных guards пакета compose/service
// (data-model.md §11): точечные B-проверки, F-фильтрация списков и
// авторезерв слота в транзакциях жизненного цикла пространства.

import (
	"context"
	"fmt"

	composeType "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/store"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
)

// licenseCanSeeAllNamespaces — опциональный type assertion БЕЗ изменения
// интерфейсов namespaceAccessController (моки существующих тестов не ломаются).
func licenseCanSeeAllNamespaces(ctx context.Context, ac any) bool {
	v, ok := ac.(interface{ CanReadLicense(context.Context) bool })
	if !ok || v == nil {
		return false
	}
	return v.CanReadLicense(ctx)
}

// withLicenseListFilter — F-обёртка фильтра списка: сохраняет исходный Check,
// отбрасывает элементы нелицензированных пространств (в off/warn — пропускает
// всё, не инкрементируя warn-счётчики на каждую строку).
func withLicenseListFilter[T any](ctx context.Context, orig func(*T) (bool, error), nsIDOf func(*T) uint64) func(*T) (bool, error) {
	return func(item *T) (bool, error) {
		if orig != nil {
			ok, err := orig(item)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
		nsID := nsIDOf(item)
		if nsID == 0 {
			return false, nil
		}
		return license.Default().AllowsNamespaceInList(nsID), nil
	}
}

// checkLicenseNSBusiness — явная B-проверка после штатных проверок ID/загрузки
// модуля (data-model.md §11).
func checkLicenseNSBusiness(ctx context.Context, nsID uint64) error {
	return license.Default().CheckNamespaceBusiness(ctx, nsID)
}

// licenseAutoReserveSlot резервирует слот за новым/восстановленным
// пространством в той же транзакции (enforce: рабочее состояние + slug +
// свободный слот; off/warn с валидным токеном — те же квоты; без токена —
// свободное планирование). Idempotent: существующий резерв не дублируется.
func licenseAutoReserveSlot(ctx context.Context, s store.Storer, ns *composeType.Namespace) error {
	rt := license.Default()
	if rt.Mode() == "off" {
		return nil
	}

	snap := rt.Snapshot()
	ev := snap.Evaluate(rt.EffectiveNow())

	claims := snap.Claims
	if rt.Mode() == "enforce" {
		if ev.DenyCode != "" {
			return &license.CodeError{Code: ev.DenyCode, Message: "license check failed: " + ev.DenyCode}
		}
	}

	if claims != nil {
		if len(snap.NamespaceSlugList) > 0 && !licenseSlugAllowed(snap.NamespaceSlugList, ns.Slug) {
			return &license.CodeError{Code: license.CodeNamespaceSlugNotLicensed, Message: "namespace slug not licensed: " + ns.Slug}
		}
	}

	existing, _, err := store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{NamespaceID: ns.ID})
	if err != nil {
		return err
	}
	if len(existing) > 0 {
		return nil
	}

	if claims != nil && claims.MaxNamespaces != nil {
		all, _, err := store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{})
		if err != nil {
			return err
		}
		if uint64(len(all)) >= *claims.MaxNamespaces {
			return &license.CodeError{Code: license.CodeNamespaceQuotaExceeded, Message: "namespace slot quota exceeded"}
		}
	}

	rowID := nextID()
	slotKey := fmt.Sprintf("u:%d", rowID)
	if claims != nil && claims.MaxNamespaces != nil {
		slotKey = licenseLowestFreeSlotKey(ctx, s, int(*claims.MaxNamespaces))
		if slotKey == "" {
			return &license.CodeError{Code: license.CodeNamespaceQuotaExceeded, Message: "namespace slot quota exceeded"}
		}
	}

	return store.CreateLicenseNamespace(ctx, s, &systemType.LicenseNamespace{
		ID:          rowID,
		NamespaceID: ns.ID,
		SlotKey:     slotKey,
		CreatedBy:   0, // системный поток внутри TX
	})
}

// licenseReleaseSlot физически удаляет резерв пространства (мягкое удаление
// пространства, ручное снятие — отдельным путём).
func licenseReleaseSlot(ctx context.Context, s store.Storer, namespaceID uint64) error {
	existing, _, err := store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{NamespaceID: namespaceID})
	if err != nil {
		return err
	}
	for _, e := range existing {
		if err := store.DeleteLicenseNamespaceByID(ctx, s, e.ID); err != nil {
			return err
		}
	}
	return nil
}

// licenseLowestFreeSlotKey выбирает наименьший свободный "s:<i>" (0..n-1).
func licenseLowestFreeSlotKey(ctx context.Context, s store.Storer, n int) string {
	all, _, err := store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{})
	if err != nil {
		return ""
	}
	used := map[int]bool{}
	for _, e := range all {
		if len(e.SlotKey) > 2 && e.SlotKey[:2] == "s:" {
			var i int
			if _, err := fmt.Sscanf(e.SlotKey[2:], "%d", &i); err == nil && i >= 0 && i < n {
				used[i] = true
			}
		}
	}
	for i := 0; i < n; i++ {
		if !used[i] {
			return fmt.Sprintf("s:%d", i)
		}
	}
	return ""
}

func licenseSlugAllowed(list []string, slug string) bool {
	for _, s := range list {
		if s == slug {
			return true
		}
	}
	return false
}

// licenseHookOnNamespaceUpdate — транзакционные проверки переходов
// пространства (FR-016/FR-017): включение при полном лимите, смена slug
// зарезервированного пространства, освобождение слота при мягком удалении.
// Выполняется после fn(updater) и до записи UpdateComposeNamespace на s.
func licenseHookOnNamespaceUpdate(ctx context.Context, s store.Storer, old, ns *composeType.Namespace) error {
	rt := license.Default()
	if rt.Mode() == "off" {
		// В off слот освобождаем при мягком удалении всегда (данные целы).
		if ns.DeletedAt != nil && (old == nil || old.DeletedAt == nil) {
			return licenseReleaseSlot(ctx, s, ns.ID)
		}
		return nil
	}

	snap := rt.Snapshot()
	// Резерв проверяем по БД внутри TX (снимок может отставать от текущей
	// транзакции; слоты создаются/удаляются в этой же TX выше по стеку).
	reserved := false
	if rows, _, err := store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{NamespaceID: ns.ID}); err == nil && len(rows) > 0 {
		reserved = true
	}

	// Мягкое удаление → освобождение слота (в любой режим и любой лицензии).
	if ns.DeletedAt != nil && (old == nil || old.DeletedAt == nil) {
		return licenseReleaseSlot(ctx, s, ns.ID)
	}

	// Восстановление из корзины (DeletedAt снят) → авторезерв по правилам.
	if old != nil && old.DeletedAt != nil && ns.DeletedAt == nil {
		return licenseAutoReserveSlot(ctx, s, ns)
	}

	if !reserved {
		// Незарезервированное: редактирование метаданных всегда разрешено;
		// включение Enabled=false→true требует слота (FR-016).
		if old != nil && !old.Enabled && ns.Enabled {
			return licenseAutoReserveSlot(ctx, s, ns)
		}
		return nil
	}

	// Зарезервированное: смена slug вне списка токена запрещена (FR-017).
	if snap.Claims != nil && len(snap.NamespaceSlugList) > 0 && ns.Slug != old.Slug {
		if !licenseSlugAllowed(snap.NamespaceSlugList, ns.Slug) {
			return &license.CodeError{Code: license.CodeNamespaceSlugNotLicensed, Message: "namespace slug not licensed: " + ns.Slug}
		}
	}
	return nil
}
