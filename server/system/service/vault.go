package service

// Встроенное хранилище секретов платформы.
//
// Доступ к элементу решается в три слоя (права суммируются):
//  1. владелец (OwnerID == текущий пользователь) — полный доступ;
//  2. шеринг (system_vault_shares): read — метаданные, reveal — + чтение
//     значения, manage — + изменение;
//  3. RBAC на ресурс corteza::system:vault-item (read/reveal/update/delete/
//     share) — wildcard-доступ для администраторов.
//
// Значение (Secret) хранится в БД шифротекстом (pkg/secrets, AAD привязан
// к ID элемента) и никогда не покидает сервис открытым, кроме явного Reveal
// — единственной точки, где значение расшифровывается для клиента (и сразу
// пишется в actionlog). Версии значений хранятся в system_vault_item_versions
// (тоже шифротекстом); restore = расшифровать версию и перешифровать текущим
// ключом как новую версию.

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/actionlog"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/types"
)

const (
	// vaultItemNameMaxLength — ограничение на длину названия
	vaultItemNameMaxLength = 255

	// vaultVersionsKept — сколько последних версий значения храним
	vaultVersionsKept = 20
)

// Результат access(): эффективный доступ текущего пользователя к элементу.
const (
	vaultAccessRead   = 1 << iota // метаданные
	vaultAccessReveal             // + чтение значения
	vaultAccessManage             // + изменение
	vaultAccessOwner              // владелец: + шеринг, удаление
)

type (
	vaultAccessController interface {
		CanReadVaultItem(context.Context, *types.VaultItem) bool
		CanRevealVaultItem(context.Context, *types.VaultItem) bool
		CanUpdateVaultItem(context.Context, *types.VaultItem) bool
		CanDeleteVaultItem(context.Context, *types.VaultItem) bool
		CanShareVaultItem(context.Context, *types.VaultItem) bool
		CanRotateVaultKeys(context.Context) bool
	}

	vault struct {
		store     store.Storer
		ac        vaultAccessController
		actionlog actionlog.Recorder
	}

	VaultService interface {
		// List доступные текущему пользователю элементы (маскированные)
		List(context.Context, types.VaultItemFilter) (types.VaultItemSet, types.VaultItemFilter, error)

		// FindByID возвращает маскированный элемент; нужен доступ read
		FindByID(context.Context, uint64) (*types.VaultItem, error)

		// Reveal расшифровывает и возвращает значение; нужен доступ reveal;
		// каждый вызов пишется в actionlog
		Reveal(context.Context, uint64) (string, error)

		Create(context.Context, *types.VaultItem) (*types.VaultItem, error)
		Update(context.Context, *types.VaultItem) (*types.VaultItem, error)
		Delete(context.Context, uint64) error

		// Shares
		ListShares(context.Context, uint64) (types.VaultShareSet, error)
		SetShare(context.Context, uint64, *types.VaultShare) (*types.VaultShare, error)
		RemoveShare(context.Context, uint64, uint64) error

		// Versions (метаданные версий; значения наружу не отдаются)
		ListVersions(context.Context, uint64) (types.VaultItemVersionSet, error)
		RestoreVersion(context.Context, uint64, uint64) (*types.VaultItem, error)

		// Reencrypt перешифровывает все значения и версии текущим ключом
		// (первым в SECRET_FIELD_KEYS); нужен RBAC-оп keys.rotate
		Reencrypt(context.Context) (uint64, error)
	}
)

var _ VaultService = &vault{}

func Vault() *vault {
	return &vault{
		store:     DefaultStore,
		ac:        DefaultAccessControl,
		actionlog: DefaultActionlog,
	}
}

// mask закрывает значение маской; применяется ко всему, что уходит наружу.
func maskVaultItem(i *types.VaultItem) {
	if i != nil && i.Secret != "" {
		i.Secret = secrets.Mask
	}
}

func vaultUser(ctx context.Context) (uint64, error) {
	userID := intAuth.GetIdentityFromContext(ctx).Identity()
	if userID == 0 {
		return 0, errors.Unauthorized("vault needs a signed-in user")
	}
	return userID, nil
}

// access вычисляет эффективный доступ текущего пользователя к элементу.
func (svc vault) access(ctx context.Context, i *types.VaultItem) (uint32, error) {
	userID, err := vaultUser(ctx)
	if err != nil {
		return 0, err
	}

	var out uint32
	if i.OwnerID == userID {
		out = vaultAccessOwner | vaultAccessManage | vaultAccessReveal | vaultAccessRead
	}

	// шеринги: максимальный уровень по пользователю и его ролям
	if out&vaultAccessManage == 0 {
		if lvl, err := svc.shareLevel(ctx, i.ID, userID); err != nil {
			return 0, err
		} else if types.VaultShareLevelAtLeast(lvl, types.VaultShareLevelManage) {
			out |= vaultAccessManage | vaultAccessReveal | vaultAccessRead
		} else if types.VaultShareLevelAtLeast(lvl, types.VaultShareLevelReveal) {
			out |= vaultAccessReveal | vaultAccessRead
		} else if types.VaultShareLevelAtLeast(lvl, types.VaultShareLevelRead) {
			out |= vaultAccessRead
		}
	}

	// RBAC-оверрайд (wildcard на тип ресурса или правило на конкретный ID)
	if svc.ac.CanReadVaultItem(ctx, i) {
		out |= vaultAccessRead
	}
	if svc.ac.CanRevealVaultItem(ctx, i) {
		out |= vaultAccessReveal
	}
	if svc.ac.CanUpdateVaultItem(ctx, i) {
		out |= vaultAccessManage
	}

	return out, nil
}

// shareLevel — максимальный уровень шеринга пользователя на элемент.
func (svc vault) shareLevel(ctx context.Context, itemID, userID uint64) (string, error) {
	roles := rbac.ContextToSession(ctx).Roles()

	sf := types.VaultShareFilter{ItemID: itemID}
	sf.Limit = 0
	set, _, err := store.SearchVaultShares(ctx, svc.store, sf)
	if err != nil {
		return "", err
	}

	best := ""
	for _, s := range set {
		if s.UserID != userID && !containsUint64(roles, s.RoleID) {
			continue
		}
		if s.Level != best && types.VaultShareLevelAtLeast(s.Level, best) {
			best = s.Level
		}
	}
	return best, nil
}

func containsUint64(hh []uint64, v uint64) bool {
	for _, h := range hh {
		if h == v {
			return true
		}
	}
	return false
}

func (svc vault) canShare(ctx context.Context, i *types.VaultItem, access uint32) bool {
	return access&vaultAccessOwner != 0 || svc.ac.CanShareVaultItem(ctx, i)
}

// List возвращает элементы, доступные пользователю: его собственные +
// расшаренные ему/его ролям (+ всё, если есть wildcard RBAC read).
func (svc vault) List(ctx context.Context, f types.VaultItemFilter) (set types.VaultItemSet, out types.VaultItemFilter, err error) {
	var (
		props  = &vaultActionProps{}
		userID uint64
	)

	userID, err = vaultUser(ctx)
	if err != nil {
		return
	}

	defer func() {
		if err != nil {
			svc.recordAction(ctx, props.setFilter(&f), VaultActionSearch, err)
		}
	}()

	// доступность вычисляем поверх полного множества; paging — вручную после
	// слияния собственных и расшаренных элементов
	f.OwnerID = 0
	f.ItemID = nil
	f.Limit = 0
	f.IncTotal = false
	f.Deleted = filterStateLive(f.Deleted)

	wildcard := svc.ac.CanReadVaultItem(ctx, &types.VaultItem{})

	merged := make(map[uint64]*types.VaultItem)

	// wildcard read — отдаём всё подряд
	if wildcard {
		if set, _, err = store.SearchVaultItems(ctx, svc.store, f); err != nil {
			return
		}
	} else {
		// 1. свои
		mine := f
		mine.OwnerID = userID
		var mineSet types.VaultItemSet
		if mineSet, _, err = store.SearchVaultItems(ctx, svc.store, mine); err != nil {
			return
		}
		for _, i := range mineSet {
			merged[i.ID] = i
		}

		// 2. расшаренные: ID элементов из шерингов по пользователю и ролям
		var sharedIDs []uint64
		if sharedIDs, err = svc.sharedItemIDs(ctx, userID); err != nil {
			return
		}
		if len(sharedIDs) > 0 {
			sh := f
			sh.ItemID = sharedIDs
			var shSet types.VaultItemSet
			if shSet, _, err = store.SearchVaultItems(ctx, svc.store, sh); err != nil {
				return
			}
			for _, i := range shSet {
				if _, ok := merged[i.ID]; !ok {
					merged[i.ID] = i
				}
			}
		}

		set = make(types.VaultItemSet, 0, len(merged))
		for _, i := range merged {
			set = append(set, i)
		}
	}

	// проверка доступа + маскирование
	accessible := make(types.VaultItemSet, 0, len(set))
	for _, i := range set {
		var a uint32
		if a, err = svc.access(ctx, i); err != nil {
			return
		}
		if a&vaultAccessRead == 0 {
			continue
		}
		maskVaultItem(i)
		accessible = append(accessible, i)
	}
	set = accessible

	// сортировка по умолчанию — обновлённые первыми (после слияния двух
	// выборок сортировку store применять поздно)
	sort.SliceStable(set, func(x, y int) bool {
		return vaultItemTime(set[x]).After(vaultItemTime(set[y]))
	})

	out = f
	out.Total = len(set)
	if f.Limit > 0 && uint(len(set)) > f.Limit {
		set = set[:f.Limit]
	}

	svc.recordAction(ctx, props.setFilter(&f), VaultActionSearch, nil)
	return set, out, nil
}

// sharedItemIDs — ID элементов, расшаренных пользователю или его ролям.
func (svc vault) sharedItemIDs(ctx context.Context, userID uint64) ([]uint64, error) {
	roles := rbac.ContextToSession(ctx).Roles()

	sf := types.VaultShareFilter{}
	sf.Limit = 0
	set, _, err := store.SearchVaultShares(ctx, svc.store, sf)
	if err != nil {
		return nil, err
	}

	seen := make(map[uint64]bool)
	out := make([]uint64, 0, len(set))
	for _, s := range set {
		if s.UserID == userID || (s.RoleID != 0 && containsUint64(roles, s.RoleID)) {
			if !seen[s.ItemID] {
				seen[s.ItemID] = true
				out = append(out, s.ItemID)
			}
		}
	}
	return out, nil
}

func (svc vault) FindByID(ctx context.Context, id uint64) (i *types.VaultItem, err error) {
	var props = &vaultActionProps{}

	defer func() {
		if err != nil {
			svc.recordAction(ctx, props.setItem(i), VaultActionLookup, err)
		}
	}()

	i, err = store.LookupVaultItemByID(ctx, svc.store, id)
	if err != nil {
		return
	}

	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if a&vaultAccessRead == 0 {
		err = VaultErrNotAllowedToRead(props.setItem(i))
		return
	}

	maskVaultItem(i)
	svc.recordAction(ctx, props.setItem(i), VaultActionLookup, nil)
	return
}

// Reveal — единственная точка, где значение уходит клиенту открытым.
// Аудит пишется всегда (включая отказ в доступе).
func (svc vault) Reveal(ctx context.Context, id uint64) (out string, err error) {
	var (
		props = &vaultActionProps{}
		i     *types.VaultItem
	)

	defer func() {
		svc.recordAction(ctx, props.setItem(i), VaultActionReveal, err)
	}()

	i, err = store.LookupVaultItemByID(ctx, svc.store, id)
	if err != nil {
		return
	}

	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if a&vaultAccessReveal == 0 {
		err = VaultErrNotAllowedToReveal(props.setItem(i))
		return
	}

	out, err = secrets.DecryptVault(id, i.Secret)
	return
}

func (svc vault) Create(ctx context.Context, new *types.VaultItem) (i *types.VaultItem, err error) {
	var props = &vaultActionProps{}

	defer func() {
		if err != nil {
			svc.recordAction(ctx, props.setItem(i).setNew(new), VaultActionCreate, err)
		}
	}()

	var userID uint64
	if userID, err = vaultUser(ctx); err != nil {
		return
	}

	if err = validateVaultItem(new); err != nil {
		return
	}

	i = &types.VaultItem{
		ID:        nextID(),
		OwnerID:   userID,
		Kind:      new.Kind,
		Name:      new.Name,
		Username:  new.Username,
		URL:       new.URL,
		Notes:     new.Notes,
		Tags:      new.Tags,
		CreatedAt: *now(),
	}

	// AAD привязан к ID: шифруем только после выбора ID
	if i.Secret, err = secrets.EncryptVault(i.ID, new.Secret); err != nil {
		return
	}

	if err = store.CreateVaultItem(ctx, svc.store, i); err != nil {
		return
	}

	if err = svc.addVersion(ctx, i.ID, i.Secret, userID); err != nil {
		return
	}

	maskVaultItem(i)
	svc.recordAction(ctx, props.setItem(i).setNew(new), VaultActionCreate, nil)
	return
}

func (svc vault) Update(ctx context.Context, upd *types.VaultItem) (i *types.VaultItem, err error) {
	var props = &vaultActionProps{}

	defer func() {
		if err != nil {
			svc.recordAction(ctx, props.setItem(i).setNew(upd), VaultActionUpdate, err)
		}
	}()

	var userID uint64
	if userID, err = vaultUser(ctx); err != nil {
		return
	}

	i, err = store.LookupVaultItemByID(ctx, svc.store, upd.ID)
	if err != nil {
		return
	}

	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if a&vaultAccessManage == 0 {
		err = VaultErrNotAllowedToManage(props.setItem(i))
		return
	}

	i.Kind = strings.TrimSpace(upd.Kind)
	i.Name = strings.TrimSpace(upd.Name)
	if i.Name == "" || i.Kind == "" || len(i.Name) > vaultItemNameMaxLength {
		err = errors.InvalidData("vault item needs a name (max %d) and a kind", vaultItemNameMaxLength)
		return
	}

	i.Username = upd.Username
	i.URL = upd.URL
	i.Notes = upd.Notes
	i.Tags = upd.Tags
	i.UpdatedAt = now()

	// значение: пусто или маска = «не менять», иначе новая версия
	if upd.Secret != "" && upd.Secret != secrets.Mask {
		if i.Secret, err = secrets.EncryptVault(i.ID, upd.Secret); err != nil {
			return
		}
		if err = svc.addVersion(ctx, i.ID, i.Secret, userID); err != nil {
			return
		}
	}

	if err = store.UpdateVaultItem(ctx, svc.store, i); err != nil {
		return
	}

	maskVaultItem(i)
	svc.recordAction(ctx, props.setItem(i).setNew(upd), VaultActionUpdate, nil)
	return
}

func (svc vault) Delete(ctx context.Context, id uint64) (err error) {
	var (
		props = &vaultActionProps{}
		i     *types.VaultItem
	)

	defer func() {
		svc.recordAction(ctx, props.setItem(i), VaultActionDelete, err)
	}()

	i, err = store.LookupVaultItemByID(ctx, svc.store, id)
	if err != nil {
		return
	}

	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if a&vaultAccessOwner == 0 && !svc.ac.CanDeleteVaultItem(ctx, i) {
		err = VaultErrNotAllowedToManage(props.setItem(i))
		return
	}

	i.DeletedAt = now()
	return store.UpdateVaultItem(ctx, svc.store, i)
}

func validateVaultItem(i *types.VaultItem) error {
	i.Name = strings.TrimSpace(i.Name)
	i.Kind = strings.TrimSpace(i.Kind)

	switch {
	case i.Name == "":
		return errors.InvalidData("vault item needs a name")
	case len(i.Name) > vaultItemNameMaxLength:
		return errors.InvalidData("vault item name is too long (max %d)", vaultItemNameMaxLength)
	case i.Kind == "":
		return errors.InvalidData("vault item needs a kind")
	case strings.TrimSpace(i.Secret) == "":
		return errors.InvalidData("vault item needs a secret value")
	}

	return nil
}

// addVersion пишет снимок значения и подрезает старые версии.
func (svc vault) addVersion(ctx context.Context, itemID uint64, encValue string, userID uint64) error {
	v := &types.VaultItemVersion{
		ID:        nextID(),
		ItemID:    itemID,
		Value:     encValue,
		CreatedBy: userID,
		CreatedAt: *now(),
	}
	if err := store.CreateVaultItemVersion(ctx, svc.store, v); err != nil {
		return err
	}

	set, _, err := store.SearchVaultItemVersions(ctx, svc.store, types.VaultItemVersionFilter{ItemID: itemID})
	if err != nil {
		return err
	}
	if len(set) <= vaultVersionsKept {
		return nil
	}
	for _, old := range set[vaultVersionsKept:] {
		if err = store.DeleteVaultItemVersionByID(ctx, svc.store, old.ID); err != nil {
			return err
		}
	}
	return nil
}

// --- Shares ---------------------------------------------------------------

func (svc vault) ListShares(ctx context.Context, itemID uint64) (set types.VaultShareSet, err error) {
	i, err := store.LookupVaultItemByID(ctx, svc.store, itemID)
	if err != nil {
		return
	}
	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if a&vaultAccessRead == 0 {
		return nil, VaultErrNotAllowedToRead((&vaultActionProps{}).setItem(i))
	}

	sf := types.VaultShareFilter{ItemID: itemID}
	sf.Limit = 0
	set, _, err = store.SearchVaultShares(ctx, svc.store, sf)
	return
}

// SetShare создаёт или обновляет шеринг элемента. Ровно одно из
// share.UserID/share.RoleID должно быть заполнено.
func (svc vault) SetShare(ctx context.Context, itemID uint64, share *types.VaultShare) (out *types.VaultShare, err error) {
	var props = &vaultActionProps{}

	defer func() {
		if err != nil {
			svc.recordAction(ctx, props.setShare(out), VaultActionShareSet, err)
		}
	}()

	i, err := store.LookupVaultItemByID(ctx, svc.store, itemID)
	if err != nil {
		return
	}

	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if !svc.canShare(ctx, i, a) {
		err = VaultErrNotAllowedToManage((&vaultActionProps{}).setItem(i))
		return
	}

	share.ItemID = itemID
	if err = validateVaultShare(share); err != nil {
		return
	}

	// один субъект = один шеринг: ищем существующий и обновляем уровень
	sf := types.VaultShareFilter{ItemID: itemID}
	sf.Limit = 0
	existing, _, serr := store.SearchVaultShares(ctx, svc.store, sf)
	if serr != nil {
		return nil, serr
	}

	for _, e := range existing {
		if (share.UserID != 0 && e.UserID == share.UserID) || (share.RoleID != 0 && e.RoleID == share.RoleID) {
			e.Level = share.Level
			if err = store.UpdateVaultShare(ctx, svc.store, e); err != nil {
				return
			}
			out = e
			svc.recordAction(ctx, props.setItem(i).setShare(out), VaultActionShareSet, nil)
			return
		}
	}

	out = &types.VaultShare{
		ID:        nextID(),
		ItemID:    itemID,
		UserID:    share.UserID,
		RoleID:    share.RoleID,
		Level:     share.Level,
		CreatedAt: *now(),
	}
	if err = store.CreateVaultShare(ctx, svc.store, out); err != nil {
		return
	}

	svc.recordAction(ctx, props.setItem(i).setShare(out), VaultActionShareSet, nil)
	return
}

func (svc vault) RemoveShare(ctx context.Context, itemID, shareID uint64) (err error) {
	var (
		props = &vaultActionProps{}
		i     *types.VaultItem
	)

	defer func() {
		svc.recordAction(ctx, props.setItem(i).setShare(&types.VaultShare{ID: shareID, ItemID: itemID}), VaultActionShareRemove, err)
	}()

	i, err = store.LookupVaultItemByID(ctx, svc.store, itemID)
	if err != nil {
		return
	}

	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if !svc.canShare(ctx, i, a) {
		err = VaultErrNotAllowedToManage((&vaultActionProps{}).setItem(i))
		return
	}

	return store.DeleteVaultShareByID(ctx, svc.store, shareID)
}

func validateVaultShare(s *types.VaultShare) error {
	switch {
	case s.UserID != 0 && s.RoleID != 0:
		return errors.InvalidData("vault share targets a user or a role, not both")
	case s.UserID == 0 && s.RoleID == 0:
		return errors.InvalidData("vault share needs a user or a role")
	case s.Level != types.VaultShareLevelRead && s.Level != types.VaultShareLevelReveal && s.Level != types.VaultShareLevelManage:
		return errors.InvalidData("vault share level must be one of: %s, %s, %s",
			types.VaultShareLevelRead, types.VaultShareLevelReveal, types.VaultShareLevelManage)
	}
	return nil
}

// --- Versions -------------------------------------------------------------

func (svc vault) ListVersions(ctx context.Context, itemID uint64) (set types.VaultItemVersionSet, err error) {
	i, err := store.LookupVaultItemByID(ctx, svc.store, itemID)
	if err != nil {
		return
	}
	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if a&vaultAccessRead == 0 {
		return nil, VaultErrNotAllowedToRead((&vaultActionProps{}).setItem(i))
	}

	set, _, err = store.SearchVaultItemVersions(ctx, svc.store, types.VaultItemVersionFilter{ItemID: itemID})
	return
}

// RestoreVersion перешифровывает значение выбранной версии текущим ключом
// как новую версию (история не переписывается).
func (svc vault) RestoreVersion(ctx context.Context, itemID, versionID uint64) (i *types.VaultItem, err error) {
	var props = &vaultActionProps{}

	defer func() {
		if err != nil {
			svc.recordAction(ctx, props.setItem(i).setVersion(&types.VaultItemVersion{ID: versionID, ItemID: itemID}), VaultActionVersionRestore, err)
		}
	}()

	var userID uint64
	if userID, err = vaultUser(ctx); err != nil {
		return
	}

	i, err = store.LookupVaultItemByID(ctx, svc.store, itemID)
	if err != nil {
		return
	}

	var a uint32
	if a, err = svc.access(ctx, i); err != nil {
		return
	}
	if a&vaultAccessManage == 0 {
		err = VaultErrNotAllowedToManage(props.setItem(i))
		return
	}

	v, err := store.LookupVaultItemVersionByID(ctx, svc.store, versionID)
	if err != nil {
		return nil, err
	}
	if v.ItemID != itemID {
		return nil, errors.InvalidData("version does not belong to this vault item")
	}

	var plain string
	if plain, err = secrets.DecryptVault(itemID, v.Value); err != nil {
		return
	}
	if i.Secret, err = secrets.EncryptVault(itemID, plain); err != nil {
		return
	}
	i.UpdatedAt = now()

	if err = svc.addVersion(ctx, itemID, i.Secret, userID); err != nil {
		return
	}
	if err = store.UpdateVaultItem(ctx, svc.store, i); err != nil {
		return
	}

	maskVaultItem(i)
	svc.recordAction(ctx, props.setItem(i).setVersion(v), VaultActionVersionRestore, nil)
	return
}

// --- Key rotation ---------------------------------------------------------

// Reencrypt перешифровывает все значения и версии текущим (первым) ключом.
// Процедура ротации: перезапустить сервер с новым ключом первым в
// SECRET_FIELD_KEYS (старые — после него), затем вызвать этот метод.
func (svc vault) Reencrypt(ctx context.Context) (count uint64, err error) {
	var props = &vaultActionProps{}

	defer func() {
		svc.recordAction(ctx, props.setCount(count), VaultActionKeysRotate, err)
	}()

	if !svc.ac.CanRotateVaultKeys(ctx) {
		return 0, VaultErrNotAllowedToRotateKeys()
	}

	// StateInclusive: перешифровываем в том числе удалённые элементы —
	// мало ли, кто-то их потом восстановит
	rf := types.VaultItemFilter{Deleted: filter.StateInclusive}
	rf.Limit = 0
	items, _, err := store.SearchVaultItems(ctx, svc.store, rf)
	if err != nil {
		return
	}

	for _, i := range items {
		var plain string

		if i.Secret != "" {
			if plain, err = secrets.DecryptVault(i.ID, i.Secret); err != nil {
				return
			}
			if i.Secret, err = secrets.EncryptVault(i.ID, plain); err != nil {
				return
			}
			if err = store.UpdateVaultItem(ctx, svc.store, i); err != nil {
				return
			}
			count++
		}

		versions, _, err := store.SearchVaultItemVersions(ctx, svc.store, types.VaultItemVersionFilter{ItemID: i.ID})
		if err != nil {
			return count, err
		}
		for _, v := range versions {
			if v.Value == "" {
				continue
			}
			if plain, err = secrets.DecryptVault(i.ID, v.Value); err != nil {
				return count, err
			}
			if v.Value, err = secrets.EncryptVault(i.ID, plain); err != nil {
				return count, err
			}
			if err = store.UpdateVaultItemVersion(ctx, svc.store, v); err != nil {
				return count, err
			}
			count++
		}
	}

	return
}

// --- helpers ---------------------------------------------------------------

func vaultItemTime(i *types.VaultItem) (t time.Time) {
	if i.UpdatedAt != nil {
		return *i.UpdatedAt
	}
	return i.CreatedAt
}

// filterStateLive: нулевое значение фильтра = «только живые».
func filterStateLive(s filter.State) filter.State {
	if s == 0 {
		return filter.StateExcluded
	}
	return s
}
