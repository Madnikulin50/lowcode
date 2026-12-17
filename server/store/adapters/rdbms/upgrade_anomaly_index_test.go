package rdbms_test

import (
	"context"
	"testing"

	anomalyType "github.com/madnikulin50/lowcode/server/anomaly/types"
	"github.com/madnikulin50/lowcode/server/pkg/dal"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms"
	"github.com/madnikulin50/lowcode/server/store/adapters/rdbms/drivers/sqlite"
	"github.com/stretchr/testify/require"
)

func TestUpgradeFreshDB(t *testing.T) {
	ctx := context.Background()
	req := require.New(t)

	st, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	s := st.(*rdbms.Store)
	defer func() {
		if c, ok := s.DB.(interface{ Close() error }); ok {
			_ = c.Close()
		}
	}()

	req.NoError(s.Upgrade(ctx))
	_, _, err = store.SearchAnomalyFindings(ctx, s, anomalyType.FindingFilter{})
	req.NoError(err)
}

func TestUpgradeAddsSubjectKeyBeforeCreatingIndex(t *testing.T) {
	ctx := context.Background()
	req := require.New(t)

	st, err := sqlite.ConnectInMemory(ctx)
	req.NoError(err)
	s := st.(*rdbms.Store)
	defer func() {
		if c, ok := s.DB.(interface{ Close() error }); ok {
			_ = c.Close()
		}
	}()

	// Симулируем БД, где anomaly_findings уже существует со старой схемой (без subject_key)
	legacy := &dal.Model{
		Ident: "anomaly_findings",
		Attributes: dal.AttributeSet{
			&dal.Attribute{Ident: "ID", Type: &dal.TypeID{}, Store: &dal.CodecAlias{Ident: "id"}},
			&dal.Attribute{Ident: "ModuleID", Type: &dal.TypeID{}, Store: &dal.CodecAlias{Ident: "rel_module"}},
			&dal.Attribute{Ident: "RecordID", Type: &dal.TypeID{}, Store: &dal.CodecAlias{Ident: "rel_record"}},
			&dal.Attribute{Ident: "RuleID", Type: &dal.TypeID{}, Store: &dal.CodecAlias{Ident: "rel_rule"}},
		},
	}
	tbl, err := s.DataDefiner.ConvertModel(legacy)
	req.NoError(err)
	req.NoError(s.DataDefiner.TableCreate(ctx, tbl))

	req.NoError(s.Upgrade(ctx))

	cols, err := s.DataDefiner.TableLookup(ctx, "anomaly_findings")
	req.NoError(err)
	var found bool
	for _, c := range cols.Columns {
		if c.Ident == "subject_key" {
			found = true
		}
	}
	req.True(found, "subject_key column must be added before index creation")
}
