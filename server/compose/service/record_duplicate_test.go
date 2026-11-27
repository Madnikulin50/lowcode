package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strconv"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/dal"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/pkg/recordcache"
	"github.com/madnikulin50/lowcode/server/pkg/revisions"
	"github.com/madnikulin50/lowcode/server/pkg/secrets"
	"github.com/madnikulin50/lowcode/server/store"
	sysService "github.com/madnikulin50/lowcode/server/system/service"
	sysTypes "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// stubAttachmentService — in-memory AttachmentService для тестов дублирования:
// отдаёт содержимое вложений и пишет созданные вложения в store (чтобы
// проходил fileRefChecker при Update копии).
type stubAttachmentService struct {
	AttachmentService
	store    store.Storer
	contents map[uint64]string
	created  []*types.Attachment
	failOpen map[uint64]bool
}

func (s *stubAttachmentService) FindByID(_ context.Context, _ uint64, attachmentID uint64) (*types.Attachment, error) {
	content, ok := s.contents[attachmentID]
	if !ok {
		return nil, fmt.Errorf("attachment %d not found", attachmentID)
	}
	return &types.Attachment{ID: attachmentID, Name: fmt.Sprintf("file-%d.txt", attachmentID),
		Meta: types.AttachmentMeta{Original: types.AttachmentFileMeta{Size: int64(len(content))}}}, nil
}

func (s *stubAttachmentService) OpenOriginal(att *types.Attachment) (io.ReadSeekCloser, error) {
	if s.failOpen[att.ID] {
		return nil, fmt.Errorf("open failed")
	}
	content, ok := s.contents[att.ID]
	if !ok {
		return nil, fmt.Errorf("attachment %d not found", att.ID)
	}
	return stubReadSeekCloser{bytes.NewReader([]byte(content))}, nil
}

func (s *stubAttachmentService) CreateRecordAttachment(ctx context.Context, _ uint64, name string, size int64, fh io.ReadSeeker, _, _ uint64, _ string) (*types.Attachment, error) {
	body, err := io.ReadAll(fh)
	if err != nil {
		return nil, err
	}
	att := &types.Attachment{ID: nextID(), Name: name, Kind: types.RecordAttachment, CreatedAt: *now(),
		Url: "u-" + name, PreviewUrl: "pv-" + name,
		Meta: types.AttachmentMeta{Original: types.AttachmentFileMeta{Size: size}, StorageDriver: "mem"}}
	if err := store.CreateComposeAttachment(ctx, s.store, att); err != nil {
		return nil, err
	}
	s.contents[att.ID] = string(body)
	s.created = append(s.created, att)
	return att, nil
}

type stubReadSeekCloser struct{ *bytes.Reader }

func (stubReadSeekCloser) Close() error { return nil }

type duplicateFixture struct {
	svc         *record
	rbacService rbacService
	ctx         context.Context
	deniedCtx   context.Context
	ns          *types.Namespace
	mod         *types.Module
	src         *types.Record
	attID       uint64
	stub        *stubAttachmentService
}

func makeDuplicateFixture(t *testing.T, modCfg types.ModuleConfig) *duplicateFixture {
	t.Helper()
	req := require.New(t)

	// Secret-поля требуют ключей шифрования (pkg/secrets читает env на каждую операцию)
	t.Setenv("SECRET_FIELD_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1}, 32)))

	var (
		u           = &sysTypes.User{ID: nextID()}
		ns          = &types.Namespace{ID: nextID()}
		rbacService = rbac.NewService(zap.NewNop(), nil)

		authRoleID uint64 = 1
		writerRole           = &sysTypes.Role{Name: "writer", ID: nextID()}

		mod = &types.Module{ID: nextID(), NamespaceID: ns.ID, Name: "dupmod", Config: modCfg}
	)

	if mod.Config.DAL.ConnectionID == 0 {
		mod.Config.DAL.ConnectionID = 1
	}

	svc := makeTestRecordService(t, rbacService, u, ns, mod,
		&types.ModuleField{ID: nextID(), ModuleID: mod.ID, NamespaceID: ns.ID, Name: "title", Kind: "String",
			Options: types.ModuleFieldOptions{"isUnique": true}},
		&types.ModuleField{ID: nextID(), ModuleID: mod.ID, NamespaceID: ns.ID, Name: "password", Kind: "Secret"},
		&types.ModuleField{ID: nextID(), ModuleID: mod.ID, NamespaceID: ns.ID, Name: "note", Kind: "String"},
		&types.ModuleField{ID: nextID(), ModuleID: mod.ID, NamespaceID: ns.ID, Name: "doc", Kind: "File"},
	)
	svc.revisions = &recordRevisions{revisions.Service(svc.dal)}

	rbacService.UpdateRoles(
		rbac.AuthenticatedRole.Make(authRoleID, "authenticated"),
		rbac.CommonRole.Make(writerRole.ID, writerRole.Name),
	)
	rbacService.Grant(context.Background(),
		rbac.AllowRule(authRoleID, mod.RbacResource(), "read"),
		rbac.AllowRule(authRoleID, types.RecordRbacResource(0, 0, 0), "read"),
		rbac.AllowRule(writerRole.ID, mod.RbacResource(), "record.create"),
		rbac.AllowRule(writerRole.ID, types.RecordRbacResource(0, 0, 0), "read"),
		rbac.AllowRule(writerRole.ID, types.RecordRbacResource(0, 0, 0), "update"),
		rbac.AllowRule(writerRole.ID, types.RecordRbacResource(0, 0, 0), "revisions.search"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.read"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.update"),
	)

	ctx := auth.SetIdentityToContext(context.Background(), auth.Authenticated(u.ID, writerRole.ID, authRoleID))

	src, dd0, err := svc.Create(ctx, &types.Record{NamespaceID: ns.ID, ModuleID: mod.ID, Values: types.RecordValueSet{
		&types.RecordValue{Name: "title", Value: "Policy A"},
		&types.RecordValue{Name: "password", Value: "s3cr3t"},
		&types.RecordValue{Name: "note", Value: "n1"},
	}})
	if err != nil || (dd0 != nil && !dd0.IsValid()) {
		t.Logf("fixture create: err=%T %v", err, err)
		if dd0 != nil {
			for _, e := range dd0.Set {
				t.Logf("fixture create dd: kind=%s msg=%s meta=%v", e.Kind, e.Message, e.Meta)
			}
		}
		var rve *types.RecordValueErrorSet
		if errors.As(err, &rve) {
			for _, e := range rve.Set {
				t.Logf("fixture create err-set: kind=%s msg=%s meta=%v", e.Kind, e.Message, e.Meta)
			}
		}
	}
	req.NoError(err)

	// вложение исходной записи: строка в store (для fileRefChecker) + содержимое в stub
	attID := nextID()
	req.NoError(store.CreateComposeAttachment(ctx, svc.store, &types.Attachment{
		ID: attID, Name: "a.txt", Kind: types.RecordAttachment, CreatedAt: *now(),
		Url: "u-a", PreviewUrl: "pv-a",
		Meta: types.AttachmentMeta{Original: types.AttachmentFileMeta{Size: 5}, StorageDriver: "mem"},
	}))

	src.Values = append(src.Values, &types.RecordValue{Name: "doc", Ref: attID, Value: fmt.Sprintf("%d", attID)})
	var dd *types.RecordValueErrorSet
	src, dd, err = svc.Update(ctx, src)
	if err != nil || (dd != nil && !dd.IsValid()) {
		t.Logf("fixture update: err=%T %v", err, err)
		if dd != nil {
			for _, e := range dd.Set {
				t.Logf("fixture update dd: kind=%s msg=%s meta=%v", e.Kind, e.Message, e.Meta)
			}
		}
		var rve *types.RecordValueErrorSet
		if errors.As(err, &rve) {
			for _, e := range rve.Set {
				t.Logf("fixture update err-set: kind=%s msg=%s meta=%v", e.Kind, e.Message, e.Meta)
			}
		}
	}
	req.NoError(err)

	stub := &stubAttachmentService{
		store:    svc.store,
		contents: map[uint64]string{attID: "hello"},
		failOpen: map[uint64]bool{},
	}

	return &duplicateFixture{
		svc:         svc,
		rbacService: rbacService,
		ctx:         ctx,
		deniedCtx:   auth.SetIdentityToContext(context.Background(), auth.Authenticated(u.ID, authRoleID)),
		ns:          ns,
		mod:         mod,
		src:         src,
		attID:       attID,
		stub:        stub,
	}
}

func (f *duplicateFixture) withStubAttachments(t *testing.T) {
	t.Helper()
	orig := DefaultAttachment
	DefaultAttachment = f.stub
	t.Cleanup(func() { DefaultAttachment = orig })
}

func TestRecordDuplicate(t *testing.T) {
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{})
	f.withStubAttachments(t)

	dup, warnings, dd, err := f.svc.Duplicate(f.ctx, f.ns.ID, f.mod.ID, f.src.ID)
	req.NoError(err)
	req.Nil(warnings)
	req.True(dd == nil || dd.IsValid())

	// системные атрибуты новые (FR-004); ревизия растёт из-за фазы файлов (Create + Update)
	req.NotEqual(f.src.ID, dup.ID)
	req.NotZero(dup.Revision)
	req.Equal(f.src.CreatedBy, dup.CreatedBy)

	// пользовательские значения перенесены; уникальное поле — с суффиксом (FR-010)
	req.Equal("Policy A (копия)", dup.Values.Get("title", 0).Value)
	req.Equal("n1", dup.Values.Get("note", 0).Value)

	// Secret-значение скопировано: после расшифровки совпадает с исходным (FR-006)
	secret := dup.Values.Get("password", 0).Value
	if secrets.IsEncrypted(secret) {
		dec, derr := secrets.Decrypt(f.ns.ID, secret)
		req.NoError(derr)
		secret = dec
	}
	req.Equal("s3cr3t", secret)

	// файл скопирован: новый attachment, содержимое совпадает (FR-011)
	doc := dup.Values.Get("doc", 0)
	req.NotNil(doc)
	req.NotEqual(f.attID, doc.Ref)
	req.Len(f.stub.created, 1)
	req.Equal("hello", f.stub.contents[doc.Ref])

	// маскирование для поверхностей (FR-006), исходная запись не мутирует
	before := dup.Values.Get("password", 0).Value
	_, mWithFields, err := loadModuleCombo(f.ctx, f.svc.store, f.ns.ID, f.mod.ID)
	req.NoError(err)
	masked := MaskRecordSecrets(mWithFields, dup)
	req.Equal(secrets.Mask, masked.Values.Get("password", 0).Value)
	req.Equal("Policy A (копия)", masked.Values.Get("title", 0).Value)
	req.Equal(before, dup.Values.Get("password", 0).Value)
}

func TestDuplicateUniqueValue(t *testing.T) {
	req := require.New(t)
	req.Equal("A (копия)", duplicateUniqueValue("A", 0))
	req.Equal("A (копия 2)", duplicateUniqueValue("A", 1))
	req.Equal("A (копия 3)", duplicateUniqueValue("A", 2))
}

func TestDuplicateValueFields(t *testing.T) {
	req := require.New(t)

	rve := &types.RecordValueErrorSet{Set: []types.RecordValueError{
		{Kind: "duplicateValue", Meta: map[string]interface{}{"field": "title"}},
		{Kind: "required", Meta: map[string]interface{}{"field": "note"}},
	}}

	fields := duplicateValueFields(nil, rve)
	req.True(fields["title"])
	req.False(fields["note"])

	// из обёрнутой ошибки Create (RecordErrValueInput.Wrap(rve))
	fields = duplicateValueFields(RecordErrValueInput().Wrap(rve), nil)
	req.True(fields["title"])

	req.Empty(duplicateValueFields(nil, nil))
}

func TestRecordDuplicateUniqueRef(t *testing.T) {
	// уникальное Record-ref поле: суффикс неприменим (значение — ссылка),
	// коллизия уникальности честно возвращается ошибкой валидации
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{})
	ctx := context.Background()

	tgtMod := &types.Module{ID: nextID(), NamespaceID: f.ns.ID, Name: "tgtmod",
		Config: types.ModuleConfig{DAL: types.ModuleConfigDAL{ConnectionID: 1}}}
	tgtField := &types.ModuleField{ID: nextID(), ModuleID: tgtMod.ID, NamespaceID: f.ns.ID, Name: "name", Kind: "String"}
	refField := &types.ModuleField{ID: nextID(), ModuleID: f.mod.ID, NamespaceID: f.ns.ID, Name: "ref", Kind: "Record",
		Options: types.ModuleFieldOptions{"isUnique": true, "moduleID": strconv.FormatUint(tgtMod.ID, 10)}}
	resourceMaker(ctx, t, f.svc.store, tgtMod, tgtField, refField)
	req.NoError(DalModelReload(ctx, f.svc.store, sysService.DefaultDalSchemaAlteration, f.svc.dal.(dal.FullService)))

	// uniqueChecker работает через глобальный DAL (record.go) — инициализируем его
	dalAux, err := dal.New(zap.NewNop(), true)
	req.NoError(err)
	req.NoError(dalAux.ReplaceConnection(ctx,
		dal.MakeConnection(1, f.svc.store.ToDalConn(), dal.ConnectionParams{}, dal.ConnectionConfig{ModelIdent: "compose_record"}), true))
	dal.SetGlobal(dalAux, nil)
	t.Cleanup(func() { dal.SetGlobal(nil, nil) })
	req.NoError(DalModelReload(ctx, f.svc.store, sysService.DefaultDalSchemaAlteration, dalAux))

	// право создания записей в целевом модуле (роль authenticated = 1 из фикстуры)
	f.rbacService.Grant(ctx, rbac.AllowRule(1, tgtMod.RbacResource(), "record.create"))

	tgtRec, _, err := f.svc.Create(f.ctx, &types.Record{NamespaceID: f.ns.ID, ModuleID: tgtMod.ID, Values: types.RecordValueSet{
		&types.RecordValue{Name: "name", Value: "target"},
	}})
	req.NoError(err)

	src2, _, err := f.svc.Create(f.ctx, &types.Record{NamespaceID: f.ns.ID, ModuleID: f.mod.ID, Values: types.RecordValueSet{
		&types.RecordValue{Name: "title", Value: "Policy B"},
		&types.RecordValue{Name: "ref", Ref: tgtRec.ID, Value: fmt.Sprintf("%d", tgtRec.ID)},
	}})
	if err != nil {
		var rve *types.RecordValueErrorSet
		if errors.As(err, &rve) {
			for _, e := range rve.Set {
				t.Logf("src2 create: kind=%s msg=%s meta=%v", e.Kind, e.Message, e.Meta)
			}
		}
	}
	req.NoError(err)

	_, _, _, err = f.svc.Duplicate(f.ctx, f.ns.ID, f.mod.ID, src2.ID)
	req.Error(err)
	var rve *types.RecordValueErrorSet
	req.True(errors.As(err, &rve), "ожидалась ошибка валидации, got %T: %v", err, err)
	var kinds []string
	for _, e := range rve.Set {
		kinds = append(kinds, e.Kind)
	}
	req.Contains(kinds, "duplicateValue")
}

func TestRecordDuplicateFileFailure(t *testing.T) {
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{})
	f.withStubAttachments(t)
	f.stub.failOpen[f.attID] = true

	dup, warnings, _, err := f.svc.Duplicate(f.ctx, f.ns.ID, f.mod.ID, f.src.ID)
	req.NoError(err)
	req.Len(warnings, 1)
	req.Nil(dup.Values.Get("doc", 0))
}

func TestRecordDuplicateEmpty(t *testing.T) {
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{})

	empty, _, err := f.svc.Create(f.ctx, &types.Record{NamespaceID: f.ns.ID, ModuleID: f.mod.ID})
	req.NoError(err)

	dup, _, _, err := f.svc.Duplicate(f.ctx, f.ns.ID, f.mod.ID, empty.ID)
	req.NoError(err)
	req.Empty(dup.Values)
	req.Equal(1, dup.Revision, "без файлов копия — одна ревизия создания")
}

func TestRecordDuplicateNotFound(t *testing.T) {
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{})

	_, _, _, err := f.svc.Duplicate(f.ctx, f.ns.ID, f.mod.ID, 999999999)
	req.Error(err)
}

func TestRecordDuplicateDenied(t *testing.T) {
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{})

	// нет права record.create (FR-005)
	_, _, _, err := f.svc.Duplicate(f.deniedCtx, f.ns.ID, f.mod.ID, f.src.ID)
	req.Error(err)

	// readOnly-модуль (FR-009)
	roMod := &types.Module{ID: nextID(), NamespaceID: f.ns.ID, Name: "romod",
		Config: types.ModuleConfig{DAL: types.ModuleConfigDAL{ConnectionID: 1}, Records: types.ModuleConfigRecords{ReadOnly: true}}}
	req.NoError(store.CreateComposeModule(context.Background(), f.svc.store, roMod))

	_, _, _, err = f.svc.Duplicate(f.ctx, f.ns.ID, roMod.ID, f.src.ID)
	req.Error(err)
	req.Contains(err.Error(), "read-only")
}

func TestRecordDuplicateCacheBump(t *testing.T) {
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{})
	f.withStubAttachments(t)

	f.svc.rc = recordcache.New(recordcache.Config{Enabled: true, Backend: recordcache.BackendMemory, ListTTL: time.Minute})
	gen0 := f.svc.rc.ModuleGeneration(f.mod.ID)

	_, _, _, err := f.svc.Duplicate(f.ctx, f.ns.ID, f.mod.ID, f.src.ID)
	req.NoError(err)
	req.Greater(f.svc.rc.ModuleGeneration(f.mod.ID), gen0)
}

func TestRecordDuplicateRevisions(t *testing.T) {
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{
		RecordRevisions: types.ModuleConfigRecordRevisions{Enabled: true},
	})

	dup, _, _, err := f.svc.Duplicate(f.ctx, f.ns.ID, f.mod.ID, f.src.ID)
	req.NoError(err)

	iter, err := f.svc.SearchRevisions(f.ctx, f.ns.ID, f.mod.ID, dup.ID, filter.Sorting{})
	req.NoError(err)
	defer iter.Close()

	var count int
	for iter.Next(f.ctx) {
		rev := &revisions.Revision{}
		req.NoError(iter.Scan(rev))
		count++
	}
	req.NoError(iter.Err())
	req.GreaterOrEqual(count, 1, "у копии должна быть начальная ревизия создания")
}

func TestRecordDuplicateChat(t *testing.T) {
	req := require.New(t)
	f := makeDuplicateFixture(t, types.ModuleConfig{})
	f.withStubAttachments(t)

	origRecord, origModule := DefaultRecord, DefaultModule
	DefaultRecord = f.svc
	DefaultModule = makeTestModuleService(t, f.rbacService, f.svc.store, f.svc.dal.(dal.FullService))
	t.Cleanup(func() { DefaultRecord, DefaultModule = origRecord, origModule })

	out := moduleDuplicateRecord(f.ctx, f.ns.ID, f.mod.ID, f.src.ID)
	req.Contains(out, "Record duplicated in 'dupmod'!")
	req.Contains(out, "title=Policy A (копия)")
	req.Contains(out, secrets.Mask)
	req.NotContains(out, "s3cr3t")

	out = moduleDuplicateRecord(f.ctx, f.ns.ID, f.mod.ID, 999999999)
	req.Contains(out, "Failed to duplicate")
}
