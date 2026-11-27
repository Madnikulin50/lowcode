package rdbms

// Store implementation for systemVaultItems (vault items).
//
// Mirrors the composeRecordDraft section; the types, queries and filters
// it relies on come from the regular codegen (store/*.gen.go).

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/modern-go/reflect2"
)

var _ store.VaultItems = &Store{}

// CreateVaultItem creates one or more rows in the system_vault_items table
//
// This function is auto-generated
func (s *Store) CreateVaultItem(ctx context.Context, rr ...*systemType.VaultItem) (err error) {
	for i := range rr {
		if err = s.checkVaultItemConstraints(ctx, rr[i]); err != nil {
			return
		}

		if err = s.Exec(ctx, vaultItemInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpdateVaultItem updates one or more existing entries in the system_vault_items table
//
// This function is auto-generated
func (s *Store) UpdateVaultItem(ctx context.Context, rr ...*systemType.VaultItem) (err error) {
	for i := range rr {
		if err = s.checkVaultItemConstraints(ctx, rr[i]); err != nil {
			return
		}

		if err = s.Exec(ctx, vaultItemUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpsertVaultItem updates one or more existing entries in the system_vault_items table
//
// This function is auto-generated
func (s *Store) UpsertVaultItem(ctx context.Context, rr ...*systemType.VaultItem) (err error) {
	for i := range rr {
		if err = s.checkVaultItemConstraints(ctx, rr[i]); err != nil {
			return
		}

		// @todo this solution is ok for now but could be problematic when we start
		// batching together DB operations.
		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, vaultItemUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}

			err = s.Exec(ctx, vaultItemInsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		} else {
			err = s.Exec(ctx, vaultItemUpsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		}
	}

	return
}

// DeleteVaultItem deletes one or more entries from the system_vault_items table
//
// This function is auto-generated
func (s *Store) DeleteVaultItem(ctx context.Context, rr ...*systemType.VaultItem) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, vaultItemDeleteQuery(s.Dialect.GOQU(), vaultItemPrimaryKeys(rr[i]))); err != nil {
			return
		}
	}

	return nil
}

// DeleteVaultItemByID deletes a single entry from the system_vault_items table
//
// This function is auto-generated
func (s *Store) DeleteVaultItemByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, vaultItemDeleteQuery(s.Dialect.GOQU(), goqu.Ex{
		"id": id,
	}))
}

// TruncateVaultItems deletes all rows from the system_vault_items table
func (s *Store) TruncateVaultItems(ctx context.Context) error {
	return s.Exec(ctx, vaultItemTruncateQuery(s.Dialect.GOQU()))
}

// SearchVaultItems returns (filtered) set of VaultItems
//
// This function is auto-generated
func (s *Store) SearchVaultItems(ctx context.Context, f systemType.VaultItemFilter) (set systemType.VaultItemSet, _ systemType.VaultItemFilter, err error) {
	// Cleanup unwanted cursor values (only relevant is f.PageCursor, next&prev are reset and returned)
	f.PrevPage, f.NextPage = nil, nil

	if f.PageCursor != nil {
		if f.IncPageNavigation || f.IncTotal {
			return nil, f, fmt.Errorf("not allowed to fetch page navigation or total item count with page cursor")
		}

		if f.Sort, err = f.PageCursor.Sort(f.Sort); err != nil {
			return
		}
	}

	// Make sure results are always sorted at least by primary keys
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

	set, f.PrevPage, f.NextPage, err = s.fetchFullPageOfVaultItems(ctx, f, sort)
	f.PageCursor = nil
	if err != nil {
		return nil, f, err
	}

	if f.IncTotal {
		f.Total = len(set)

		if f.Limit > 0 && uint(len(set)) == f.Limit {
			limit := f.Limit
			f.Limit = 0
			var navSet systemType.VaultItemSet
			if navSet, _, _, err = s.fetchFullPageOfVaultItems(ctx, f, sort); err != nil {
				return
			} else {
				f.Total = len(navSet)
				f.Limit = limit
			}
		}
	}

	return set, f, nil
}

// fetchFullPageOfVaultItems collects all requested results.
//
// This function is auto-generated
func (s *Store) fetchFullPageOfVaultItems(
	ctx context.Context,
	filter systemType.VaultItemFilter,
	sort filter.SortExprSet,
) (set []*systemType.VaultItem, prev, next *filter.PagingCursor, err error) {
	var (
		aux []*systemType.VaultItem

		reversedOrder = filter.PageCursor != nil && filter.PageCursor.ROrder

		limit = filter.Limit

		reqItems = filter.Limit

		hasPrev = filter.PageCursor != nil

		hasNext bool

		tryFilter systemType.VaultItemFilter
	)

	set = make([]*systemType.VaultItem, 0, DefaultSliceCapacity)

	for try := 0; try < MaxRefetches; try++ {
		tryFilter = filter
		tryFilter.Sort = sort

		if limit > 0 {
			tryFilter.Limit = limit + 1
		}

		if aux, hasNext, err = s.QueryVaultItems(ctx, tryFilter); err != nil {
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

			tryFilter.PageCursor = s.collectVaultItemCursorValues(set[collected-1], filter.Sort...)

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
		prev = s.collectVaultItemCursorValues(set[0], filter.Sort...)
		prev.ROrder = true
		prev.LThen = !filter.Sort.Reversed()
	}

	if hasNext {
		next = s.collectVaultItemCursorValues(set[collected-1], filter.Sort...)
		next.LThen = filter.Sort.Reversed()
	}

	return set, prev, next, nil
}

// QueryVaultItems queries the database, converts and checks each row and returns collected set
//
// This function is auto-generated
func (s *Store) QueryVaultItems(
	ctx context.Context,
	f systemType.VaultItemFilter,
) (_ []*systemType.VaultItem, more bool, err error) {
	var (
		ok bool

		set         = make([]*systemType.VaultItem, 0, DefaultSliceCapacity)
		res         *systemType.VaultItem
		aux         *auxVaultItem
		rows        *sql.Rows
		count       uint
		expr, tExpr []goqu.Expression

		sortExpr []exp.OrderedExpression
	)

	if s.Filters.VaultItem != nil {
		// extended filter set
		tExpr, f, err = s.Filters.VaultItem(s, f)
	} else {
		// using generated filter
		tExpr, f, err = VaultItemFilter(s.Dialect, f)
	}

	if err != nil {
		err = fmt.Errorf("could not generate filter expression for VaultItem: %w", err)
		return
	}

	expr = append(expr, tExpr...)

	// paging feature is enabled
	if f.PageCursor != nil {
		if tExpr, err = cursorWithSorting(f.PageCursor, s.sortableVaultItemFields()); err != nil {
			return
		} else {
			expr = append(expr, tExpr...)
		}
	}

	query := vaultItemSelectQuery(s.Dialect.GOQU()).Where(expr...)

	// sorting feature is enabled
	if sortExpr, err = order(f.Sort, s.sortableVaultItemFields()); err != nil {
		err = fmt.Errorf("could not generate order expression for VaultItem: %w", err)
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
		err = fmt.Errorf("could not query VaultItem: %w", err)
		return
	}

	if err = rows.Err(); err != nil {
		err = fmt.Errorf("could not query VaultItem: %w", err)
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
			err = fmt.Errorf("could not query VaultItem: %w", err)
			return
		}

		aux = new(auxVaultItem)
		if err = aux.scan(rows); err != nil {
			err = fmt.Errorf("could not scan rows for VaultItem: %w", err)
			return
		}

		count++
		if res, err = aux.decode(); err != nil {
			err = fmt.Errorf("could not decode VaultItem: %w", err)
			return
		}

		// check fn set, call it and see if it passed the test
		// if not, skip the item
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

// LookupVaultItemByID searches for a vault item by ID
//
// This function is auto-generated
func (s *Store) LookupVaultItemByID(ctx context.Context, id uint64) (_ *systemType.VaultItem, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxVaultItem)
		lookup = vaultItemSelectQuery(s.Dialect.GOQU()).Where(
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

// sortableVaultItemFields returns all sortable columns
//
// This function is auto-generated
func (Store) sortableVaultItemFields() map[string]string {
	return map[string]string{
		"created_at": "created_at",
		"createdat":  "created_at",
		"id":         "id",
		"updated_at": "updated_at",
		"updatedat":  "updated_at",
	}
}

// collectVaultItemCursorValues collects values from the given resource and sets them to the cursor
// to be used for pagination
//
// This function is auto-generated
func (s *Store) collectVaultItemCursorValues(res *systemType.VaultItem, cc ...*filter.SortExpr) *filter.PagingCursor {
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

	_ = hasUnique

	collect(cc...)
	if !hasUnique || !pkID {
		collect(&filter.SortExpr{Column: "id", Descending: false})
	}

	return cur
}

// checkVaultItemConstraints performs lookups (on valid) resource to check if any of the values on unique fields
// already exists in the store
//
// This function is auto-generated
func (s *Store) checkVaultItemConstraints(ctx context.Context, res *systemType.VaultItem) (err error) {
	return nil
}
