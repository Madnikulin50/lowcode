package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"testing"

	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// makeVaultTestStore поднимает in-memory sqlite store со всеми таблицами.
func makeVaultTestStore(t *testing.T) store.Storer {
	t.Helper()

	s, err := sqlite.ConnectInMemory(context.Background())
	require.NoError(t, err)
	require.NoError(t, store.Upgrade(context.Background(), zap.NewNop(), s))
	return s
}

func vaultTestUserCtx(ctx context.Context, id uint64, roles ...uint64) context.Context {
	u := &systemType.User{ID: id}
	u.SetRoles(roles...)
	return intAuth.SetIdentityToContext(ctx, u)
}

func TestVault(t *testing.T) {
	var (
		ctx = context.Background()
		req = require.New(t)

		ownerID uint64 = 1001
		otherID uint64 = 1002
		roleID  uint64 = 555
	)

	// два ключа: [0] — текущий, [1] — «старый» для проверки ротации
	keyA := secretsTestKey(t)
	keyB := secretsTestKey(t)
	req.NoError(secrets.SetKeysForTest([]string{keyA, keyB}))
	defer secrets.SetKeysForTest(nil)

	s := makeVaultTestStore(t)

	acRBAC := rbac.NewService(zap.NewNop(), nil)
	svc := &vault{
		store:     s,
		ac:        &accessControl{rbac: acRBAC},
		actionlog: nil,
	}

	ownerCtx := vaultTestUserCtx(ctx, ownerID)
	otherCtx := vaultTestUserCtx(ctx, otherID)

	// --- create: значение уходит маской, в БД — шифротекст
	item, err := svc.Create(ownerCtx, &systemType.VaultItem{
		Kind:   "password",
		Name:   "prod db",
		Secret: "s3cr3t-value",
	})
	req.NoError(err)
	req.NotZero(item.ID)
	req.Equal(secrets.Mask, item.Secret)

	stored, err := store.LookupVaultItemByID(ctx, s, item.ID)
	req.NoError(err)
	req.True(secrets.IsEncrypted(stored.Secret), "stored value must be ciphertext")
	req.NotContains(stored.Secret, "s3cr3t-value")

	// --- list: владелец видит, посторонний — нет
	set, _, err := svc.List(ownerCtx, systemType.VaultItemFilter{})
	req.NoError(err)
	req.Len(set, 1)

	set, _, err = svc.List(otherCtx, systemType.VaultItemFilter{})
	req.NoError(err)
	req.Empty(set)

	// --- reveal: владелец — да, посторонний — нет (до шеринга)
	secret, err := svc.Reveal(ownerCtx, item.ID)
	req.NoError(err)
	req.Equal("s3cr3t-value", secret)

	_, err = svc.Reveal(otherCtx, item.ID)
	req.Error(err)

	// --- share read: появляется в списках, reveal по-прежнему закрыт
	_, err = svc.SetShare(ownerCtx, item.ID, &systemType.VaultShare{
		UserID: otherID,
		Level:  systemType.VaultShareLevelRead,
	})
	req.NoError(err)

	set, _, err = svc.List(otherCtx, systemType.VaultItemFilter{})
	req.NoError(err)
	req.Len(set, 1)

	_, err = svc.Reveal(otherCtx, item.ID)
	req.Error(err)

	// --- share upgrade до reveal: теперь можно читать значение
	_, err = svc.SetShare(ownerCtx, item.ID, &systemType.VaultShare{
		UserID: otherID,
		Level:  systemType.VaultShareLevelReveal,
	})
	req.NoError(err)

	secret, err = svc.Reveal(otherCtx, item.ID)
	req.NoError(err)
	req.Equal("s3cr3t-value", secret)

	// --- manage: другой пользователь меняет значение → новая версия
	_, err = svc.SetShare(ownerCtx, item.ID, &systemType.VaultShare{
		UserID: otherID,
		Level:  systemType.VaultShareLevelManage,
	})
	req.NoError(err)

	upd, err := svc.Update(otherCtx, &systemType.VaultItem{
		ID:     item.ID,
		Kind:   "password",
		Name:   "prod db",
		Secret: "rotated-value",
	})
	req.NoError(err)
	req.Equal(secrets.Mask, upd.Secret)

	versions, err := svc.ListVersions(ownerCtx, item.ID)
	req.NoError(err)
	req.Len(versions, 2, "create + one update")

	// --- restore первой версии: значение снова исходное
	restored, err := svc.RestoreVersion(ownerCtx, item.ID, versions[len(versions)-1].ID)
	req.NoError(err)
	req.Equal(secrets.Mask, restored.Secret)

	secret, err = svc.Reveal(ownerCtx, item.ID)
	req.NoError(err)
	req.Equal("s3cr3t-value", secret)

	// --- удаление: не-владелец (даже с manage) не может удалить
	err = svc.Delete(otherCtx, item.ID)
	req.Error(err)

	err = svc.Delete(ownerCtx, item.ID)
	req.NoError(err)

	set, _, err = svc.List(ownerCtx, systemType.VaultItemFilter{})
	req.NoError(err)
	req.Empty(set, "soft-deleted item must not be listed")

	// --- RBAC wildcard read: роль видит всё
	otherCtxRole := vaultTestUserCtx(ctx, otherID, roleID)
	acRBAC.UpdateRoles(rbac.CommonRole.Make(roleID, "vault-readers"))
	req.NoError(acRBAC.Grant(ctx,
		rbac.AllowRule(roleID, systemType.VaultItemRbacResource(0), "read"),
	))

	item2, err := svc.Create(ownerCtx, &systemType.VaultItem{
		Kind:   "token",
		Name:   "ci token",
		Secret: "tok",
	})
	req.NoError(err)

	set, _, err = svc.List(otherCtxRole, systemType.VaultItemFilter{})
	req.NoError(err)
	req.Len(set, 1)
	req.Equal(item2.ID, set[0].ID)

	// --- ротация ключей: перешифровка под новый набор ключей
	// owner'у выдаём право keys.rotate через его роль
	ownerRoleID := uint64(777)
	ownerCtx = vaultTestUserCtx(ctx, ownerID, ownerRoleID)
	acRBAC.UpdateRoles(rbac.CommonRole.Make(ownerRoleID, "vault-key-rotators"))
	req.NoError(acRBAC.Grant(ctx,
		rbac.AllowRule(ownerRoleID, systemType.VaultItemRbacResource(0), "keys.rotate"),
	))

	keyC := secretsTestKey(t)
	req.NoError(secrets.SetKeysForTest([]string{keyC, keyA, keyB}))

	// item (удалён: значение + 3 версии) и item2 (значение + 1 версия)
	// = 6 шифротекстов всего
	n, err := svc.Reencrypt(ownerCtx)
	req.NoError(err)
	req.Equal(uint64(6), n)

	// старые ключи убираем совсем: расшифровка только ключом C
	req.NoError(secrets.SetKeysForTest([]string{keyC}))
	secret, err = svc.Reveal(ownerCtx, item2.ID)
	req.NoError(err)
	req.Equal("tok", secret)
}

// secretsTestKey — случайный base64-ключ 32 байта.
func secretsTestKey(t *testing.T) string {
	t.Helper()
	k := make([]byte, 32)
	_, err := rand.Read(k)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(k)
}
