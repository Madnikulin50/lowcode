package service

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/dal"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type allowAllDalConnAC struct{}

func (allowAllDalConnAC) CanGrant(context.Context) bool                { return true }
func (allowAllDalConnAC) CanSearchDalConnections(context.Context) bool { return true }
func (allowAllDalConnAC) CanCreateDalConnection(context.Context) bool  { return true }
func (allowAllDalConnAC) CanReadDalConnection(context.Context, *types.DalConnection) bool {
	return true
}
func (allowAllDalConnAC) CanUpdateDalConnection(context.Context, *types.DalConnection) bool {
	return true
}
func (allowAllDalConnAC) CanDeleteDalConnection(context.Context, *types.DalConnection) bool {
	return true
}
func (allowAllDalConnAC) CanManageDalConfigOnDalConnection(context.Context, *types.DalConnection) bool {
	return true
}

type captureDalManager struct {
	last *dal.ConnectionWrap
}

func (m *captureDalManager) ReplaceConnection(_ context.Context, cw *dal.ConnectionWrap, _ bool) error {
	m.last = cw
	return nil
}
func (m *captureDalManager) RemoveConnection(context.Context, uint64) error { return nil }
func (m *captureDalManager) SearchConnectionIssues(uint64) []dal.Issue      { return nil }

func randomSecretKey(t *testing.T) string {
	t.Helper()
	b := make([]byte, 32)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return base64.StdEncoding.EncodeToString(b)
}

func newDalConnFixture(t *testing.T) (*dalConnection, store.Storer) {
	t.Helper()
	s, err := sqlite.ConnectInMemory(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() {
		if rs, ok := s.(*rdbms.Store); ok && rs.DB != nil {
			if closer, ok := rs.DB.(interface{ Close() error }); ok {
				_ = closer.Close()
			}
		}
	})
	require.NoError(t, store.Upgrade(context.Background(), zap.NewNop(), s))
	return &dalConnection{
		store: s,
		ac:    allowAllDalConnAC{},
		dal:   &captureDalManager{},
	}, s
}

var connFixtureSeq atomic.Uint64

func nextConnFixtureSeq() uint64 { return connFixtureSeq.Add(1) }

func chConnFixture(dsn string, handle ...string) *types.DalConnection {
	h := "syslog-clickhouse"
	if len(handle) > 0 {
		h = handle[0]
	}
	// in-memory sqlite uses a shared cache, so rows from other tests may still be around
	h += "-" + strconv.FormatUint(nextConnFixtureSeq(), 10)
	return &types.DalConnection{
		Handle: h,
		Type:   types.DalConnectionResourceType,
		Meta:   types.ConnectionMeta{Name: "Syslog ClickHouse"},
		Config: types.ConnectionConfig{
			DAL: &types.ConnectionConfigDAL{
				Type:   "corteza::dal:connection:dsn",
				Params: map[string]any{"dsn": dsn},
			},
		},
	}
}

func storedDSN(t *testing.T, s store.Storer, id uint64) string {
	t.Helper()
	row, err := store.LookupDalConnectionByID(context.Background(), s, id)
	require.NoError(t, err)
	require.NotNil(t, row.Config.DAL)
	dsn, ok := row.Config.DAL.Params["dsn"].(string)
	require.True(t, ok)
	return dsn
}

func TestDalConnectionDSNEncryptedAtRest(t *testing.T) {
	req := require.New(t)
	req.NoError(secrets.SetKeysForTest([]string{randomSecretKey(t)}))
	defer secrets.SetKeysForTest(nil)

	ctx := context.Background()
	svc, s := newDalConnFixture(t)
	plain := "clickhouse://default:topsecret@clickhouse:9000/syslog?dial_timeout=5s"

	created, err := svc.Create(ctx, chConnFixture(plain))
	req.NoError(err)
	req.NotNil(created)

	raw := storedDSN(t, s, created.ID)
	req.NotEqual(plain, raw)
	req.NotContains(raw, "topsecret")
	req.True(secrets.IsEncrypted(mustPassword(t, raw)))

	dec, err := secrets.DecryptDalConnectionDSN(created.ID, raw)
	req.NoError(err)
	req.Equal(plain, dec)

	// Повторное обновление с замаскированным DSN из REST сохраняет старый пароль
	masked := secrets.MaskDalConnectionDSN(plain)
	upd := chConnFixture(masked)
	upd.ID = created.ID
	upd.UpdatedAt = created.UpdatedAt
	_, err = svc.Update(ctx, upd)
	req.NoError(err)

	rawAfter := storedDSN(t, s, created.ID)
	decAfter, err := secrets.DecryptDalConnectionDSN(created.ID, rawAfter)
	req.NoError(err)
	req.Equal(plain, decAfter)

	// Перезагрузка подключений расшифровывает DSN без ошибок
	req.NoError(svc.ReloadConnections(ctx))
}

func TestDalConnectionDSNRequiresKeysAndMigratesLegacy(t *testing.T) {
	req := require.New(t)
	svc, s := newDalConnFixture(t)
	ctx := context.Background()
	plain := "clickhouse://default:legacypw@clickhouse:9000/syslog"

	req.NoError(secrets.SetKeysForTest(nil))
	_, err := svc.Create(ctx, chConnFixture(plain, "syslog-legacy"))
	req.Error(err, "password DSN without SECRET_FIELD_KEY must be rejected")

	req.NoError(secrets.SetKeysForTest([]string{randomSecretKey(t)}))
	defer secrets.SetKeysForTest(nil)

	legacy := chConnFixture(plain, "syslog-legacy")
	legacy.ID = 777
	legacy.CreatedAt = *now()
	req.NoError(store.CreateDalConnection(ctx, s, legacy))
	req.Contains(storedDSN(t, s, 777), "legacypw")

	loaded, err := svc.FindByID(ctx, 777)
	req.NoError(err)
	upd := chConnFixture("clickhouse://default:" + secrets.Mask + "@clickhouse:9000/syslog")
	upd.ID = loaded.ID
	upd.UpdatedAt = loaded.UpdatedAt
	_, err = svc.Update(ctx, upd)
	req.NoError(err)

	raw := storedDSN(t, s, 777)
	req.NotContains(raw, "legacypw")
	req.False(strings.Contains(raw, secrets.Mask))
	dec, err := secrets.DecryptDalConnectionDSN(777, raw)
	req.NoError(err)
	req.Equal(plain, dec)
}

func TestDalConnectionReloadSkipsUndecryptableWithoutFailing(t *testing.T) {
	req := require.New(t)
	key := randomSecretKey(t)
	req.NoError(secrets.SetKeysForTest([]string{key}))
	defer secrets.SetKeysForTest(nil)

	ctx := context.Background()
	svc, s := newDalConnFixture(t)
	created, err := svc.Create(ctx, chConnFixture("clickhouse://default:topsecret@clickhouse:9000/syslog"))
	req.NoError(err)

	// Другой процесс (например, GoLand без SECRET_FIELD_KEY) стартует на той же БД
	req.NoError(secrets.SetKeysForTest(nil))
	mgr := &captureDalManager{}
	svc.dal = mgr
	req.NoError(svc.ReloadConnections(ctx))
	req.Nil(mgr.last, "undecryptable connection must not be registered with encrypted DSN")

	// Пароль в БД остаётся зашифрованным (никакого fallback в plaintext)
	req.True(secrets.IsEncrypted(mustPassword(t, storedDSN(t, s, created.ID))))

	// После возврата правильного ключа подключение снова загружается
	req.NoError(secrets.SetKeysForTest([]string{key}))
	req.NoError(svc.ReloadConnections(ctx))
	req.NotNil(mgr.last)
}

func mustPassword(t *testing.T, dsn string) string {
	t.Helper()
	masked := secrets.MaskDalConnectionDSN(dsn)
	require.NotEqual(t, dsn, masked)
	// выделяем зашифрованный пароль из URL
	for _, part := range strings.Split(dsn, "@") {
		if idx := strings.LastIndex(part, ":"); idx >= 0 && strings.Contains(part, "enc1.") {
			return part[idx+1:]
		}
	}
	return ""
}
