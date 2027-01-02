package rdbms

// Store implementation for systemLicenseActivations (license activation history).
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

var _ store.LicenseActivations = &Store{}

// CreateLicenseActivation creates one or more rows in the system_license_activations table
func (s *Store) CreateLicenseActivation(ctx context.Context, rr ...*systemType.LicenseActivation) (err error) {
	for i := range rr {
		if err = s.checkLicenseActivationConstraints(ctx, rr[i]); err != nil {
			return
		}

		if err = s.Exec(ctx, licenseActivationInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpdateLicenseActivation updates one or more existing entries in the system_license_activations table
func (s *Store) UpdateLicenseActivation(ctx context.Context, rr ...*systemType.LicenseActivation) (err error) {
	for i := range rr {
		if err = s.checkLicenseActivationConstraints(ctx, rr[i]); err != nil {
			return
		}

		if err = s.Exec(ctx, licenseActivationUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpsertLicenseActivation updates one or more existing entries in the system_license_activations table
func (s *Store) UpsertLicenseActivation(ctx context.Context, rr ...*systemType.LicenseActivation) (err error) {
	for i := range rr {
		if err = s.checkLicenseActivationConstraints(ctx, rr[i]); err != nil {
			return
		}

		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, licenseActivationUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}

			err = s.Exec(ctx, licenseActivationInsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		} else {
			err = s.Exec(ctx, licenseActivationUpsertQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
		}
	}

	return
}

// DeleteLicenseActivation deletes one or more entries from the system_license_activations table
func (s *Store) DeleteLicenseActivation(ctx context.Context, rr ...*systemType.LicenseActivation) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, licenseActivationDeleteQuery(s.Dialect.GOQU(), licenseActivationPrimaryKeys(rr[i]))); err != nil {
			return
		}
	}

	return nil
}

// DeleteLicenseActivationByID deletes a single entry from the system_license_activations table
func (s *Store) DeleteLicenseActivationByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, licenseActivationDeleteQuery(s.Dialect.GOQU(), goqu.Ex{
		"id": id,
	}))
}

// TruncateLicenseActivations deletes all rows from the system_license_activations table
func (s *Store) TruncateLicenseActivations(ctx context.Context) error {
	return s.Exec(ctx, licenseActivationTruncateQuery(s.Dialect.GOQU()))
}

// SearchLicenseActivations returns (filtered) set of LicenseActivations
func (s *Store) SearchLicenseActivations(ctx context.Context, f systemType.LicenseActivationFilter) (set systemType.LicenseActivationSet, _ systemType.LicenseActivationFilter, err error) {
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

	set, f.PrevPage, f.NextPage, err = s.fetchFullPageOfLicenseActivations(ctx, f, sort)
	f.PageCursor = nil
	if err != nil {
		return nil, f, err
	}

	if f.IncTotal {
		f.Total = len(set)

		if f.Limit > 0 && uint(len(set)) == f.Limit {
			limit := f.Limit
			f.Limit = 0
			var navSet systemType.LicenseActivationSet
			if navSet, _, _, err = s.fetchFullPageOfLicenseActivations(ctx, f, sort); err != nil {
				return
			} else {
				f.Total = len(navSet)
				f.Limit = limit
			}
		}
	}

	return set, f, err
}

// fetchFullPageOfLicenseActivations collects all requested results.
func (s *Store) fetchFullPageOfLicenseActivations(
	ctx context.Context,
	filter systemType.LicenseActivationFilter,
	sort filter.SortExprSet,
) (set []*systemType.LicenseActivation, prev, next *filter.PagingCursor, err error) {
	var (
		aux []*systemType.LicenseActivation

		reversedOrder = filter.PageCursor != nil && filter.PageCursor.ROrder

		limit = filter.Limit

		reqItems = filter.Limit

		hasPrev = filter.PageCursor != nil

		hasNext bool

		tryFilter systemType.LicenseActivationFilter
	)

	set = make([]*systemType.LicenseActivation, 0, DefaultSliceCapacity)

	for try := 0; try < MaxRefetches; try++ {
		tryFilter = filter
		tryFilter.Sort = sort

		if limit > 0 {
			tryFilter.Limit = limit + 1
		}

		if aux, hasNext, err = s.QueryLicenseActivations(ctx, tryFilter); err != nil {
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

			tryFilter.PageCursor = s.collectLicenseActivationCursorValues(set[collected-1], filter.Sort...)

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
		prev = s.collectLicenseActivationCursorValues(set[0], filter.Sort...)
		prev.ROrder = true
		prev.LThen = !filter.Sort.Reversed()
	}

	if hasNext {
		next = s.collectLicenseActivationCursorValues(set[collected-1], filter.Sort...)
		next.LThen = filter.Sort.Reversed()
	}

	return set, prev, next, nil
}

// QueryLicenseActivations queries the database, converts and checks each row and returns collected set
func (s *Store) QueryLicenseActivations(
	ctx context.Context,
	f systemType.LicenseActivationFilter,
) (_ []*systemType.LicenseActivation, more bool, err error) {
	var (
		ok bool

		set         = make([]*systemType.LicenseActivation, 0, DefaultSliceCapacity)
		res         *systemType.LicenseActivation
		aux         *auxLicenseActivation
		rows        *sql.Rows
		count       uint
		expr, tExpr []goqu.Expression

		sortExpr []exp.OrderedExpression
	)

	if s.Filters.LicenseActivation != nil {
		tExpr, f, err = s.Filters.LicenseActivation(s, f)
	} else {
		tExpr, f, err = LicenseActivationFilter(s.Dialect, f)
	}

	if err != nil {
		err = fmt.Errorf("could not generate filter expression for LicenseActivation: %w", err)
		return
	}

	expr = append(expr, tExpr...)

	if f.PageCursor != nil {
		if tExpr, err = cursorWithSorting(f.PageCursor, s.sortableLicenseActivationFields()); err != nil {
			return
		} else {
			expr = append(expr, tExpr...)
		}
	}

	query := licenseActivationSelectQuery(s.Dialect.GOQU()).Where(expr...)

	if sortExpr, err = order(f.Sort, s.sortableLicenseActivationFields()); err != nil {
		err = fmt.Errorf("could not generate order expression for LicenseActivation: %w", err)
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
		err = fmt.Errorf("could not query LicenseActivation: %w", err)
		return
	}

	if err = rows.Err(); err != nil {
		err = fmt.Errorf("could not query LicenseActivation: %w", err)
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
			err = fmt.Errorf("could not query LicenseActivation: %w", err)
			return
		}

		aux = new(auxLicenseActivation)
		if err = aux.scan(rows); err != nil {
			err = fmt.Errorf("could not scan rows for LicenseActivation: %w", err)
			return
		}

		count++
		if res, err = aux.decode(); err != nil {
			err = fmt.Errorf("could not decode LicenseActivation: %w", err)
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

// LookupLicenseActivationByID searches for a license activation by ID
func (s *Store) LookupLicenseActivationByID(ctx context.Context, id uint64) (_ *systemType.LicenseActivation, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxLicenseActivation)
		lookup = licenseActivationSelectQuery(s.Dialect.GOQU()).Where(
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

// sortableLicenseActivationFields returns all sortable columns
func (Store) sortableLicenseActivationFields() map[string]string {
	return map[string]string{
		"activatedAt":  "activated_at",
		"activated_at": "activated_at",
		"createdAt":    "activated_at",
		"expiresAt":    "expires_at",
		"expires_at":   "expires_at",
		"id":           "id",
		"issuedAt":     "issued_at",
		"issued_at":    "issued_at",
		"notBefore":    "not_before",
		"not_before":   "not_before",
		"revision":     "revision",
	}
}

// collectLicenseActivationCursorValues collects values from the given resource and sets them to the cursor
func (s *Store) collectLicenseActivationCursorValues(res *systemType.LicenseActivation, cc ...*filter.SortExpr) *filter.PagingCursor {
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
				case "activatedAt":
					return res.ActivatedAt
				case "expiresAt":
					return res.ExpiresAt
				case "issuedAt":
					return res.IssuedAt
				case "notBefore":
					return res.NotBefore
				case "revision":
					return res.Revision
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

// checkLicenseActivationConstraints performs lookups (on valid) resource to check if any of the values on unique fields
// already exists in the store. Unique индексы token_sha256 и (license_ref, revision) enforced СУБД.
func (s *Store) checkLicenseActivationConstraints(ctx context.Context, res *systemType.LicenseActivation) (err error) {
	return nil
}
