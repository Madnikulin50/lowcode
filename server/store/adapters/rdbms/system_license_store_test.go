package rdbms_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
)

func setupLicenseStore(t *testing.T) (*rdbms.Store, context.Context) {
	t.Helper()

	ctx := context.Background()
	req := require.New(t)

	st, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	s := st.(*rdbms.Store)
	t.Cleanup(func() {
		if c, ok := s.DB.(interface{ Close() error }); ok {
			_ = c.Close()
		}
	})

	req.NoError(s.Upgrade(ctx))
	return s, ctx
}

func TestLicenseActivationCRUD(t *testing.T) {
	s, ctx := setupLicenseStore(t)
	req := require.New(t)

	now := time.Now().UTC().Truncate(time.Second)
	exp := now.Add(24 * time.Hour)

	in := &systemType.LicenseActivation{
		ID:              101,
		LicenseRef:      "8f0b6d2c-1a2b-4c3d-9e8f-0a1b2c3d4e5f",
		Serial:          "LIC-7J3Q-9K2M-P4VN",
		Revision:        1,
		Customer:        "Test Customer",
		Token:           "LIC1.kid1.payload.sig",
		TokenSHA256:     "aa" + "bb",
		IssuedAt:        now,
		NotBefore:       &now,
		ExpiresAt:       &exp,
		GraceHours:      72,
		BindingMode:     "host",
		BindingSource:   "dmi-product-uuid",
		FingerprintHash: "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		ActivatedAt:     now,
		ActivatedBy:     7,
	}

	req.NoError(store.CreateLicenseActivation(ctx, s, in))

	got, err := store.LookupLicenseActivationByID(ctx, s, 101)
	req.NoError(err)
	req.Equal(in.LicenseRef, got.LicenseRef)
	req.Equal(in.Serial, got.Serial)
	req.Equal(in.TokenSHA256, got.TokenSHA256)
	req.Equal(in.Revision, got.Revision)
	req.Equal(in.GraceHours, got.GraceHours)

	// JSON сериализация не отдаёт Token
	req.NotContains(string(mustJSON(t, got)), "LIC1.kid1")

	// Update
	got.Customer = "Updated"
	req.NoError(store.UpdateLicenseActivation(ctx, s, got))
	got, err = store.LookupLicenseActivationByID(ctx, s, 101)
	req.NoError(err)
	req.Equal("Updated", got.Customer)

	// Search + фильтры
	set, _, err := store.SearchLicenseActivations(ctx, s, systemType.LicenseActivationFilter{LicenseRef: in.LicenseRef})
	req.NoError(err)
	req.Len(set, 1)

	set, _, err = store.SearchLicenseActivations(ctx, s, systemType.LicenseActivationFilter{Serial: in.Serial})
	req.NoError(err)
	req.Len(set, 1)

	set, _, err = store.SearchLicenseActivations(ctx, s, systemType.LicenseActivationFilter{TokenSHA256: in.TokenSHA256})
	req.NoError(err)
	req.Len(set, 1)

	set, _, err = store.SearchLicenseActivations(ctx, s, systemType.LicenseActivationFilter{ID: []uint64{101, 999}})
	req.NoError(err)
	req.Len(set, 1)

	// Query — ILike по serial/customer
	set, _, err = store.SearchLicenseActivations(ctx, s, systemType.LicenseActivationFilter{Query: "updated"})
	req.NoError(err)
	req.Len(set, 1)
	set, _, err = store.SearchLicenseActivations(ctx, s, systemType.LicenseActivationFilter{Query: "7j3q"})
	req.NoError(err)
	req.Len(set, 1)

	// Sort revision DESC
	revSort, err := filter.NewSorting("revision DESC")
	req.NoError(err)
	set, _, err = store.SearchLicenseActivations(ctx, s, systemType.LicenseActivationFilter{
		LicenseRef: in.LicenseRef,
		Sorting:    revSort,
	})
	req.NoError(err)
	req.Len(set, 1)

	// Уникальные индексы: тот же token_sha256
	dup := *in
	dup.ID = 102
	err = store.CreateLicenseActivation(ctx, s, &dup)
	req.Error(err, "duplicate token_sha256 must fail")

	// Та же (license_ref, revision) с другим токеном
	dup2 := *in
	dup2.ID = 103
	dup2.TokenSHA256 = "cc" + "dd"
	err = store.CreateLicenseActivation(ctx, s, &dup2)
	req.Error(err, "duplicate (license_ref, revision) must fail")

	// Другая revision того же license_ref — ок
	ok2 := *in
	ok2.ID = 104
	ok2.Revision = 2
	ok2.TokenSHA256 = "ee" + "ff"
	req.NoError(store.CreateLicenseActivation(ctx, s, &ok2))

	// Upsert / DeleteByID / Truncate
	req.NoError(store.UpsertLicenseActivation(ctx, s, &systemType.LicenseActivation{
		ID: 105, LicenseRef: in.LicenseRef, Serial: in.Serial, Revision: 3,
		Customer: "c3", TokenSHA256: "11", IssuedAt: now, GraceHours: 1,
		BindingMode: "host", BindingSource: "machine-id", ActivatedAt: now,
	}))
	req.NoError(store.DeleteLicenseActivationByID(ctx, s, 105))
	_, err = store.LookupLicenseActivationByID(ctx, s, 105)
	req.Error(err)

	req.NoError(store.TruncateLicenseActivations(ctx, s))
	set, _, err = store.SearchLicenseActivations(ctx, s, systemType.LicenseActivationFilter{})
	req.NoError(err)
	req.Len(set, 0)
}

func TestLicenseStateCRUDAndLock(t *testing.T) {
	s, ctx := setupLicenseStore(t)
	req := require.New(t)

	// LockLicenseState на пустой таблице (нет singleton id=1) — ошибка
	err := s.LockLicenseState(ctx, time.Now())
	req.Error(err, "lock without singleton row must fail")

	now := time.Now().UTC().Truncate(time.Second)
	st := &systemType.LicenseState{
		ID:                 systemType.LicenseStateSingletonID,
		ActiveActivationID: 42,
		LastObservedAt:     &now,
		UpdatedAt:          &now,
	}
	req.NoError(store.CreateLicenseState(ctx, s, st))

	got, err := store.LookupLicenseStateByID(ctx, s, systemType.LicenseStateSingletonID)
	req.NoError(err)
	req.Equal(uint64(42), got.ActiveActivationID)

	later := now.Add(time.Hour)
	req.NoError(s.LockLicenseState(ctx, later))

	got, err = store.LookupLicenseStateByID(ctx, s, systemType.LicenseStateSingletonID)
	req.NoError(err)
	req.NotNil(got.UpdatedAt)
	req.True(!got.UpdatedAt.Before(later), "updated_at must move forward after lock")

	// LockLicenseState через type assertion на транзакционном s внутри store.Tx
	var locked bool
	req.NoError(store.Tx(ctx, s, func(ctx context.Context, ts store.Storer) error {
		l, lok := ts.(interface {
			LockLicenseState(context.Context, time.Time) error
		})
		if !lok {
			t.Fatalf("transactional store must expose LockLicenseState")
		}
		if err := l.LockLicenseState(ctx, later.Add(time.Hour)); err != nil {
			return err
		}
		locked = true
		return nil
	}))
	req.True(locked)
}

func TestLicenseNamespaceCRUD(t *testing.T) {
	s, ctx := setupLicenseStore(t)
	req := require.New(t)

	a := &systemType.LicenseNamespace{ID: 201, NamespaceID: 501, SlotKey: "s:0", CreatedBy: 1}
	b := &systemType.LicenseNamespace{ID: 202, NamespaceID: 502, SlotKey: "s:1", CreatedBy: 1}
	req.NoError(store.CreateLicenseNamespace(ctx, s, a, b))

	got, err := store.LookupLicenseNamespaceByID(ctx, s, 201)
	req.NoError(err)
	req.Equal(uint64(501), got.NamespaceID)
	req.Equal("s:0", got.SlotKey)

	// unique namespace_id
	dup := *a
	dup.ID = 203
	dup.SlotKey = "s:2"
	err = store.CreateLicenseNamespace(ctx, s, &dup)
	req.Error(err, "duplicate namespace_id must fail")

	// unique slot_key
	dup2 := *b
	dup2.ID = 204
	dup2.NamespaceID = 503
	err = store.CreateLicenseNamespace(ctx, s, &dup2)
	req.Error(err, "duplicate slot_key must fail")

	// Фильтры
	set, _, err := store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{NamespaceID: 501})
	req.NoError(err)
	req.Len(set, 1)

	set, _, err = store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{NamespaceIDs: []uint64{501, 502, 999}})
	req.NoError(err)
	req.Len(set, 2)

	set, _, err = store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{SlotKey: "s:1"})
	req.NoError(err)
	req.Len(set, 1)

	set, _, err = store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{ID: []uint64{201}})
	req.NoError(err)
	req.Len(set, 1)

	// Check-функция фильтра
	set, _, err = store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{
		Check: func(n *systemType.LicenseNamespace) (bool, error) {
			return n.SlotKey != "s:0", nil
		},
	})
	req.NoError(err)
	req.Len(set, 1)
	req.Equal("s:1", set[0].SlotKey)

	// Update slot key
	a.SlotKey = "s:9"
	req.NoError(store.UpdateLicenseNamespace(ctx, s, a))
	got, err = store.LookupLicenseNamespaceByID(ctx, s, 201)
	req.NoError(err)
	req.Equal("s:9", got.SlotKey)

	// Физическое удаление: строка не находится вообще
	req.NoError(store.DeleteLicenseNamespaceByID(ctx, s, 201))
	_, err = store.LookupLicenseNamespaceByID(ctx, s, 201)
	req.Error(err)
	set, _, err = store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{ID: []uint64{201}})
	req.NoError(err)
	req.Len(set, 0)

	// Upsert + Truncate
	req.NoError(store.UpsertLicenseNamespace(ctx, s, &systemType.LicenseNamespace{ID: 205, NamespaceID: 505, SlotKey: "u:205"}))
	req.NoError(store.TruncateLicenseNamespaces(ctx, s))
	set, _, err = store.SearchLicenseNamespaces(ctx, s, systemType.LicenseNamespaceFilter{})
	req.NoError(err)
	req.Len(set, 0)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}
