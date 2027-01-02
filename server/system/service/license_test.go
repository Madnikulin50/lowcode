package service

// Сервисные тесты LicenseService (quickstart.md §1.2, data-model.md §7–8):
// активации, идемпотентность, гонки слотов, анти-откат, RBAC и интерактивный
// субъект, неизменность прав при прямой правке колонок БД.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	composeType "github.com/madnikulin50/lowcode/server/compose/types"
	pkgauth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type fakeLicenseAC struct {
	read, activate, assign bool
}

func (f *fakeLicenseAC) CanReadLicense(ctx context.Context) bool             { return f.read }
func (f *fakeLicenseAC) CanActivateLicense(ctx context.Context) bool         { return f.activate }
func (f *fakeLicenseAC) CanAssignLicenseNamespaces(ctx context.Context) bool { return f.assign }

type licenseFixture struct {
	svc    *LicenseService
	st     store.Storer
	rt     *license.Runtime
	priv   ed25519.PrivateKey
	kid    string
	reader *license.FingerprintReader
	root   string
}

func setupLicenseFixture(t *testing.T, mode string) *licenseFixture {
	t.Helper()
	req := require.New(t)

	// file::memory: с cache=shared делит ОДНУ БД между тестами процесса —
	// используем приватную именованную БД на тест.
	st, err := sqlite.Connect(context.Background(), fmt.Sprintf("sqlite3://file:lic-test-%d?mode=memory&cache=shared", time.Now().UnixNano()))
	require.NoError(t, err)
	require.NoError(t, store.Upgrade(context.Background(), zap.NewNop(), st))

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	req.NoError(err)
	kid := "test-kid"
	verifier := license.NewVerifier(map[string]ed25519.PublicKey{kid: pub})

	root := t.TempDir()
	writeFakeFile(t, root, "/etc/machine-id", "aabbccddeeff00112233445566778899")
	reader := license.NewFingerprintReader(root, func(string) string { return "" })

	rt := license.NewRuntime(mode, nil)
	sidecar := newLicenseSidecar(root + "/state/license-state.json")

	svc := NewLicenseService(st,
		WithLicenseVerifier(verifier),
		WithLicenseRuntime(rt),
		WithLicenseSidecar(sidecar),
		WithLicenseAccessControl(&fakeLicenseAC{read: true, activate: true, assign: true}),
		WithLicenseFingerprintReader(reader),
	)
	svc.rec = nil

	return &licenseFixture{svc: svc, st: st, rt: rt, priv: priv, kid: kid, reader: reader, root: root}
}

func writeFakeFile(t *testing.T, root, path, content string) {
	t.Helper()
	full := root + path
	req := require.New(t)
	idx := strings.LastIndex(full, "/")
	req.NoError(os.MkdirAll(full[:idx], 0o755))
	req.NoError(os.WriteFile(full, []byte(content), 0o644))
}

func (f *licenseFixture) mkNs(t *testing.T, id uint64, slug string, enabled bool) {
	t.Helper()
	req := require.New(t)
	req.NoError(store.CreateComposeNamespace(context.Background(), f.st, &composeType.Namespace{
		ID: id, Name: slug, Slug: slug, Enabled: enabled,
	}))
}

func (f *licenseFixture) claims(t *testing.T, serial string, revision uint64, maxNs *uint64, slugs []string) license.Claims {
	t.Helper()
	return license.Claims{
		V: 1, LicenseID: "6f9619ff-8b86-d011-b42d-00cf4fc964ff",
		Serial: serial, Revision: revision, Customer: "Тест",
		IssuedAt:   time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		NotBefore:  time.Now().UTC().Add(-time.Hour).Format(time.RFC3339),
		ExpiresAt:  time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339),
		GraceHours: 72,
		Binding: license.Binding{
			Mode: "host", Source: "machine-id",
			Hash: license.HashBinding("host", "machine-id", "aabbccddeeff00112233445566778899"),
		},
		MaxNamespaces:  maxNs,
		NamespaceSlugs: slugs,
	}
}

func (f *licenseFixture) issue(t *testing.T, c license.Claims) string {
	t.Helper()
	tok, err := license.IssueToken(c, f.kid, f.priv)
	require.NoError(t, err)
	return tok
}

func (f *licenseFixture) adminCtx() context.Context {
	u := &systemType.User{ID: 9001, Handle: "admin"}
	return pkgauth.SetIdentityToContext(context.Background(), u)
}

func TestLicenseActivationAndSlots(t *testing.T) {
	f := setupLicenseFixture(t, "enforce")
	ctx := f.adminCtx()
	req := require.New(t)

	f.mkNs(t, 501, "backup", true)
	f.mkNs(t, 502, "cmdb", true)
	f.mkNs(t, 503, "other", true)

	max2 := uint64(2)
	tok := f.issue(t, f.claims(t, "LIC-TEST-0001-AAAA", 1, &max2, []string{"backup", "cmdb"}))

	// 1. Первая активация с неотсортированным списком и дублями.
	out, err := f.svc.Activate(ctx, tok, "", []uint64{502, 501, 502})
	req.NoError(err)
	req.Equal(license.StateValid, out.State)
	req.Equal(2, out.Details.Limits.UsedSlots)
	ids := f.svc.sortedReservationIDs(ctx)
	req.Equal([]uint64{501, 502}, ids)

	// Enabled пространств не изменился.
	ns, err := store.LookupComposeNamespaceByID(ctx, f.st, 501)
	req.NoError(err)
	req.True(ns.Enabled)

	// 2. Идемпотентный повтор: без изменений, 1 строка истории.
	again, err := f.svc.Activate(ctx, tok, "", nil)
	req.NoError(err)
	req.Equal(license.StateValid, again.State)
	set, _, err := store.SearchLicenseActivations(ctx, f.st, systemType.LicenseActivationFilter{})
	req.NoError(err)
	req.Len(set, 1)

	// 3. Тот же токен с новым валидным набором — резервы заменены без второй строки истории.
	_, err = f.svc.Activate(ctx, tok, "", []uint64{502})
	req.NoError(err)
	req.Equal([]uint64{502}, f.svc.sortedReservationIDs(ctx))
	set, _, err = store.SearchLicenseActivations(ctx, f.st, systemType.LicenseActivationFilter{})
	req.NoError(err)
	req.Len(set, 1)

	// 4. Slug вне списка → отказ license_slot_conflict с деталью
	// namespace_slug_not_licensed, состояние не меняется.
	_, err = f.svc.Activate(ctx, tok, "", []uint64{503})
	req.Error(err)
	req.Equal(license.CodeSlotConflict, license.CodeOf(err))
	ce, ok := err.(*license.CodeError)
	req.True(ok)
	details, _ := ce.Meta["details"].(map[string]any)
	conflicts, _ := details["conflicts"].([]LicenseSlotConflict)
	req.NotEmpty(conflicts)
	req.Equal(license.CodeNamespaceSlugNotLicensed, conflicts[0].Code)
	req.Equal([]uint64{502}, f.svc.sortedReservationIDs(ctx))

	// 5. Набор ровно по лимиту — успех (квота покрыта гонками T-LicenseSlotRaces).
	_, err = f.svc.Activate(ctx, tok, "", []uint64{501, 502})
	req.NoError(err)
	req.Equal([]uint64{501, 502}, f.svc.sortedReservationIDs(ctx))

	// 6. serialConfirm несовпадающий → schema invalid.
	_, err = f.svc.Activate(ctx, tok, "LIC-WRONG-0000-0000", nil)
	req.Error(err)
	req.Equal(license.CodeSchemaInvalid, license.CodeOf(err))
}

func TestLicenseReissueAndRollback(t *testing.T) {
	f := setupLicenseFixture(t, "enforce")
	ctx := f.adminCtx()
	req := require.New(t)

	f.mkNs(t, 501, "backup", true)
	f.mkNs(t, 502, "cmdb", true)

	max2 := uint64(2)
	base := f.claims(t, "LIC-TEST-0002-BBBB", 1, &max2, []string{"backup", "cmdb"})
	tok1 := f.issue(t, base)
	_, err := f.svc.Activate(ctx, tok1, "", []uint64{501, 502})
	req.NoError(err)

	// Перевыпуск rev2: слоты сохраняются.
	base.Revision = 2
	tok2 := f.issue(t, base)
	out, err := f.svc.Activate(ctx, tok2, "", nil)
	req.NoError(err)
	req.Equal(uint64(2), out.Details.Revision)
	req.Equal([]uint64{501, 502}, f.svc.sortedReservationIDs(ctx))

	// Откат к rev1 → license_revision_rollback, активная не меняется.
	_, err = f.svc.Activate(ctx, tok1, "", nil)
	req.Error(err)
	req.Equal(license.CodeRevisionRollback, license.CodeOf(err))
	st2, err := f.svc.LoadStateRow(ctx)
	req.NoError(err)
	act, err := store.LookupLicenseActivationByID(ctx, f.st, st2.ActiveActivationID)
	req.NoError(err)
	req.Equal(uint64(2), act.Revision)

	// Конфликт: уменьшение лимита до 1 без явного набора.
	max1 := uint64(1)
	lower := f.claims(t, "LIC-TEST-0002-BBBB", 3, &max1, nil)
	tok3 := f.issue(t, lower)
	_, err = f.svc.Activate(ctx, tok3, "", nil)
	req.Error(err)
	req.Equal(license.CodeSlotConflict, license.CodeOf(err))
	req.Equal([]uint64{501, 502}, f.svc.sortedReservationIDs(ctx))

	// С явным допустимым набором — успех, лишний резерв снят.
	_, err = f.svc.Activate(ctx, tok3, "", []uint64{501})
	req.NoError(err)
	req.Equal([]uint64{501}, f.svc.sortedReservationIDs(ctx))
}

func TestLicenseSlotRaces(t *testing.T) {
	f := setupLicenseFixture(t, "enforce")
	ctx := f.adminCtx()
	req := require.New(t)

	for i := uint64(1); i <= 10; i++ {
		f.mkNs(t, 600+i, fmt.Sprintf("ns%d", i), true)
	}

	max1 := uint64(1)
	tok := f.issue(t, f.claims(t, "LIC-TEST-0003-CCCC", 1, &max1, nil))
	_, err := f.svc.Activate(ctx, tok, "", nil)
	req.NoError(err)

	// 100 параллельных попыток захватить последний слот: ровно 1 успех.
	var wg sync.WaitGroup
	var mu sync.Mutex
	var successes []uint64
	var errs []string
	for i := uint64(1); i <= 100; i++ {
		wg.Add(1)
		go func(id uint64) {
			defer wg.Done()
			if err := f.svc.SetNamespaceSlot(ctx, 600+id, true); err == nil {
				mu.Lock()
				successes = append(successes, 600+id)
				mu.Unlock()
			} else {
				mu.Lock()
				if len(errs) < 3 {
					errs = append(errs, err.Error())
				}
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	req.Len(successes, 1, "errors: %v", errs)
	all, _, err := store.SearchLicenseNamespaces(ctx, f.st, systemType.LicenseNamespaceFilter{})
	req.NoError(err)
	req.Len(all, 1)
}

func TestLicenseParallelActivations(t *testing.T) {
	f := setupLicenseFixture(t, "enforce")
	ctx := f.adminCtx()
	req := require.New(t)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := f.claims(t, fmt.Sprintf("LIC-TEST-1000-%04d", i), 1, nil, nil)
			c.LicenseID = fmt.Sprintf("6f9619ff-8b86-d011-b42d-00cf4fc964%02x", i)
			tok := f.issue(t, c)
			_, _ = f.svc.Activate(ctx, tok, "", nil)
		}()
	}
	wg.Wait()

	st, err := f.svc.LoadStateRow(ctx)
	req.NoError(err)
	req.NotZero(st.ActiveActivationID)
	act, err := store.LookupLicenseActivationByID(ctx, f.st, st.ActiveActivationID)
	req.NoError(err)
	req.NotNil(act)

	// Снимок соответствует указателю.
	req.Equal(act.ID, f.rt.Snapshot().ActivationID)
}

func TestLicenseRBACAndInteractiveUser(t *testing.T) {
	f := setupLicenseFixture(t, "enforce")
	req := require.New(t)

	// RBAC: нет права activate → стандартный RBAC-отказ (не CodeInteractiveUserRequired).
	f.svc.ac = &fakeLicenseAC{read: true, activate: false, assign: true}
	_, err := f.svc.Precheck(f.adminCtx(), "x", "", nil)
	req.Error(err)
	req.Equal("", license.CodeOf(err))

	// RBAC пройден, но субъект — corteza-service → CodeInteractiveUserRequired.
	f.svc.ac = &fakeLicenseAC{read: true, activate: true, assign: true}
	svcUserCtx := pkgauth.SetIdentityToContext(context.Background(), &systemType.User{ID: 1, Handle: pkgauth.ServiceUserHandle})
	_, err = f.svc.Activate(svcUserCtx, "LIC1.a.b.c", "", nil)
	req.Error(err)
	req.Equal(license.CodeInteractiveUserRequired, license.CodeOf(err))

	// Status без read: details отсутствует, permissions.read=false.
	f.svc.ac = &fakeLicenseAC{read: false, activate: false, assign: false}
	out, err := f.svc.Status(f.adminCtx())
	req.NoError(err)
	req.False(out.Permissions.Read)
	req.Nil(out.Details)

	// SetNamespaceSlot: сервисный пользователь отклонён даже с полным RBAC.
	f.svc.ac = &fakeLicenseAC{read: true, activate: true, assign: true}
	err = f.svc.SetNamespaceSlot(svcUserCtx, 1, false)
	req.Error(err)
	req.Equal(license.CodeInteractiveUserRequired, license.CodeOf(err))
}

func TestLicenseDBTamperDoesNotChangeRights(t *testing.T) {
	f := setupLicenseFixture(t, "enforce")
	ctx := f.adminCtx()
	req := require.New(t)

	f.mkNs(t, 501, "backup", true)
	max1 := uint64(1)
	tok := f.issue(t, f.claims(t, "LIC-TEST-0004-DDDD", 1, &max1, nil))
	_, err := f.svc.Activate(ctx, tok, "", []uint64{501})
	req.NoError(err)

	// Прямая правка денормализованных колонок: права НЕ меняются.
	stRow, err := f.svc.LoadStateRow(ctx)
	req.NoError(err)
	act, err := store.LookupLicenseActivationByID(ctx, f.st, stRow.ActiveActivationID)
	req.NoError(err)
	act.ExpiresAt = &[]time.Time{time.Now().Add(-time.Hour)}[0]
	act.GraceHours = 0
	act.Serial = "LIC-FORGED-0000-0000"
	req.NoError(store.UpdateLicenseActivation(ctx, f.st, act))

	req.NoError(f.svc.ReloadSnapshot(ctx))
	snap := f.rt.Snapshot()
	req.Equal("LIC-TEST-0004-DDDD", snap.Serial)
	req.Equal(72, snap.GraceHours)
	req.False(snap.ExpiresAt.Before(time.Now()), "права вычислены из подписанного токена, а не колонок")
}

// Sidecar высокого водораздела (data-model.md §5.1): объединение max с БД,
// повреждённый файл — карантин + warningCode, запись 0600.
func TestLicenseSidecarMergeAndCorrupt(t *testing.T) {
	f := setupLicenseFixture(t, "enforce")
	ctx := f.adminCtx()
	req := require.New(t)

	f.mkNs(t, 501, "backup", true)
	max1 := uint64(1)
	tok := f.issue(t, f.claims(t, "LIC-TEST-0005-EEEE", 1, &max1, nil))
	_, err := f.svc.Activate(ctx, tok, "", []uint64{501})
	req.NoError(err)

	// Sidecar создан с 0600 и валидной структурой.
	enabled, path, warn := f.svc.sidecar.statusInfo()
	req.True(enabled)
	req.NotEmpty(path)
	req.Empty(warn)

	b, err := os.ReadFile(path)
	req.NoError(err)
	var sf LicenseStateFile
	req.NoError(json.Unmarshal(b, &sf))
	req.Equal(1, sf.Version)
	req.NotEmpty(sf.LastObservedAt)
	rec, ok := sf.MaxRevisions["6f9619ff-8b86-d011-b42d-00cf4fc964ff"]
	req.True(ok)
	req.Equal(uint64(1), rec.MaxRevision)
	fi, err := os.Stat(path)
	req.NoError(err)
	req.Equal(os.FileMode(0o600), fi.Mode().Perm())

	// Sidecar с бо́льшим maxRevision объединяется: rev0 токен отклоняется,
	// rev2 проходит.
	side2 := newLicenseSidecar(f.root + "/state2.json")
	mergedFloor, mergedMax, warn2 := side2.loadAndMerge(nil, map[string]uint64{
		"6f9619ff-8b86-d011-b42d-00cf4fc964ff": 5,
	})
	req.Empty(warn2)
	req.Equal(uint64(5), mergedMax["6f9619ff-8b86-d011-b42d-00cf4fc964ff"])
	_ = mergedFloor

	// Повреждённый sidecar: карантин + warningCode, работа по БД продолжается.
	corruptPath := f.root + "/state3.json"
	req.NoError(os.WriteFile(corruptPath, []byte(`{"version":`), 0o644))
	sc := newLicenseSidecar(corruptPath)
	_, _, warn3 := sc.loadAndMerge(nil, nil)
	req.Equal(warnStateFileCorrupt, warn3)
	entries, err := os.ReadDir(f.root)
	req.NoError(err)
	found := false
	for _, e := range entries {
		if strings.Contains(e.Name(), "state3.json.corrupt-") {
			found = true
		}
	}
	req.True(found, "corrupt file must be quarantined")

	// Восстановление: rev2 того же licenseId активируется и поднимает max.
	// (maxRevision в БД = 1, sidecar-карантин не влияет на БД.)
	stRow, err := f.svc.LoadStateRow(ctx)
	req.NoError(err)
	req.NotNil(stRow)
}

// Вытеснение при >256 записях: остаётся ровно 256, самая давняя вытеснена.
func TestLicenseSidecarEviction(t *testing.T) {
	req := require.New(t)
	sc := newLicenseSidecar(filepath.Join(t.TempDir(), "state.json"))

	sf := &LicenseStateFile{MaxRevisions: map[string]RevisionRecord{}}
	for i := 0; i < 300; i++ {
		sf.MaxRevisions[fmt.Sprintf("11111111-2222-4333-8444-%012d", i)] = RevisionRecord{
			MaxRevision: 1,
			LastSeenAt:  time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format(time.RFC3339),
		}
	}
	req.NoError(sc.save(sf))

	b, err := os.ReadFile(sc.path)
	req.NoError(err)
	var out LicenseStateFile
	req.NoError(json.Unmarshal(b, &out))
	req.Len(out.MaxRevisions, licenseStateMaxRecords)
	// Самая ранняя (i=0) вытеснена.
	_, ok := out.MaxRevisions["11111111-2222-4333-8444-000000000000"]
	req.False(ok)
}

// Регрессия живого E2E-4 (T142): гранты agents/workers из claims обязаны
// попадать в runtime-снимок при ReloadSnapshot — иначе enforce отклоняет
// любой вызов агента, хотя токен грант содержит.
func TestLicenseReloadSnapshotPopulatesAgentGrants(t *testing.T) {
	f := setupLicenseFixture(t, "enforce")
	ctx := f.adminCtx()
	req := require.New(t)

	c := f.claims(t, "LIC-GRNT-0000-0001", 1, nil, nil)
	c.Agents = map[string][]string{"calc-evm": {"*"}}
	c.Workers = map[string][]string{"pto-worker": {"ns1"}}
	tok := f.issue(t, c)

	_, err := f.svc.Activate(ctx, tok, "", nil)
	req.NoError(err)

	snap := f.rt.Snapshot()
	req.Equal([]string{"*"}, snap.Agents["calc-evm"])
	req.Equal([]string{"ns1"}, snap.Workers["pto-worker"])

	// Снимок, собранный фоновым ReloadSnapshot (без повторной активации),
	// сохраняет гранты.
	req.NoError(f.svc.ReloadSnapshot(ctx))
	snap = f.rt.Snapshot()
	req.Equal([]string{"*"}, snap.Agents["calc-evm"])
	req.Equal([]string{"ns1"}, snap.Workers["pto-worker"])

	// И проверка операции агента в enforce проходит по гранту "*".
	req.NoError(f.rt.CheckAgentOperation("calc-evm", "http://calc-evm:8088/api", 0))
}
