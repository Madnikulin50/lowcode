package rdbms

// Store implementation for systemAiWorkerRuns (AI worker entities).
//
// Mirrors the systemVaultItems section; the types, queries and filters
// it relies on come from the regular codegen (store/*.gen.go).

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/modern-go/reflect2"
)

var _ store.AiWorkerRuns = &Store{}

func (s *Store) CreateAiWorkerRun(ctx context.Context, rr ...*systemType.AiWorkerRun) (err error) {
	for i := range rr {
		if err = s.checkAiWorkerRunConstraints(ctx, rr[i]); err != nil {
			return
		}
		if err = s.Exec(ctx, aiWorkerRunInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}
	return
}

func (s *Store) UpdateAiWorkerRun(ctx context.Context, rr ...*systemType.AiWorkerRun) (err error) {
	for i := range rr {
		if err = s.checkAiWorkerRunConstraints(ctx, rr[i]); err != nil {
			return
		}
		if err = s.Exec(ctx, aiWorkerRunUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}
	return
}

func (s *Store) UpsertAiWorkerRun(ctx context.Context, rr ...*systemType.AiWorkerRun) (err error) {
	for i := range rr {
		if err = s.checkAiWorkerRunConstraints(ctx, rr[i]); err != nil {
			return
		}
		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, aiWorkerRunUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}
			err = s.Exec(ctx, aiWorkerRunInsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		} else {
			err = s.Exec(ctx, aiWorkerRunUpsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		}
	}
	return
}

func (s *Store) DeleteAiWorkerRun(ctx context.Context, rr ...*systemType.AiWorkerRun) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, aiWorkerRunDeleteQuery(s.Dialect.GOQU(), aiWorkerRunPrimaryKeys(rr[i]))); err != nil {
			return
		}
	}
	return nil
}

func (s *Store) DeleteAiWorkerRunByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, aiWorkerRunDeleteQuery(s.Dialect.GOQU(), goqu.Ex{"id": id}))
}

func (s *Store) TruncateAiWorkerRuns(ctx context.Context) error {
	return s.Exec(ctx, aiWorkerRunTruncateQuery(s.Dialect.GOQU()))
}

func (s *Store) SearchAiWorkerRuns(ctx context.Context, f systemType.AiWorkerRunFilter) (set systemType.AiWorkerRunSet, _ systemType.AiWorkerRunFilter, err error) {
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

	set, f.PrevPage, f.NextPage, err = s.fetchFullPageOfAiWorkerRuns(ctx, f, sort)
	f.PageCursor = nil
	if err != nil {
		return nil, f, err
	}

	if f.IncTotal {
		f.Total = len(set)
		if f.Limit > 0 && uint(len(set)) == f.Limit {
			limit := f.Limit
			f.Limit = 0
			var navSet systemType.AiWorkerRunSet
			if navSet, _, _, err = s.fetchFullPageOfAiWorkerRuns(ctx, f, sort); err != nil {
				return
			} else {
				f.Total = len(navSet)
				f.Limit = limit
			}
		}
	}

	return set, f, nil
}

func (s *Store) fetchFullPageOfAiWorkerRuns(
	ctx context.Context,
	filter systemType.AiWorkerRunFilter,
	sort filter.SortExprSet,
) (set []*systemType.AiWorkerRun, prev, next *filter.PagingCursor, err error) {
	var (
		aux []*systemType.AiWorkerRun

		reversedOrder = filter.PageCursor != nil && filter.PageCursor.ROrder
		limit         = filter.Limit
		reqItems      = filter.Limit
		hasPrev       = filter.PageCursor != nil
		hasNext       bool
		tryFilter     systemType.AiWorkerRunFilter
	)

	set = make([]*systemType.AiWorkerRun, 0, DefaultSliceCapacity)

	for try := 0; try < MaxRefetches; try++ {
		tryFilter = filter
		tryFilter.Sort = sort
		if limit > 0 {
			tryFilter.Limit = limit + 1
		}

		if aux, hasNext, err = s.QueryAiWorkerRuns(ctx, tryFilter); err != nil {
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
			tryFilter.PageCursor = s.collectAiWorkerRunCursorValues(set[collected-1], filter.Sort...)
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
		prev = s.collectAiWorkerRunCursorValues(set[0], filter.Sort...)
		prev.ROrder = true
		prev.LThen = !filter.Sort.Reversed()
	}
	if hasNext {
		next = s.collectAiWorkerRunCursorValues(set[collected-1], filter.Sort...)
		next.LThen = filter.Sort.Reversed()
	}

	return set, prev, next, nil
}

func (s *Store) QueryAiWorkerRuns(
	ctx context.Context,
	f systemType.AiWorkerRunFilter,
) (_ []*systemType.AiWorkerRun, more bool, err error) {
	var (
		ok bool

		set         = make([]*systemType.AiWorkerRun, 0, DefaultSliceCapacity)
		res         *systemType.AiWorkerRun
		aux         *auxAiWorkerRun
		rows        *sql.Rows
		count       uint
		expr, tExpr []goqu.Expression

		sortExpr []exp.OrderedExpression
	)

	if s.Filters.AiWorkerRun != nil {
		tExpr, f, err = s.Filters.AiWorkerRun(s, f)
	} else {
		tExpr, f, err = AiWorkerRunFilter(s.Dialect, f)
	}
	if err != nil {
		err = fmt.Errorf("could not generate filter expression for AiWorkerRun: %w", err)
		return
	}
	expr = append(expr, tExpr...)

	if f.PageCursor != nil {
		if tExpr, err = cursorWithSorting(f.PageCursor, s.sortableAiWorkerRunFields()); err != nil {
			return
		} else {
			expr = append(expr, tExpr...)
		}
	}

	query := aiWorkerRunSelectQuery(s.Dialect.GOQU()).Where(expr...)

	if sortExpr, err = order(f.Sort, s.sortableAiWorkerRunFields()); err != nil {
		err = fmt.Errorf("could not generate order expression for AiWorkerRun: %w", err)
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
		err = fmt.Errorf("could not query AiWorkerRun: %w", err)
		return
	}
	if err = rows.Err(); err != nil {
		err = fmt.Errorf("could not query AiWorkerRun: %w", err)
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
			err = fmt.Errorf("could not query AiWorkerRun: %w", err)
			return
		}

		aux = new(auxAiWorkerRun)
		if err = aux.scan(rows); err != nil {
			err = fmt.Errorf("could not scan rows for AiWorkerRun: %w", err)
			return
		}

		count++
		if res, err = aux.decode(); err != nil {
			err = fmt.Errorf("could not decode AiWorkerRun: %w", err)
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

func (s *Store) LookupAiWorkerRunByID(ctx context.Context, id uint64) (_ *systemType.AiWorkerRun, err error) {
	return s.lookupAiWorkerRun(ctx, goqu.I("id").Eq(id))
}

func (s *Store) lookupAiWorkerRun(ctx context.Context, expr ...goqu.Expression) (_ *systemType.AiWorkerRun, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxAiWorkerRun)
		lookup = aiWorkerRunSelectQuery(s.Dialect.GOQU()).Where(expr...).Limit(1)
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

func (Store) sortableAiWorkerRunFields() map[string]string {
	return map[string]string{
		"id":             "id",
		"subject_handle": "subject_handle",
		"subjecthandle":  "subject_handle",
		"status":         "status",
		"created_at":     "created_at",
		"createdat":      "created_at",
	}
}

func (s *Store) collectAiWorkerRunCursorValues(res *systemType.AiWorkerRun, cc ...*filter.SortExpr) *filter.PagingCursor {
	var (
		cur  = &filter.PagingCursor{LThen: filter.SortExprSet(cc).Reversed()}
		pkID bool

		collect = func(cc ...*filter.SortExpr) {
			getVal := func(col string) interface{} {
				switch col {
				case "id":
					pkID = true
					return res.ID
				case "subjectHandle":
					return res.SubjectHandle
				case "status":
					return res.Status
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
	if !pkID {
		collect(&filter.SortExpr{Column: "id", Descending: false})
	}
	return cur
}

func (s *Store) checkAiWorkerRunConstraints(_ context.Context, _ *systemType.AiWorkerRun) error {
	return nil
}

// DeleteAiWorkerRunsBefore removes journal entries created before the given
// unix time (retention job). Journal rows are otherwise immutable.
func (s *Store) DeleteAiWorkerRunsBefore(ctx context.Context, beforeUnix int64) error {
	cutoff := time.Unix(beforeUnix, 0).UTC()
	return s.Exec(ctx, aiWorkerRunDeleteQuery(s.Dialect.GOQU(), goqu.C("created_at").Lt(cutoff)))
}
