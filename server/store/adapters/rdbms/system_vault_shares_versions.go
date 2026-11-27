package rdbms

// Store implementation for systemVaultShares and systemVaultItemVersions.
//
// Shares and versions are always listed whole per item by the service, so
// their Search is a plain filter+sort+limit query without cursor refetch
// machinery (unlike system_vault_items.go).

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/store"
	systemType "github.com/madnikulin50/lowcode/server/system/types"
)

var (
	_ store.VaultShares        = &Store{}
	_ store.VaultItemVersions = &Store{}
)

// --- VaultShare ------------------------------------------------------------

// CreateVaultShare creates one or more rows in the system_vault_shares table
func (s *Store) CreateVaultShare(ctx context.Context, rr ...*systemType.VaultShare) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, vaultShareInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpdateVaultShare updates one or more existing entries in the system_vault_shares table
func (s *Store) UpdateVaultShare(ctx context.Context, rr ...*systemType.VaultShare) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, vaultShareUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpsertVaultShare creates new or updates existing entries in the system_vault_shares table
func (s *Store) UpsertVaultShare(ctx context.Context, rr ...*systemType.VaultShare) (err error) {
	for i := range rr {
		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, vaultShareUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}

			if err = s.Exec(ctx, vaultShareInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
				return
			}
		} else {
			if err = s.Exec(ctx, vaultShareUpsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
				return
			}
		}
	}

	return
}

// DeleteVaultShare deletes one or more entries from the system_vault_shares table
func (s *Store) DeleteVaultShare(ctx context.Context, rr ...*systemType.VaultShare) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, vaultShareDeleteQuery(s.Dialect.GOQU(), vaultSharePrimaryKeys(rr[i]))); err != nil {
			return
		}
	}

	return nil
}

// DeleteVaultShareByID deletes a single entry from the system_vault_shares table
func (s *Store) DeleteVaultShareByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, vaultShareDeleteQuery(s.Dialect.GOQU(), goqu.Ex{
		"id": id,
	}))
}

// DeleteVaultSharesByItemID deletes every share of the given item
func (s *Store) DeleteVaultSharesByItemID(ctx context.Context, itemID uint64) error {
	return s.Exec(ctx, vaultShareDeleteQuery(s.Dialect.GOQU(), goqu.Ex{
		"rel_item": itemID,
	}))
}

// TruncateVaultShares deletes all rows from the system_vault_shares table
func (s *Store) TruncateVaultShares(ctx context.Context) error {
	return s.Exec(ctx, vaultShareTruncateQuery(s.Dialect.GOQU()))
}

// SearchVaultShares returns (filtered) set of VaultShares
func (s *Store) SearchVaultShares(ctx context.Context, f systemType.VaultShareFilter) (set systemType.VaultShareSet, _ systemType.VaultShareFilter, err error) {
	f.PrevPage, f.NextPage = nil, nil

	if f.Sort.Get("id") == nil {
		f.Sort = append(f.Sort, &filter.SortExpr{
			Column:     "id",
			Descending: f.Sort.LastDescending(),
		})
	}

	if set, err = s.queryVaultShares(ctx, f); err != nil {
		return nil, f, err
	}

	return set, f, nil
}

func (s *Store) queryVaultShares(ctx context.Context, f systemType.VaultShareFilter) (set systemType.VaultShareSet, err error) {
	var (
		rows        *sql.Rows
		aux         *auxVaultShare
		res         *systemType.VaultShare
		expr, tExpr []goqu.Expression
		sortExpr    []exp.OrderedExpression
	)

	if s.Filters.VaultShare != nil {
		tExpr, f, err = s.Filters.VaultShare(s, f)
	} else {
		tExpr, f, err = VaultShareFilter(s.Dialect, f)
	}

	if err != nil {
		return nil, fmt.Errorf("could not generate filter expression for VaultShare: %w", err)
	}

	expr = append(expr, tExpr...)

	query := vaultShareSelectQuery(s.Dialect.GOQU()).Where(expr...)

	if sortExpr, err = order(f.Sort, s.sortableVaultShareFields()); err != nil {
		return nil, fmt.Errorf("could not generate order expression for VaultShare: %w", err)
	}

	if len(sortExpr) > 0 {
		query = query.Order(sortExpr...)
	}

	if f.Limit > 0 {
		query = query.Limit(f.Limit)
	}

	rows, err = s.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("could not query VaultShare: %w", err)
	}

	defer func() {
		closeError := rows.Close()
		if err == nil {
			err = closeError
		}
	}()

	set = make(systemType.VaultShareSet, 0, DefaultSliceCapacity)
	for rows.Next() {
		if err = rows.Err(); err != nil {
			return nil, fmt.Errorf("could not query VaultShare: %w", err)
		}

		aux = new(auxVaultShare)
		if err = aux.scan(rows); err != nil {
			return nil, fmt.Errorf("could not scan rows for VaultShare: %w", err)
		}

		if res, err = aux.decode(); err != nil {
			return nil, fmt.Errorf("could not decode VaultShare: %w", err)
		}

		set = append(set, res)
	}

	return set, nil
}

// LookupVaultShareByID searches for a vault share by ID
func (s *Store) LookupVaultShareByID(ctx context.Context, id uint64) (_ *systemType.VaultShare, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxVaultShare)
		lookup = vaultShareSelectQuery(s.Dialect.GOQU()).Where(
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

func (Store) sortableVaultShareFields() map[string]string {
	return map[string]string{
		"created_at": "created_at",
		"createdat":  "created_at",
		"id":         "id",
	}
}

// --- VaultItemVersion ------------------------------------------------------

// CreateVaultItemVersion creates one or more rows in the system_vault_item_versions table
func (s *Store) CreateVaultItemVersion(ctx context.Context, rr ...*systemType.VaultItemVersion) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, vaultItemVersionInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpdateVaultItemVersion updates one or more existing entries in the system_vault_item_versions table
func (s *Store) UpdateVaultItemVersion(ctx context.Context, rr ...*systemType.VaultItemVersion) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, vaultItemVersionUpdateQuery(s.Dialect.GOQU(), rr[i])); err != nil {
			return
		}
	}

	return
}

// UpsertVaultItemVersion creates new or updates existing entries in the system_vault_item_versions table
func (s *Store) UpsertVaultItemVersion(ctx context.Context, rr ...*systemType.VaultItemVersion) (err error) {
	for i := range rr {
		if s.Dialect.Nuances().TwoStepUpsert {
			var rsp sql.Result
			rsp, err = s.ExecR(ctx, vaultItemVersionUpdateQuery(s.Dialect.GOQU(), rr[i]))
			if err != nil {
				return
			}
			if c, err := rsp.RowsAffected(); err != nil {
				return err
			} else if c > 0 {
				continue
			}

			if err = s.Exec(ctx, vaultItemVersionInsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
				return
			}
		} else {
			if err = s.Exec(ctx, vaultItemVersionUpsertQuery(s.Dialect.GOQU(), rr[i])); err != nil {
				return
			}
		}
	}

	return
}

// DeleteVaultItemVersion deletes one or more entries from the system_vault_item_versions table
func (s *Store) DeleteVaultItemVersion(ctx context.Context, rr ...*systemType.VaultItemVersion) (err error) {
	for i := range rr {
		if err = s.Exec(ctx, vaultItemVersionDeleteQuery(s.Dialect.GOQU(), vaultItemVersionPrimaryKeys(rr[i]))); err != nil {
			return
		}
	}

	return nil
}

// DeleteVaultItemVersionByID deletes a single entry from the system_vault_item_versions table
func (s *Store) DeleteVaultItemVersionByID(ctx context.Context, id uint64) error {
	return s.Exec(ctx, vaultItemVersionDeleteQuery(s.Dialect.GOQU(), goqu.Ex{
		"id": id,
	}))
}

// DeleteVaultItemVersionsByItemID deletes every version of the given item
func (s *Store) DeleteVaultItemVersionsByItemID(ctx context.Context, itemID uint64) error {
	return s.Exec(ctx, vaultItemVersionDeleteQuery(s.Dialect.GOQU(), goqu.Ex{
		"rel_item": itemID,
	}))
}

// TruncateVaultItemVersions deletes all rows from the system_vault_item_versions table
func (s *Store) TruncateVaultItemVersions(ctx context.Context) error {
	return s.Exec(ctx, vaultItemVersionTruncateQuery(s.Dialect.GOQU()))
}

// SearchVaultItemVersions returns (filtered) set of VaultItemVersions, newest first by default
func (s *Store) SearchVaultItemVersions(ctx context.Context, f systemType.VaultItemVersionFilter) (set systemType.VaultItemVersionSet, _ systemType.VaultItemVersionFilter, err error) {
	f.PrevPage, f.NextPage = nil, nil

	if f.Sort.Get("id") == nil {
		f.Sort = append(f.Sort, &filter.SortExpr{
			Column:     "id",
			Descending: true,
		})
	}

	if set, err = s.queryVaultItemVersions(ctx, f); err != nil {
		return nil, f, err
	}

	return set, f, nil
}

func (s *Store) queryVaultItemVersions(ctx context.Context, f systemType.VaultItemVersionFilter) (set systemType.VaultItemVersionSet, err error) {
	var (
		rows        *sql.Rows
		aux         *auxVaultItemVersion
		res         *systemType.VaultItemVersion
		expr, tExpr []goqu.Expression
		sortExpr    []exp.OrderedExpression
	)

	if s.Filters.VaultItemVersion != nil {
		tExpr, f, err = s.Filters.VaultItemVersion(s, f)
	} else {
		tExpr, f, err = VaultItemVersionFilter(s.Dialect, f)
	}

	if err != nil {
		return nil, fmt.Errorf("could not generate filter expression for VaultItemVersion: %w", err)
	}

	expr = append(expr, tExpr...)

	query := vaultItemVersionSelectQuery(s.Dialect.GOQU()).Where(expr...)

	if sortExpr, err = order(f.Sort, s.sortableVaultItemVersionFields()); err != nil {
		return nil, fmt.Errorf("could not generate order expression for VaultItemVersion: %w", err)
	}

	if len(sortExpr) > 0 {
		query = query.Order(sortExpr...)
	}

	if f.Limit > 0 {
		query = query.Limit(f.Limit)
	}

	rows, err = s.Query(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("could not query VaultItemVersion: %w", err)
	}

	defer func() {
		closeError := rows.Close()
		if err == nil {
			err = closeError
		}
	}()

	set = make(systemType.VaultItemVersionSet, 0, DefaultSliceCapacity)
	for rows.Next() {
		if err = rows.Err(); err != nil {
			return nil, fmt.Errorf("could not query VaultItemVersion: %w", err)
		}

		aux = new(auxVaultItemVersion)
		if err = aux.scan(rows); err != nil {
			return nil, fmt.Errorf("could not scan rows for VaultItemVersion: %w", err)
		}

		if res, err = aux.decode(); err != nil {
			return nil, fmt.Errorf("could not decode VaultItemVersion: %w", err)
		}

		set = append(set, res)
	}

	return set, nil
}

// LookupVaultItemVersionByID searches for a vault item version by ID
func (s *Store) LookupVaultItemVersionByID(ctx context.Context, id uint64) (_ *systemType.VaultItemVersion, err error) {
	var (
		rows   *sql.Rows
		aux    = new(auxVaultItemVersion)
		lookup = vaultItemVersionSelectQuery(s.Dialect.GOQU()).Where(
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

func (Store) sortableVaultItemVersionFields() map[string]string {
	return map[string]string{
		"created_at": "created_at",
		"createdat":  "created_at",
		"id":         "id",
	}
}
