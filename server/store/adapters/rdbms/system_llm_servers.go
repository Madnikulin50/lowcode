package rdbms

// Store implementation for systemLlmServers (LLM pool servers).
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

var _ store.LlmServers = &Store{}

func (s *Store) CreateLlmServer(ctx context.Context, rr ...*systemType.LlmServer) (err error) {
	for i := range rr {
		if err = s.checkLlmServerConstraints(ctx, rr[i]); err != nil {
			return
		}
		if err = s.Exec(ctx, llmServerInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}
	return
}

func (s *Store) UpdateLlmServer(ctx context.Context, rr ...*systemType.LlmServer) (err error) {
	for i := range rr {
		if err = s.checkLlmServerConstraints(ctx, rr[i]); err != nil {
			return
		}
		if err = s.Exec(ctx, llmServerUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}
	return
}

func (s *Store) UpsertLlmServer(ctx context.Context, rr ...*systemType.LlmServer) (err error) {
	for i := range rr {
		if err = s.checkLlmServerConstraints(ctx, rr[i]); err != nil {
			return
		}
		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, llmServerUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}
			err = s.Exec(ctx, llmServerInsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		} else {
			err = s.Exec(ctx, llmServerUpsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		}
	}
	return
}

func (s *Store) DeleteLlmServer(ctx context.Context, rr ...*systemType.LlmServer) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, llmServerDeleteQuery(s.Dialect.GOQU(), llmServerPrimaryKeys(rr[i]))); err != nil {
			return
		}
	}
	return nil
}

func (s *Store) DeleteLlmServerByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, llmServerDeleteQuery(s.Dialect.GOQU(), goqu.Ex{"id": id}))
}

func (s *Store) TruncateLlmServers(ctx context.Context) error {
	return s.Exec(ctx, llmServerTruncateQuery(s.Dialect.GOQU()))
}

func (s *Store) SearchLlmServers(ctx context.Context, f systemType.LlmServerFilter) (set systemType.LlmServerSet, _ systemType.LlmServerFilter, err error) {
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

	set, f.PrevPage, f.NextPage, err = s.fetchFullPageOfLlmServers(ctx, f, sort)
	f.PageCursor = nil
	if err != nil {
		return nil, f, err
	}

	if f.IncTotal {
		f.Total = len(set)
		if f.Limit > 0 && uint(len(set)) == f.Limit {
			limit := f.Limit
			f.Limit = 0
			var navSet systemType.LlmServerSet
			if navSet, _, _, err = s.fetchFullPageOfLlmServers(ctx, f, sort); err != nil {
				return
			} else {
				f.Total = len(navSet)
				f.Limit = limit
			}
		}
	}

	return set, f, nil
}

func (s *Store) fetchFullPageOfLlmServers(
	ctx context.Context,
	filter systemType.LlmServerFilter,
	sort filter.SortExprSet,
) (set []*systemType.LlmServer, prev, next *filter.PagingCursor, err error) {
	var (
		aux []*systemType.LlmServer

		reversedOrder = filter.PageCursor != nil && filter.PageCursor.ROrder
		limit         = filter.Limit
		reqItems      = filter.Limit
		hasPrev       = filter.PageCursor != nil
		hasNext       bool
		tryFilter     systemType.LlmServerFilter
	)

	set = make([]*systemType.LlmServer, 0, DefaultSliceCapacity)

	for try := 0; try < MaxRefetches; try++ {
		tryFilter = filter
		tryFilter.Sort = sort
		if limit > 0 {
			tryFilter.Limit = limit + 1
		}

		if aux, hasNext, err = s.QueryLlmServers(ctx, tryFilter); err != nil {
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
			tryFilter.PageCursor = s.collectLlmServerCursorValues(set[collected-1], filter.Sort...)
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
		prev = s.collectLlmServerCursorValues(set[0], filter.Sort...)
		prev.ROrder = true
		prev.LThen = !filter.Sort.Reversed()
	}
	if hasNext {
		next = s.collectLlmServerCursorValues(set[collected-1], filter.Sort...)
		next.LThen = filter.Sort.Reversed()
	}

	return set, prev, next, nil
}

func (s *Store) QueryLlmServers(
	ctx context.Context,
	f systemType.LlmServerFilter,
) (_ []*systemType.LlmServer, more bool, err error) {
	var (
		ok bool

		set         = make([]*systemType.LlmServer, 0, DefaultSliceCapacity)
		res         *systemType.LlmServer
		aux         *auxLlmServer
		rows        *sql.Rows
		count       uint
		expr, tExpr []goqu.Expression

		sortExpr []exp.OrderedExpression
	)

	if s.Filters.LlmServer != nil {
		tExpr, f, err = s.Filters.LlmServer(s, f)
	} else {
		tExpr, f, err = LlmServerFilter(s.Dialect, f)
	}
	if err != nil {
		err = fmt.Errorf("could not generate filter expression for LlmServer: %w", err)
		return
	}
	expr = append(expr, tExpr...)

	if f.PageCursor != nil {
		if tExpr, err = cursorWithSorting(f.PageCursor, s.sortableLlmServerFields()); err != nil {
			return
		} else {
			expr = append(expr, tExpr...)
		}
	}

	query := llmServerSelectQuery(s.Dialect.GOQU()).Where(expr...)

	if sortExpr, err = order(f.Sort, s.sortableLlmServerFields()); err != nil {
		err = fmt.Errorf("could not generate order expression for LlmServer: %w", err)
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
		err = fmt.Errorf("could not query LlmServer: %w", err)
		return
	}
	if err = rows.Err(); err != nil {
		err = fmt.Errorf("could not query LlmServer: %w", err)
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
			err = fmt.Errorf("could not query LlmServer: %w", err)
			return
		}

		aux = new(auxLlmServer)
		if err = aux.scan(rows); err != nil {
			err = fmt.Errorf("could not scan rows for LlmServer: %w", err)
			return
		}

		count++
		if res, err = aux.decode(); err != nil {
			err = fmt.Errorf("could not decode LlmServer: %w", err)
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

func (s *Store) LookupLlmServerByID(ctx context.Context, id uint64) (_ *systemType.LlmServer, err error) {
	return s.lookupLlmServer(ctx, goqu.I("id").Eq(id))
}

func (s *Store) LookupLlmServerByHandle(ctx context.Context, handle string) (_ *systemType.LlmServer, err error) {
	return s.lookupLlmServer(ctx, goqu.I("handle").Eq(handle), goqu.I("deleted_at").IsNull())
}

func (s *Store) LookupLlmServerByURL(ctx context.Context, url string) (_ *systemType.LlmServer, err error) {
	return s.lookupLlmServer(ctx, goqu.I("url").Eq(url), goqu.I("deleted_at").IsNull())
}

func (s *Store) lookupLlmServer(ctx context.Context, expr ...goqu.Expression) (_ *systemType.LlmServer, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxLlmServer)
		lookup = llmServerSelectQuery(s.Dialect.GOQU()).Where(expr...).Limit(1)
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

func (Store) sortableLlmServerFields() map[string]string {
	return map[string]string{
		"id":              "id",
		"handle":          "handle",
		"name":            "name",
		"priority":        "priority",
		"last_checked_at": "last_checked_at",
		"lastcheckedat":   "last_checked_at",
		"created_at":      "created_at",
		"createdat":       "created_at",
		"updated_at":      "updated_at",
		"updatedat":       "updated_at",
	}
}

func (s *Store) collectLlmServerCursorValues(res *systemType.LlmServer, cc ...*filter.SortExpr) *filter.PagingCursor {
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
				case "lastCheckedAt":
					return res.LastCheckedAt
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

func (s *Store) checkLlmServerConstraints(ctx context.Context, res *systemType.LlmServer) (err error) {
	if res.DeletedAt != nil {
		return nil
	}
	if res.Handle != "" {
		ex, err := s.LookupLlmServerByHandle(ctx, res.Handle)
		if err == nil && ex != nil && ex.ID != res.ID {
			return store.ErrNotUnique.Stack(1)
		} else if !errors.IsNotFound(err) {
			return err
		}
	}
	if res.URL != "" {
		ex, err := s.LookupLlmServerByURL(ctx, res.URL)
		if err == nil && ex != nil && ex.ID != res.ID {
			return store.ErrNotUnique.Stack(1)
		} else if !errors.IsNotFound(err) {
			return err
		}
	}
	return nil
}
