package service

import (
	"context"
	"testing"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	intAuth "github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	systemService "github.com/madnikulin50/lowcode/server/system/service"
	systemTypes "github.com/madnikulin50/lowcode/server/system/types"
	"go.uber.org/zap"
)

// 7.6: выбор работника в чате показывает только доступных в текущем
// namespace для роли вызывающего.
func TestAiWorkerChatOptions(t *testing.T) {
	ctx := context.Background()

	s, err := sqlite.ConnectInMemory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Upgrade(ctx, zap.NewNop(), s); err != nil {
		t.Fatal(err)
	}

	acRBAC := rbac.NewService(zap.NewNop(), nil)
	rbac.SetGlobal(acRBAC)
	systemService.DefaultStore = s
	systemService.DefaultAccessControl = systemService.AccessControl(s)
	systemService.DefaultAiWorkers = systemService.AiWorkers()

	// namespace: stroyka (42) и other (43)
	for _, ns := range []struct {
		id   uint64
		slug string
	}{
		{42, "stroyka"},
		{43, "other"},
	} {
		if err := store.CreateComposeNamespace(ctx, s, &types.Namespace{ID: ns.id, Name: ns.slug, Slug: ns.slug}); err != nil {
			t.Fatal(err)
		}
	}
	// store-глобал compose для slug в выборе: FindByID не трогает RBAC
	ac := AccessControl(s)
	// чтение namespace для slug — служебное: разрешаем через bypass-роль
	acRBAC.UpdateRoles(rbac.BypassRole.Make(1, intAuth.BypassRoleHandle))
	acRBAC.Grant(ctx,
		rbac.AllowRule(1, types.ComponentRbacResource(), "namespaces.read"),
	)
	DefaultNamespace = &namespace{store: s, ac: ac}
	t.Cleanup(func() { DefaultNamespace = nil })

	// работники: estimator только в stroyka, jurist везде, draftsman выключен
	workers := []*systemTypes.AiWorker{
		{ID: 1, Handle: "estimator", Name: "Сметчик", SystemPrompt: "p", Enabled: true, NamespacesJSON: `["42"]`},
		{ID: 2, Handle: "jurist", Name: "Юрист", SystemPrompt: "p", Enabled: true, NamespacesJSON: `["*"]`},
		{ID: 3, Handle: "draftsman", Name: "Чертёжник", SystemPrompt: "p", Enabled: false, NamespacesJSON: `["*"]`},
	}
	for _, w := range workers {
		if err := store.CreateAiWorker(ctx, s, w); err != nil {
			t.Fatal(err)
		}
	}

	// роли: сметчики могут звать только estimator в stroyka; юзеры — jurist
	estRole := uint64(201)
	allRole := uint64(202)
	acRBAC.UpdateRoles(rbac.CommonRole.Make(estRole, "estimators"), rbac.CommonRole.Make(allRole, "users"))
	if err := acRBAC.Grant(ctx,
		rbac.AllowRule(estRole, systemTypes.AiWorkerRbacResource(1), "call"),
		rbac.AllowRule(allRole, systemTypes.AiWorkerRbacResource(2), "call"),
		rbac.AllowRule(allRole, systemTypes.AiWorkerRbacResource(3), "call"),
	); err != nil {
		t.Fatal(err)
	}

	estimator := &systemTypes.User{ID: 501}
	estimator.SetRoles(estRole)
	user := &systemTypes.User{ID: 502}
	user.SetRoles(allRole)

	handles := func(set systemTypes.AiWorkerSet) []string {
		var out []string
		for _, w := range set {
			out = append(out, w.Handle)
		}
		return out
	}

	// сметчик в stroyka видит своего estimator
	estCtx := auth.SetIdentityToContext(ctx, estimator)
	set, err := AiWorkerChatOptions(estCtx, 42)
	if err != nil {
		t.Fatal(err)
	}
	if h := handles(set); len(h) != 1 || h[0] != "estimator" {
		t.Fatalf("estimator options in stroyka = %v", h)
	}

	// сметчик в other никого не видит: estimator не разрешён там
	set, err = AiWorkerChatOptions(estCtx, 43)
	if err != nil {
		t.Fatal(err)
	}
	if len(set) != 0 {
		t.Fatalf("estimator options in other = %v", handles(set))
	}

	// обычный пользователь видит jurist везде и не видит выключенного
	userCtx := auth.SetIdentityToContext(ctx, user)
	set, err = AiWorkerChatOptions(userCtx, 42)
	if err != nil {
		t.Fatal(err)
	}
	if h := handles(set); len(h) != 1 || h[0] != "jurist" {
		t.Fatalf("user options = %v", h)
	}
}
