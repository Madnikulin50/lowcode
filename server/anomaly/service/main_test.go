package service

import (
	"os"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/cli"
	"github.com/madnikulin50/lowcode/server/pkg/id"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	sysTypes "github.com/madnikulin50/lowcode/server/system/types"
	"go.uber.org/zap"
)

func TestMain(m *testing.M) {
	id.Init(cli.Context())
	rbac.SetGlobal(rbac.NewService(zap.NewNop(), nil))
	svcUser := &sysTypes.User{ID: 1, Handle: auth.ServiceUserHandle}
	bypass := &sysTypes.Role{ID: 1, Handle: auth.BypassRoleHandle}
	auth.SetSystemUsers(sysTypes.UserSet{svcUser}, sysTypes.RoleSet{bypass})
	auth.SetSystemRoles(sysTypes.RoleSet{bypass})
	os.Exit(m.Run())
}
