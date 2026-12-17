package dal

import (
	"context"
	"errors"
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/id"
	"github.com/madnikulin50/lowcode/server/pkg/ql"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestUnavailableConnectionDoesNotPanic(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()

	RegisterConnector(func(_ context.Context, _ string) (Connection, error) {
		return nil, errors.New("dial tcp: connection refused")
	}, "daltest_down")

	svc, err := New(zap.NewNop(), false)
	req.NoError(err)

	const connID = 42
	cw := MakeConnection(connID, nil, ConnectionParams{
		Type:   "corteza::dal:connection:dsn",
		Params: map[string]any{"dsn": "daltest_down://127.0.0.1:1/syslog"},
	}, ConnectionConfig{Label: "down"})

	// Недоступное внешнее подключение сохраняется в реестре с issue для UI
	req.NoError(svc.ReplaceConnection(ctx, cw, false))
	req.NotEmpty(svc.SearchConnectionIssues(connID))

	// Модель на недоступном подключении не должна паниковать
	_, err = svc.ReplaceModel(ctx, nil, &Model{
		ConnectionID: connID,
		ResourceID:   100,
		ResourceType: "corteza::compose:module",
		Ident:        "syslog_events",
	})
	req.NoError(err)

	// Модель на несуществующем подключении тоже не должна паниковать
	_, err = svc.ReplaceModel(ctx, nil, &Model{
		ConnectionID: 9999,
		ResourceID:   101,
		ResourceType: "corteza::compose:module",
		Ident:        "orphan",
	})
	req.NoError(err)

	ref := ModelRef{ConnectionID: connID, ResourceID: 100, ResourceType: "corteza::compose:module"}
	pp := Pipeline{
		&Datasource{Ident: "ds", ModelRef: ref},
		&Aggregate{
			Ident:         "agg",
			RelSource:     "ds",
			OutAttributes: saToAggAttr(simpleAttribute{ident: "count", expr: "COUNT(*)", t: TypeNumber{}}),
		},
	}

	_, err = svc.Run(ctx, pp)
	req.Error(err)
	req.Contains(err.Error(), "connection 42 is not available")
	req.Contains(err.Error(), "connection refused")

	_, err = svc.Search(ctx, ref, nil, nil)
	req.Error(err)
	req.Contains(err.Error(), "connection 42 has issues")

	_, err = svc.Count(ctx, ref, nil, nil)
	req.Error(err)
	req.Contains(err.Error(), "connection 42 has issues")

	ds := &Datasource{Ident: "ds"}
	req.Error(ds.Analyze(ctx))
	req.Error(ds.init(ctx))
}

type fakeCacheConn struct {
	tables         map[string]bool
	cached         map[string]bool
	createdModels  int
	alterationCall int
}

func (f *fakeCacheConn) Models(context.Context) (ModelSet, error) { return nil, nil }
func (f *fakeCacheConn) Operations() OperationSet                 { return nil }
func (f *fakeCacheConn) Can(...Operation) bool                    { return true }
func (f *fakeCacheConn) Create(context.Context, *Model, ...ValueGetter) error {
	return nil
}
func (f *fakeCacheConn) Update(context.Context, *Model, ValueGetter) error { return nil }
func (f *fakeCacheConn) Lookup(context.Context, *Model, ValueGetter, ValueSetter) error {
	return nil
}
func (f *fakeCacheConn) Search(context.Context, *Model, filter.Filter) (Iterator, error) {
	return nil, nil
}
func (f *fakeCacheConn) Count(_ context.Context, m *Model, _ filter.Filter) (uint, error) {
	if !f.cached[m.Ident] {
		return 0, errors.New("model " + m.Ident + " not loaded")
	}
	return 7, nil
}
func (f *fakeCacheConn) Analyze(context.Context, *Model) (map[string]OpAnalysis, error) {
	return nil, nil
}
func (f *fakeCacheConn) Aggregate(context.Context, *Model, filter.Filter, []AggregateAttr, []AggregateAttr, *ql.ASTNode) (Iterator, error) {
	return nil, nil
}
func (f *fakeCacheConn) Delete(context.Context, *Model, ValueGetter) error { return nil }
func (f *fakeCacheConn) Truncate(context.Context, *Model) error            { return nil }
func (f *fakeCacheConn) CreateModel(_ context.Context, mm ...*Model) error {
	f.createdModels++
	for _, m := range mm {
		if !f.tables[m.Ident] {
			return errors.New("table does not exist")
		}
		f.cached[m.Ident] = true
	}
	return nil
}
func (f *fakeCacheConn) DeleteModel(context.Context, ...*Model) error { return nil }
func (f *fakeCacheConn) UpdateModel(_ context.Context, _, new *Model) error {
	f.cached[new.Ident] = true
	return nil
}
func (f *fakeCacheConn) AssertSchemaAlterations(_ context.Context, m *Model, _ ...*Alteration) ([]*Alteration, error) {
	f.alterationCall++
	if !f.tables[m.Ident] {
		return []*Alteration{{ModelAdd: &ModelAdd{Model: m}}}, nil
	}
	return nil, nil
}
func (f *fakeCacheConn) ApplyAlteration(context.Context, *Model, ...*Alteration) []error {
	return nil
}

func TestReplaceConnectionRewarmsModelCache(t *testing.T) {
	req := require.New(t)
	ctx := context.Background()
	id.Init(ctx)

	var conns []*fakeCacheConn
	RegisterConnector(func(_ context.Context, _ string) (Connection, error) {
		c := &fakeCacheConn{tables: map[string]bool{"existing_events": true}, cached: map[string]bool{}}
		conns = append(conns, c)
		return c, nil
	}, "daltest_rewarm")

	svc, err := New(zap.NewNop(), false)
	req.NoError(err)

	const connID = 55
	mkWrap := func() *ConnectionWrap {
		return MakeConnection(connID, nil, ConnectionParams{
			Type:   "corteza::dal:connection:dsn",
			Params: map[string]any{"dsn": "daltest_rewarm://localhost/db"},
		}, ConnectionConfig{Label: "rewarm"})
	}

	req.NoError(svc.ReplaceConnection(ctx, mkWrap(), false))
	_, err = svc.ReplaceModel(ctx, nil, &Model{
		ConnectionID: connID,
		ResourceID:   200,
		ResourceType: "corteza::compose:module",
		Resource:     "corteza::compose:module/1/200",
		Ident:        "existing_events",
	})
	req.NoError(err)
	// Модель без таблицы в БД (ожидает modelAdd) не должна создаваться автоматически
	_, err = svc.ReplaceModel(ctx, nil, &Model{
		ConnectionID: connID,
		ResourceID:   201,
		ResourceType: "corteza::compose:module",
		Resource:     "corteza::compose:module/1/201",
		Ident:        "pending_events",
	})
	req.NoError(err)

	// Меняем DSN -> ReplaceConnection создаёт новый драйвер с пустым кэшем
	req.NoError(svc.ReplaceConnection(ctx, mkWrap(), false))
	req.Len(conns, 2)
	req.True(conns[1].cached["existing_events"], "existing table must be re-cached on new driver")
	req.False(conns[1].cached["pending_events"], "pending modelAdd must not be auto-created")

	cnt, err := svc.Count(ctx, ModelRef{ConnectionID: connID, ResourceID: 200}, nil, nil)
	req.NoError(err)
	req.Equal(uint(7), cnt)
}
