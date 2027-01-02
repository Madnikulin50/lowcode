package rdbms

// Store implementation for systemAiWorkerPipelines (AI worker entities).
//
// Mirrors the systemVaultItems section; the types, queries and filters
// it relies on come from the regular codegen (store/*.gen.go).

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/modern-go/reflect2"
)

var _ store.AiWorkerPipelines = &Store{}

func (s *Store) CreateAiWorkerPipeline(ctx context.Context, rr ...*systemType.AiWorkerPipeline) (err error) {
	for i := range rr {
		if err = s.checkAiWorkerPipelineConstraints(ctx, rr[i]); err != nil {
			return
		}
		if err = s.Exec(ctx, aiWorkerPipelineInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}
	return
}

func (s *Store) UpdateAiWorkerPipeline(ctx context.Context, rr ...*systemType.AiWorkerPipeline) (err error) {
	for i := range rr {
		if err = s.checkAiWorkerPipelineConstraints(ctx, rr[i]); err != nil {
			return
		}
		if err = s.Exec(ctx, aiWorkerPipelineUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}
	return
}

func (s *Store) UpsertAiWorkerPipeline(ctx context.Context, rr ...*systemType.AiWorkerPipeline) (err error) {
	for i := range rr {
		if err = s.checkAiWorkerPipelineConstraints(ctx, rr[i]); err != nil {
			return
		}
		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, aiWorkerPipelineUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}
			err = s.Exec(ctx, aiWorkerPipelineInsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		} else {
			err = s.Exec(ctx, aiWorkerPipelineUpsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		}
	}
	return
}

func (s *Store) DeleteAiWorkerPipeline(ctx context.Context, rr ...*systemType.AiWorkerPipeline) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, aiWorkerPipelineDeleteQuery(s.Dialect.GOQU(), aiWorkerPipelinePrimaryKeys(rr[i]))); err != nil {
			return
		}
	}
	return nil
}

func (s *Store) DeleteAiWorkerPipelineByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, aiWorkerPipelineDeleteQuery(s.Dialect.GOQU(), goqu.Ex{"id": id}))
}

func (s *Store) TruncateAiWorkerPipelines(ctx context.Context) error {
	return s.Exec(ctx, aiWorkerPipelineTruncateQuery(s.Dialect.GOQU()))
}

func (s *Store) SearchAiWorkerPipelines(ctx context.Context, f systemType.AiWorkerPipelineFilter) (set systemType.AiWorkerPipelineSet, _ systemType.AiWorkerPipelineFilter, err error) {
	f.PrevPage, f.NextPage = nil, nil

	if f.PageCursor != nil {
		if f.IncPageNavigation || f.IncTotal {
			return nil, f, fmt.Errorf("not allowed to fetch page navigation or total item count with page cursor")
		}
		if f.Sort, err = f.PageCursor.Sort(f.Sort); err != nil {
			return
		}
	}

	if f.Sort.Get("id") == nil {
		f.Sort = append(f.Sort, &filter.SortExpr{Column: "id", Descending: f.Sort.LastDescending()})
	}

	sort := f.Sort.Clone()
	if f.PageCursor != nil && f.PageCursor.ROrder {
		sort.Reverse()
	}

	set, f.PrevPage, f.NextPage, err = s.fetchFullPageOfAiWorkerPipelines(ctx, f, sort)
	f.PageCursor = nil
	if err != nil {
		return nil, f, err
	}

	if f.IncTotal {
		f.Total = len(set)
		if f.Limit > 0 && uint(len(set)) == f.Limit {
			limit := f.Limit
			f.Limit = 0
			var navSet systemType.AiWorkerPipelineSet
			if navSet, _, _, err = s.fetchFullPageOfAiWorkerPipelines(ctx, f, sort); err != nil {
				return
			} else {
				f.Total = len(navSet)
				f.Limit = limit
			}
		}
	}

	return set, f, nil
}

func (s *Store) fetchFullPageOfAiWorkerPipelines(
	ctx context.Context,
	filter systemType.AiWorkerPipelineFilter,
	sort filter.SortExprSet,
) (set []*systemType.AiWorkerPipeline, prev, next *filter.PagingCursor, err error) {
	var (
		aux []*systemType.AiWorkerPipeline

		reversedOrder = filter.PageCursor != nil && filter.PageCursor.ROrder
		limit         = filter.Limit
		reqItems      = filter.Limit
		hasPrev       = filter.PageCursor != nil
		hasNext       bool
		tryFilter     systemType.AiWorkerPipelineFilter
	)

	set = make([]*systemType.AiWorkerPipeline, 0, DefaultSliceCapacity)

	for try := 0; try < MaxRefetches; try++ {
		tryFilter = filter
		tryFilter.Sort = sort
		if limit > 0 {
			tryFilter.Limit = limit + 1
		}

		if aux, hasNext, err = s.QueryAiWorkerPipelines(ctx, tryFilter); err != nil {
			return nil, nil, nil, err
		}
		if len(aux) == 0 {
			break
		}

		set = append(set, aux...)
		if reqItems == 0 || !hasNext {
			break
		}

		collected := uint(len(set))
		if reqItems > collected {
			limit = reqItems - collected
			if limit < MinEnsureFetchLimit {
				limit = MinEnsureFetchLimit
			}
			tryFilter.PageCursor = s.collectAiWorkerPipelineCursorValues(set[collected-1], filter.Sort...)
			tryFilter.PageCursor.LThen = filter.Sort.Reversed()
			continue
		}

		if reqItems < collected {
			set = set[:reqItems]
		}
		break
	}

	collected := len(set)
	if collected == 0 {
		return nil, nil, nil, nil
	}

	if reversedOrder {
		for i, j := 0, collected-1; i < j; i, j = i+1, j-1 {
			set[i], set[j] = set[j], set[i]
		}
		hasPrev, hasNext = hasNext, hasPrev
	}

	if hasPrev {
		prev = s.collectAiWorkerPipelineCursorValues(set[0], filter.Sort...)
		prev.ROrder = true
		prev.LThen = !filter.Sort.Reversed()
	}
	if hasNext {
		next = s.collectAiWorkerPipelineCursorValues(set[collected-1], filter.Sort...)
		next.LThen = filter.Sort.Reversed()
	}

	return set, prev, next, nil
}

func (s *Store) QueryAiWorkerPipelines(
	ctx context.Context,
	f systemType.AiWorkerPipelineFilter,
) (_ []*systemType.AiWorkerPipeline, more bool, err error) {
	var (
		ok bool

		set         = make([]*systemType.AiWorkerPipeline, 0, DefaultSliceCapacity)
		res         *systemType.AiWorkerPipeline
		aux         *auxAiWorkerPipeline
		rows        *sql.Rows
		count       uint
		expr, tExpr []goqu.Expression

		sortExpr []exp.OrderedExpression
	)

	if s.Filters.AiWorkerPipeline != nil {
		tExpr, f, err = s.Filters.AiWorkerPipeline(s, f)
	} else {
		tExpr, f, err = AiWorkerPipelineFilter(s.Dialect, f)
	}
	if err != nil {
		err = fmt.Errorf("could not generate filter expression for AiWorkerPipeline: %w", err)
		return
	}
	expr = append(expr, tExpr...)

	if f.PageCursor != nil {
		if tExpr, err = cursorWithSorting(f.PageCursor, s.sortableAiWorkerPipelineFields()); err != nil {
			return
		} else {
			expr = append(expr, tExpr...)
		}
	}

	query := aiWorkerPipelineSelectQuery(s.Dialect.GOQU()).Where(expr...)

	if sortExpr, err = order(f.Sort, s.sortableAiWorkerPipelineFields()); err != nil {
		err = fmt.Errorf("could not generate order expression for AiWorkerPipeline: %w", err)
		return
	}
	if len(sortExpr) > 0 {
		query = query.Order(sortExpr...)
	}
	if f.Limit > 0 {
		query = query.Limit(f.Limit)
	}

	rows, err = s.Query(ctx, query)
	if err != nil {
		err = fmt.Errorf("could not query AiWorkerPipeline: %w", err)
		return
	}
	if err = rows.Err(); err != nil {
		err = fmt.Errorf("could not query AiWorkerPipeline: %w", err)
		return
	}

	defer func() {
		closeError := rows.Close()
		if err == nil {
			err = closeError
		}
	}()

	for rows.Next() {
		if err = rows.Err(); err != nil {
			err = fmt.Errorf("could not query AiWorkerPipeline: %w", err)
			return
		}

		aux = new(auxAiWorkerPipeline)
		if err = aux.scan(rows); err != nil {
			err = fmt.Errorf("could not scan rows for AiWorkerPipeline: %w", err)
			return
		}

		count++
		if res, err = aux.decode(); err != nil {
			err = fmt.Errorf("could not decode AiWorkerPipeline: %w", err)
			return
		}

		if f.Check != nil {
			if ok, err = f.Check(res); err != nil {
				return
			} else if !ok {
				continue
			}
		}

		set = append(set, res)
	}

	return set, f.Limit > 0 && count >= f.Limit, err
}

func (s *Store) LookupAiWorkerPipelineByID(ctx context.Context, id uint64) (_ *systemType.AiWorkerPipeline, err error) {
	return s.lookupAiWorkerPipeline(ctx, goqu.I("id").Eq(id))
}

func (s *Store) LookupAiWorkerPipelineByHandle(ctx context.Context, handle string) (_ *systemType.AiWorkerPipeline, err error) {
	return s.lookupAiWorkerPipeline(ctx, goqu.I("handle").Eq(handle), goqu.I("deleted_at").IsNull())
}

func (s *Store) lookupAiWorkerPipeline(ctx context.Context, expr ...goqu.Expression) (_ *systemType.AiWorkerPipeline, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxAiWorkerPipeline)
		lookup = aiWorkerPipelineSelectQuery(s.Dialect.GOQU()).Where(expr...).Limit(1)
	)

	rows, err = s.Query(ctx, lookup)
	if err != nil {
		return
	}
	defer func() {
		closeError := rows.Close()
		if err == nil {
			err = closeError
		}
	}()

	if err = rows.Err(); err != nil {
		return
	}
	if !rows.Next() {
		return nil, store.ErrNotFound.Stack(1)
	}
	if err = aux.scan(rows); err != nil {
		return
	}
	return aux.decode()
}

func (Store) sortableAiWorkerPipelineFields() map[string]string {
	return map[string]string{
		"id":         "id",
		"handle":     "handle",
		"name":       "name",
		"created_at": "created_at",
		"createdat":  "created_at",
		"updated_at": "updated_at",
		"updatedat":  "updated_at",
	}
}

func (s *Store) collectAiWorkerPipelineCursorValues(res *systemType.AiWorkerPipeline, cc ...*filter.SortExpr) *filter.PagingCursor {
	var (
		cur       = &filter.PagingCursor{LThen: filter.SortExprSet(cc).Reversed()}
		hasUnique bool
		pkID      bool

		collect = func(cc ...*filter.SortExpr) {
			getVal := func(col string) interface{} {
				switch col {
				case "id":
					pkID = true
					return res.ID
				case "handle":
					hasUnique = true
					return res.Handle
				case "updatedAt":
					return res.UpdatedAt
				case "createdAt":
					return res.CreatedAt
				}
				return nil
			}

			for _, c := range cc {
				switch c.Modifier() {
				case filter.COALESCE:
					var val interface{}
					for _, col := range c.Columns() {
						if reflect2.IsNil(val) {
							val = getVal(col)
						}
					}
					cur.SetModifier(c.Column, val, c.Descending, c.Modifier(), c.Columns()...)
				default:
					cur.Set(c.Column, getVal(c.Column), c.Descending)
				}
			}
		}
	)

	collect(cc...)
	if !hasUnique || !pkID {
		collect(&filter.SortExpr{Column: "id", Descending: false})
	}
	return cur
}

func (s *Store) checkAiWorkerPipelineConstraints(ctx context.Context, res *systemType.AiWorkerPipeline) (err error) {
	if res.DeletedAt != nil {
		return nil
	}
	if res.Handle != "" {
		ex, err := s.LookupAiWorkerPipelineByHandle(ctx, res.Handle)
		if err == nil && ex != nil && ex.ID != res.ID {
			return store.ErrNotUnique.Stack(1)
		} else if !errors.IsNotFound(err) {
			return err
		}
	}
	return nil
}
