package rdbms

// Store implementation for systemLicenseNamespaces (license namespace slots).
//
// Hand-written adapter (specs/010-namespace-agent-licensing): the types,
// queries and filters it relies on come from the regular codegen
// (store/*.gen.go). Model has no DeletedAt — deletes are physical.

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
	"github.com/modern-go/reflect2"
)

var _ store.LicenseNamespaces = &Store{}

// CreateLicenseNamespace creates one or more rows in the system_license_namespaces table
func (s *Store) CreateLicenseNamespace(ctx context.Context, rr ...*systemType.LicenseNamespace) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, licenseNamespaceInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpdateLicenseNamespace updates one or more existing entries in the system_license_namespaces table
func (s *Store) UpdateLicenseNamespace(ctx context.Context, rr ...*systemType.LicenseNamespace) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, licenseNamespaceUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpsertLicenseNamespace updates one or more existing entries in the system_license_namespaces table
func (s *Store) UpsertLicenseNamespace(ctx context.Context, rr ...*systemType.LicenseNamespace) (err error) {
	for i := range rr {
		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, licenseNamespaceUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}

			err = s.Exec(ctx, licenseNamespaceInsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		} else {
			err = s.Exec(ctx, licenseNamespaceUpsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		}
	}

	return
}

// DeleteLicenseNamespace deletes one or more entries from the system_license_namespaces table (physical delete)
func (s *Store) DeleteLicenseNamespace(ctx context.Context, rr ...*systemType.LicenseNamespace) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, licenseNamespaceDeleteQuery(s.Dialect.GOQU(), licenseNamespacePrimaryKeys(rr[i]))); err != nil {
			return
		}
	}

	return nil
}

// DeleteLicenseNamespaceByID deletes a single entry from the system_license_namespaces table (physical delete)
func (s *Store) DeleteLicenseNamespaceByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, licenseNamespaceDeleteQuery(s.Dialect.GOQU(), goqu.Ex{
		"id": id,
	}))
}

// TruncateLicenseNamespaces deletes all rows from the system_license_namespaces table
func (s *Store) TruncateLicenseNamespaces(ctx context.Context) error {
	return s.Exec(ctx, licenseNamespaceTruncateQuery(s.Dialect.GOQU()))
}

// SearchLicenseNamespaces returns (filtered) set of LicenseNamespaces
func (s *Store) SearchLicenseNamespaces(ctx context.Context, f systemType.LicenseNamespaceFilter) (set systemType.LicenseNamespaceSet, _ systemType.LicenseNamespaceFilter, err error) {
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

	set, f.PrevPage, f.NextPage, err = s.fetchFullPageOfLicenseNamespaces(ctx, f, sort)
	f.PageCursor = nil
	if err != nil {
		return nil, f, err
	}

	if f.IncTotal {
		f.Total = len(set)

		if f.Limit > 0 && uint(len(set)) == f.Limit {
			limit := f.Limit
			f.Limit = 0
			var navSet systemType.LicenseNamespaceSet
			if navSet, _, _, err = s.fetchFullPageOfLicenseNamespaces(ctx, f, sort); err != nil {
				return
			} else {
				f.Total = len(navSet)
				f.Limit = limit
			}
		}
	}

	return set, f, err
}

// fetchFullPageOfLicenseNamespaces collects all requested results.
func (s *Store) fetchFullPageOfLicenseNamespaces(
	ctx context.Context,
	filter systemType.LicenseNamespaceFilter,
	sort filter.SortExprSet,
) (set []*systemType.LicenseNamespace, prev, next *filter.PagingCursor, err error) {
	var (
		aux []*systemType.LicenseNamespace

		reversedOrder = filter.PageCursor != nil && filter.PageCursor.ROrder

		limit = filter.Limit

		reqItems = filter.Limit

		hasPrev = filter.PageCursor != nil

		hasNext bool

		tryFilter systemType.LicenseNamespaceFilter
	)

	set = make([]*systemType.LicenseNamespace, 0, DefaultSliceCapacity)

	for try := 0; try < MaxRefetches; try++ {
		tryFilter = filter
		tryFilter.Sort = sort

		if limit > 0 {
			tryFilter.Limit = limit + 1
		}

		if aux, hasNext, err = s.QueryLicenseNamespaces(ctx, tryFilter); err != nil {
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

			tryFilter.PageCursor = s.collectLicenseNamespaceCursorValues(set[collected-1], filter.Sort...)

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
		prev = s.collectLicenseNamespaceCursorValues(set[0], filter.Sort...)
		prev.ROrder = true
		prev.LThen = !filter.Sort.Reversed()
	}

	if hasNext {
		next = s.collectLicenseNamespaceCursorValues(set[collected-1], filter.Sort...)
		next.LThen = filter.Sort.Reversed()
	}

	return set, prev, next, nil
}

// QueryLicenseNamespaces queries the database, converts and checks each row and returns collected set
func (s *Store) QueryLicenseNamespaces(
	ctx context.Context,
	f systemType.LicenseNamespaceFilter,
) (_ []*systemType.LicenseNamespace, more bool, err error) {
	var (
		ok bool

		set         = make([]*systemType.LicenseNamespace, 0, DefaultSliceCapacity)
		res         *systemType.LicenseNamespace
		aux         *auxLicenseNamespace
		rows        *sql.Rows
		count       uint
		expr, tExpr []goqu.Expression

		sortExpr []exp.OrderedExpression
	)

	if s.Filters.LicenseNamespace != nil {
		tExpr, f, err = s.Filters.LicenseNamespace(s, f)
	} else {
		tExpr, f, err = LicenseNamespaceFilter(s.Dialect, f)
	}

	if err != nil {
		err = fmt.Errorf("could not generate filter expression for LicenseNamespace: %w", err)
		return
	}

	expr = append(expr, tExpr...)

	if f.PageCursor != nil {
		if tExpr, err = cursorWithSorting(f.PageCursor, s.sortableLicenseNamespaceFields()); err != nil {
			return
		} else {
			expr = append(expr, tExpr...)
		}
	}

	query := licenseNamespaceSelectQuery(s.Dialect.GOQU()).Where(expr...)

	if sortExpr, err = order(f.Sort, s.sortableLicenseNamespaceFields()); err != nil {
		err = fmt.Errorf("could not generate order expression for LicenseNamespace: %w", err)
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
		err = fmt.Errorf("could not query LicenseNamespace: %w", err)
		return
	}

	if err = rows.Err(); err != nil {
		err = fmt.Errorf("could not query LicenseNamespace: %w", err)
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
			err = fmt.Errorf("could not query LicenseNamespace: %w", err)
			return
		}

		aux = new(auxLicenseNamespace)
		if err = aux.scan(rows); err != nil {
			err = fmt.Errorf("could not scan rows for LicenseNamespace: %w", err)
			return
		}

		count++
		if res, err = aux.decode(); err != nil {
			err = fmt.Errorf("could not decode LicenseNamespace: %w", err)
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

// LookupLicenseNamespaceByID searches for a license namespace slot by ID
func (s *Store) LookupLicenseNamespaceByID(ctx context.Context, id uint64) (_ *systemType.LicenseNamespace, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxLicenseNamespace)
		lookup = licenseNamespaceSelectQuery(s.Dialect.GOQU()).Where(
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

// sortableLicenseNamespaceFields returns all sortable columns
func (Store) sortableLicenseNamespaceFields() map[string]string {
	return map[string]string{
		"createdAt":    "created_at",
		"created_at":   "created_at",
		"id":           "id",
		"namespaceID":  "namespace_id",
		"namespace_id": "namespace_id",
		"slotKey":      "slot_key",
		"slot_key":     "slot_key",
	}
}

// collectLicenseNamespaceCursorValues collects values from the given resource and sets them to the cursor
func (s *Store) collectLicenseNamespaceCursorValues(res *systemType.LicenseNamespace, cc ...*filter.SortExpr) *filter.PagingCursor {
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
				case "createdAt":
					return res.CreatedAt
				case "namespaceID":
					return res.NamespaceID
				case "slotKey":
					return res.SlotKey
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
