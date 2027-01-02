package rdbms

// Store implementation for systemLicenseState (license state singleton).
//
// Hand-written adapter (specs/010-namespace-agent-licensing): the types,
// queries and filters it relies on come from the regular codegen
// (store/*.gen.go). Model has no DeletedAt — deletes are physical.
//
// LockLicenseState — транзакционная блокировка singleton-строки (id = 1):
// первый оператор любой транзакции, меняющей слоты/активацию, до любых
// SELECT (обоснование — D-6 research.md). Не входит в store.Storer.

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

var _ store.LicenseStates = &Store{}

// LockLicenseState блокирует singleton-строку состояния лицензии обновлением
// updated_at по id = 1. Выполняется первым оператором транзакции; 0 затронутых
// строк (нет singleton) — ошибка, продолжать без блокировки нельзя.
func (s *Store) LockLicenseState(ctx context.Context, at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}

	res, err := s.ExecR(ctx, s.Dialect.GOQU().Update("system_license_state").
		Set(goqu.Record{"updated_at": at}).
		Where(goqu.I("id").Eq(1)))
	if err != nil {
		return err
	}

	c, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if c != 1 {
		return fmt.Errorf("lock license state: expected 1 row updated, got %d", c)
	}

	return nil
}

// CreateLicenseState creates one or more rows in the system_license_state table
func (s *Store) CreateLicenseState(ctx context.Context, rr ...*systemType.LicenseState) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, licenseStateInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpdateLicenseState updates one or more existing entries in the system_license_state table
func (s *Store) UpdateLicenseState(ctx context.Context, rr ...*systemType.LicenseState) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, licenseStateUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpsertLicenseState updates one or more existing entries in the system_license_state table
func (s *Store) UpsertLicenseState(ctx context.Context, rr ...*systemType.LicenseState) (err error) {
	for i := range rr {
		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, licenseStateUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}

			err = s.Exec(ctx, licenseStateInsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		} else {
			err = s.Exec(ctx, licenseStateUpsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		}
	}

	return
}

// DeleteLicenseState deletes one or more entries from the system_license_state table
func (s *Store) DeleteLicenseState(ctx context.Context, rr ...*systemType.LicenseState) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, licenseStateDeleteQuery(s.Dialect.GOQU(), licenseStatePrimaryKeys(rr[i]))); err != nil {
			return
		}
	}

	return nil
}

// DeleteLicenseStateByID deletes a single entry from the system_license_state table
func (s *Store) DeleteLicenseStateByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, licenseStateDeleteQuery(s.Dialect.GOQU(), goqu.Ex{
		"id": id,
	}))
}

// TruncateLicenseStates deletes all rows from the system_license_state table
func (s *Store) TruncateLicenseStates(ctx context.Context) error {
	return s.Exec(ctx, licenseStateTruncateQuery(s.Dialect.GOQU()))
}

// SearchLicenseStates returns (filtered) set of LicenseStates
func (s *Store) SearchLicenseStates(ctx context.Context, f systemType.LicenseStateFilter) (set systemType.LicenseStateSet, _ systemType.LicenseStateFilter, err error) {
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
		f.Sort = append(f.Sort, &filter.SortExpr{
			Column:     "id",
			Descending: f.Sort.LastDescending(),
		})
	}

	sort := f.Sort.Clone()
	if f.PageCursor != nil && f.PageCursor.ROrder {
		sort.Reverse()
	}

	set, f.PrevPage, f.NextPage, err = s.fetchFullPageOfLicenseStates(ctx, f, sort)
	f.PageCursor = nil
	if err != nil {
		return nil, f, err
	}

	if f.IncTotal {
		f.Total = len(set)

		if f.Limit > 0 && uint(len(set)) == f.Limit {
			limit := f.Limit
			f.Limit = 0
			var navSet systemType.LicenseStateSet
			if navSet, _, _, err = s.fetchFullPageOfLicenseStates(ctx, f, sort); err != nil {
				return
			} else {
				f.Total = len(navSet)
				f.Limit = limit
			}
		}
	}

	return set, f, err
}

// fetchFullPageOfLicenseStates collects all requested results.
func (s *Store) fetchFullPageOfLicenseStates(
	ctx context.Context,
	filter systemType.LicenseStateFilter,
	sort filter.SortExprSet,
) (set []*systemType.LicenseState, prev, next *filter.PagingCursor, err error) {
	var (
		aux []*systemType.LicenseState

		reversedOrder = filter.PageCursor != nil && filter.PageCursor.ROrder

		limit = filter.Limit

		reqItems = filter.Limit

		hasPrev = filter.PageCursor != nil

		hasNext bool

		tryFilter systemType.LicenseStateFilter
	)

	set = make([]*systemType.LicenseState, 0, DefaultSliceCapacity)

	for try := 0; try < MaxRefetches; try++ {
		tryFilter = filter
		tryFilter.Sort = sort

		if limit > 0 {
			tryFilter.Limit = limit + 1
		}

		if aux, hasNext, err = s.QueryLicenseStates(ctx, tryFilter); err != nil {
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

			tryFilter.PageCursor = s.collectLicenseStateCursorValues(set[collected-1], filter.Sort...)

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
		prev = s.collectLicenseStateCursorValues(set[0], filter.Sort...)
		prev.ROrder = true
		prev.LThen = !filter.Sort.Reversed()
	}

	if hasNext {
		next = s.collectLicenseStateCursorValues(set[collected-1], filter.Sort...)
		next.LThen = filter.Sort.Reversed()
	}

	return set, prev, next, nil
}

// QueryLicenseStates queries the database, converts and checks each row and returns collected set
func (s *Store) QueryLicenseStates(
	ctx context.Context,
	f systemType.LicenseStateFilter,
) (_ []*systemType.LicenseState, more bool, err error) {
	var (
		ok bool

		set         = make([]*systemType.LicenseState, 0, DefaultSliceCapacity)
		res         *systemType.LicenseState
		aux         *auxLicenseState
		rows        *sql.Rows
		count       uint
		expr, tExpr []goqu.Expression

		sortExpr []exp.OrderedExpression
	)

	if s.Filters.LicenseState != nil {
		tExpr, f, err = s.Filters.LicenseState(s, f)
	} else {
		tExpr, f, err = LicenseStateFilter(s.Dialect, f)
	}

	if err != nil {
		err = fmt.Errorf("could not generate filter expression for LicenseState: %w", err)
		return
	}

	expr = append(expr, tExpr...)

	if f.PageCursor != nil {
		if tExpr, err = cursorWithSorting(f.PageCursor, s.sortableLicenseStateFields()); err != nil {
			return
		} else {
			expr = append(expr, tExpr...)
		}
	}

	query := licenseStateSelectQuery(s.Dialect.GOQU()).Where(expr...)

	if sortExpr, err = order(f.Sort, s.sortableLicenseStateFields()); err != nil {
		err = fmt.Errorf("could not generate order expression for LicenseState: %w", err)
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
		err = fmt.Errorf("could not query LicenseState: %w", err)
		return
	}

	if err = rows.Err(); err != nil {
		err = fmt.Errorf("could not query LicenseState: %w", err)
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
			err = fmt.Errorf("could not query LicenseState: %w", err)
			return
		}

		aux = new(auxLicenseState)
		if err = aux.scan(rows); err != nil {
			err = fmt.Errorf("could not scan rows for LicenseState: %w", err)
			return
		}

		count++
		if res, err = aux.decode(); err != nil {
			err = fmt.Errorf("could not decode LicenseState: %w", err)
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

// LookupLicenseStateByID searches for the license state singleton by ID
func (s *Store) LookupLicenseStateByID(ctx context.Context, id uint64) (_ *systemType.LicenseState, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxLicenseState)
		lookup = licenseStateSelectQuery(s.Dialect.GOQU()).Where(
			goqu.I("id").Eq(id),
		).Limit(1)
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

// sortableLicenseStateFields returns all sortable columns
func (Store) sortableLicenseStateFields() map[string]string {
	return map[string]string{
		"id":               "id",
		"lastObservedAt":   "last_observed_at",
		"last_observed_at": "last_observed_at",
		"updatedAt":        "updated_at",
		"updated_at":       "updated_at",
	}
}

// collectLicenseStateCursorValues collects values from the given resource and sets them to the cursor
func (s *Store) collectLicenseStateCursorValues(res *systemType.LicenseState, cc ...*filter.SortExpr) *filter.PagingCursor {
	var (
		cur = &filter.PagingCursor{LThen: filter.SortExprSet(cc).Reversed()}

		hasUnique bool

		pkID bool

		collect = func(cc ...*filter.SortExpr) {
			getVal := func(col string) interface{} {
				switch col {
				case "id":
					pkID = true
					return res.ID
				case "lastObservedAt":
					return res.LastObservedAt
				case "updatedAt":
					return res.UpdatedAt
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

	_ = hasUnique

	collect(cc...)
	if !hasUnique || !pkID {
		collect(&filter.SortExpr{Column: "id", Descending: false})
	}

	return cur
}
