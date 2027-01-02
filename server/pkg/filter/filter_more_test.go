package filter

import (
	"testing"

	"github.com/madnikulin50/lowcode/server/pkg/ql"
	"github.com/stretchr/testify/require"
)

func TestGeneric(t *testing.T) {
	req := require.New(t)

	f := Generic()
	req.NotNil(f)
	req.Empty(f.Constraints())
	req.Empty(f.StateConstraints())
	req.Empty(f.MetaConstraints())
	req.Empty(f.Expression())
	req.Empty(f.OrderBy())
	req.Equal(uint(0), f.Limit())
	req.Nil(f.Cursor())
}

func TestWithConstraint(t *testing.T) {
	req := require.New(t)

	f := Generic(WithConstraint("name", "test"))
	req.Len(f.Constraints(), 1)
	req.Equal([]any{"test"}, f.Constraints()["name"])
}

func TestWithConstraints(t *testing.T) {
	req := require.New(t)

	constraints := map[string][]any{
		"a": {1, 2},
		"b": {3},
	}

	f := Generic(WithConstraints(constraints))
	req.Equal(constraints, f.Constraints())
}

func TestWithStateConstraint(t *testing.T) {
	req := require.New(t)

	f := Generic(WithStateConstraint("status", StateInclusive))
	req.Len(f.StateConstraints(), 1)
	req.Equal(StateInclusive, f.StateConstraints()["status"])
}

func TestWithStateConstraints(t *testing.T) {
	req := require.New(t)

	constraints := map[string]State{
		"status": StateInclusive,
		"archived": StateExcluded,
	}

	f := Generic(WithStateConstraints(constraints))
	req.Equal(constraints, f.StateConstraints())
}

func TestWithMetaConstraints(t *testing.T) {
	req := require.New(t)

	meta := map[string]any{
		"source": "api",
		"version": 2,
	}

	f := Generic(WithMetaConstraints(meta))
	req.Equal(meta, f.MetaConstraints())
}

func TestWithExpression(t *testing.T) {
	req := require.New(t)

	f := Generic(WithExpression("name = 'test'"))
	req.Equal("name = 'test'", f.Expression())
}

func TestWithExpressionEmpty(t *testing.T) {
	req := require.New(t)

	f := Generic(WithExpression(""))
	req.Empty(f.Expression())
}

func TestWithExpressionParsed(t *testing.T) {
	req := require.New(t)

	node := &ql.ASTNode{Ref: "eq"}
	f := Generic(WithExpressionParsed(node))
	req.Equal(node, f.ExpressionParsed())
}

func TestWithOrderBy(t *testing.T) {
	req := require.New(t)

	set := SortExprSet{&SortExpr{Column: "name", Descending: true}}
	f := Generic(WithOrderBy(set))
	req.Equal(set, f.OrderBy())
}

func TestWithLimit(t *testing.T) {
	req := require.New(t)

	f := Generic(WithLimit(10))
	req.Equal(uint(10), f.Limit())
}

func TestWithCursor(t *testing.T) {
	req := require.New(t)

	cursor := &PagingCursor{}
	f := Generic(WithCursor(cursor))
	req.Equal(cursor, f.Cursor())
}

func TestFilter_With(t *testing.T) {
	req := require.New(t)

	f := Generic().With(
		WithConstraint("a", 1),
		WithLimit(5),
	)

	req.Len(f.Constraints(), 1)
	req.Equal(uint(5), f.Limit())
}

func TestState_String(t *testing.T) {
	req := require.New(t)

	req.Equal("0", StateExcluded.String())
	req.Equal("1", StateInclusive.String())
	req.Equal("2", StateExclusive.String())
}

func TestFilter_AllOptions(t *testing.T) {
	req := require.New(t)

	cursor := &PagingCursor{}
	node := &ql.ASTNode{Ref: "test"}
	sortSet := SortExprSet{&SortExpr{Column: "id"}}

	f := Generic(
		WithConstraint("name", "test"),
		WithStateConstraint("status", StateInclusive),
		WithMetaConstraints(map[string]any{"src": "api"}),
		WithExpression("name = 'test'"),
		WithExpressionParsed(node),
		WithOrderBy(sortSet),
		WithLimit(20),
		WithCursor(cursor),
	)

	req.Equal(map[string][]any{"name": {"test"}}, f.Constraints())
	req.Equal(map[string]State{"status": StateInclusive}, f.StateConstraints())
	req.Equal(map[string]any{"src": "api"}, f.MetaConstraints())
	req.Equal("name = 'test'", f.Expression())
	req.Equal(node, f.ExpressionParsed())
	req.Equal(sortSet, f.OrderBy())
	req.Equal(uint(20), f.Limit())
	req.Equal(cursor, f.Cursor())
}
