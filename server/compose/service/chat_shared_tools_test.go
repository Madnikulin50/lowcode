package service

import (
	"context"
	"strconv"
	"testing"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/madnikulin50/lowcode/server/pkg/dal"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	sysTypes "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// TestChatSearchRecords_RespectsCallerIdentity — прототип допущения из
// openspec/changes/add-ai-workers (D4): инструмент search_records, запущенный
// в ctx вызывающего пользователя, не возвращает записи модуля, на который у
// этого пользователя нет права records.search.
func TestChatSearchRecords_RespectsCallerIdentity(t *testing.T) {
	var (
		ctx = context.Background()
		req = require.New(t)

		u  = &sysTypes.User{ID: nextID()}
		ns = &types.Namespace{ID: nextID(), Name: "ns", Slug: "ns"}

		modConf = types.ModuleConfig{DAL: types.ModuleConfigDAL{ConnectionID: 1}}
		modA    = &types.Module{ID: nextID(), NamespaceID: ns.ID, Name: "contracts", Handle: "contracts", Config: modConf}
		modB    = &types.Module{ID: nextID(), NamespaceID: ns.ID, Name: "secret", Handle: "secret", Config: modConf}
		fieldA  = &types.ModuleField{ID: nextID(), ModuleID: modA.ID, NamespaceID: ns.ID, Name: "title", Kind: "String"}
		fieldB  = &types.ModuleField{ID: nextID(), ModuleID: modB.ID, NamespaceID: ns.ID, Name: "title", Kind: "String"}

		authRoleID  uint64 = 1
		adminRole          = &sysTypes.Role{Name: "admin", ID: nextID()}
		limitedRole        = &sysTypes.Role{Name: "limited", ID: nextID()}

		rbacService = rbac.NewService(zap.NewNop(), nil)
	)

	svc := makeTestRecordService(t, rbacService, u, ns, modA, modB, fieldA, fieldB)
	modSvc := makeTestModuleService(t, rbacService, svc.store, svc.dal.(dal.FullService))

	rbacService.UpdateRoles(
		rbac.AuthenticatedRole.Make(authRoleID, "authenticated"),
		rbac.CommonRole.Make(adminRole.ID, adminRole.Name),
		rbac.CommonRole.Make(limitedRole.ID, limitedRole.Name),
	)

	rbacService.Grant(ctx,
		// административная роль: полный доступ для подготовки данных
		rbac.AllowRule(adminRole.ID, types.ModuleRbacResource(0, 0), "read"),
		rbac.AllowRule(adminRole.ID, types.ModuleRbacResource(0, 0), "records.search"),
		rbac.AllowRule(adminRole.ID, types.ModuleRbacResource(0, 0), "record.create"),
		rbac.AllowRule(adminRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.read"),
		rbac.AllowRule(adminRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.update"),
		rbac.AllowRule(adminRole.ID, types.RecordRbacResource(0, 0, 0), "read"),

		// ограниченная роль: оба модуля и значения полей читать может,
		// но records.search выдан только на modA
		rbac.AllowRule(limitedRole.ID, modA.RbacResource(), "read"),
		rbac.AllowRule(limitedRole.ID, modB.RbacResource(), "read"),
		rbac.AllowRule(limitedRole.ID, modA.RbacResource(), "records.search"),
		rbac.AllowRule(limitedRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.read"),
		rbac.AllowRule(limitedRole.ID, types.RecordRbacResource(0, 0, 0), "read"),
	)

	adminCtx := auth.SetIdentityToContext(ctx, auth.Authenticated(u.ID, adminRole.ID, authRoleID))

	// модули с заполненным Fields — то, что chatSearchRecords получает через DefaultModule
	var err error
	modA, err = modSvc.FindByID(adminCtx, ns.ID, modA.ID)
	req.NoError(err)
	modB, err = modSvc.FindByID(adminCtx, ns.ID, modB.ID)
	req.NoError(err)

	// записи с проверяемым содержимым
	_, _, err = svc.Create(adminCtx, &types.Record{ModuleID: modA.ID, NamespaceID: ns.ID, Values: types.RecordValueSet{
		&types.RecordValue{Name: "title", Value: "ГОСТ 21.110-2020"},
	}})
	req.NoError(err)
	_, _, err = svc.Create(adminCtx, &types.Record{ModuleID: modB.ID, NamespaceID: ns.ID, Values: types.RecordValueSet{
		&types.RecordValue{Name: "title", Value: "совершенно секретно"},
	}})
	req.NoError(err)

	origRec, origMod := DefaultRecord, DefaultModule
	DefaultRecord, DefaultModule = svc, modSvc
	t.Cleanup(func() { DefaultRecord, DefaultModule = origRec, origMod })

	// ctx вызывающего: identity ограниченной роли + активный namespace
	callerCtx := auth.SetIdentityToContext(ctx, auth.Authenticated(u.ID, limitedRole.ID, authRoleID))
	callerCtx = context.WithValue(callerCtx, chat.EnvNamespaceID, ns.ID)

	// модуль с правом records.search: записи возвращаются
	out := chatSearchRecords(callerCtx, map[string]string{
		"query":    "ГОСТ",
		"moduleID": strconv.FormatUint(modA.ID, 10),
	})
	t.Logf("modA result: %s", out)
	req.Contains(out, "ГОСТ 21.110-2020", "модуль с правом records.search должен отдавать записи")

	// модуль без права records.search: записи не возвращаются
	out = chatSearchRecords(callerCtx, map[string]string{
		"query":    "секрет",
		"moduleID": strconv.FormatUint(modB.ID, 10),
	})
	t.Logf("modB result: %s", out)
	req.NotContains(out, "совершенно секретно", "модуль без права records.search не должен отдавать записи")
	req.Contains(out, "not allowed", "вызов должен завершаться отказом, а не пустой выдачей")
}
