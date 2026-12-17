package service

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/cache"
	"github.com/madnikulin50/lowcode/server/pkg/rbac"
	sysTypes "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestParseReportSort(t *testing.T) {
	allowed := map[string]bool{"count": true, "total": true}

	valid := []struct {
		in   string
		col  string
		desc bool
	}{
		{"", "", false},
		{"count", "count", false},
		{"count DESC", "count", true},
		{"count asc", "count", false},
		{"total   desc", "total", true},
	}
	for _, tc := range valid {
		oo, err := parseReportSort(tc.in, allowed)
		require.NoError(t, err, tc.in)
		if tc.in == "" {
			require.Empty(t, oo)
			continue
		}
		require.Len(t, oo, 1)
		require.Equal(t, tc.col, oo[0].Column)
		require.Equal(t, tc.desc, oo[0].Descending)
	}

	invalid := []string{
		"unknown DESC",
		"count; DROP TABLE compose_record",
		"count DESC; --",
		"count DOWN",
		"count DESC NULLS FIRST",
		"(SELECT 1)",
	}
	for _, in := range invalid {
		_, err := parseReportSort(in, allowed)
		require.Error(t, err, in)
	}
}

func TestRecordReportWithOptions(t *testing.T) {
	var (
		req         = require.New(t)
		u           = &sysTypes.User{ID: nextID()}
		ns          = &types.Namespace{ID: nextID()}
		rbacService = rbac.NewService(zap.NewNop(), nil)
		writerRole  = &sysTypes.Role{ID: nextID(), Name: "writer"}
		mod         = &types.Module{
			ID: nextID(), NamespaceID: ns.ID, Name: "logs", Handle: "logs",
			Fields: types.ModuleFieldSet{
				{ID: nextID(), Name: "hostname", Kind: "String"},
				{ID: nextID(), Name: "severity", Kind: "Number"},
			},
		}
	)

	for _, f := range mod.Fields {
		f.ModuleID = mod.ID
		f.NamespaceID = ns.ID
	}

	svc := makeTestRecordService(t, rbacService, u, ns, mod, mod.Fields[0], mod.Fields[1])
	svc.reportCache = cache.New[reportCacheKey, []recordReportEntry](time.Minute, time.Second)
	rbacService.UpdateRoles(rbac.CommonRole.Make(writerRole.ID, writerRole.Name))
	rbacService.Grant(context.Background(),
		rbac.AllowRule(writerRole.ID, mod.RbacResource(), "record.create"),
		rbac.AllowRule(writerRole.ID, mod.RbacResource(), "records.search"),
		rbac.AllowRule(writerRole.ID, types.RecordRbacResource(0, 0, 0), "read"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.read"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.create"),
		rbac.AllowRule(writerRole.ID, types.ModuleFieldRbacResource(0, 0, 0), "record.value.update"),
	)
	ctx := auth.SetIdentityToContext(context.Background(), auth.Authenticated(u.ID, writerRole.ID))

	for i := 0; i < 15; i++ {
		_, _, err := svc.Create(ctx, &types.Record{
			NamespaceID: ns.ID,
			ModuleID:    mod.ID,
			Values: types.RecordValueSet{
				{Name: "hostname", Value: fmt.Sprintf("host-%02d", i)},
				{Name: "severity", Value: fmt.Sprintf("%d", i%8)},
			},
		})
		req.NoError(err)
	}

	raw, err := svc.ReportWithOptions(ctx, ns.ID, mod.ID, "", "hostname", "", 10, "count DESC")
	req.NoError(err)
	rows, ok := raw.([]recordReportEntry)
	req.True(ok)
	req.Len(rows, 10)
	for i := 1; i < len(rows); i++ {
		prev := rows[i-1]["count"].(float64)
		cur := rows[i]["count"].(float64)
		req.GreaterOrEqual(prev, cur)
	}

	_, err = svc.ReportWithOptions(ctx, ns.ID, mod.ID, "", "hostname", "", 1001, "")
	req.Error(err)
}
