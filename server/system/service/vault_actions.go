package service

// Hand-written actionlog actions for the vault service. Mirrors the
// generated *-actions pattern (see reminder_actions.gen.go) without the
// legacy codegen step.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/actionlog"
	"github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/system/types"
)

type (
	vaultActionProps struct {
		item    *types.VaultItem
		new     *types.VaultItem
		share   *types.VaultShare
		version *types.VaultItemVersion
		filter  *types.VaultItemFilter

		// aux data
		count uint64
	}

	vaultAction struct {
		timestamp time.Time
		resource  string
		action    string
		log       string
		severity  actionlog.Severity

		props *vaultActionProps
	}
)

var (
	// just a placeholder to cover template cases w/o fmt package use
	_ = fmt.Println
)

func (p *vaultActionProps) setItem(item *types.VaultItem) *vaultActionProps {
	p.item = item
	return p
}

func (p *vaultActionProps) setNew(new *types.VaultItem) *vaultActionProps {
	p.new = new
	return p
}

func (p *vaultActionProps) setShare(share *types.VaultShare) *vaultActionProps {
	p.share = share
	return p
}

func (p *vaultActionProps) setVersion(version *types.VaultItemVersion) *vaultActionProps {
	p.version = version
	return p
}

func (p *vaultActionProps) setFilter(filter *types.VaultItemFilter) *vaultActionProps {
	p.filter = filter
	return p
}

func (p *vaultActionProps) setCount(count uint64) *vaultActionProps {
	p.count = count
	return p
}

// Serialize converts vaultActionProps to actionlog.Meta
func (p vaultActionProps) Serialize() actionlog.Meta {
	var (
		m = make(actionlog.Meta)
	)

	if p.item != nil {
		m.Set("item.ID", p.item.ID, true)
		m.Set("item.name", p.item.Name, true)
		m.Set("item.kind", p.item.Kind, true)
		m.Set("item.ownerID", p.item.OwnerID, true)
	}
	if p.new != nil {
		m.Set("new.ID", p.new.ID, true)
		m.Set("new.name", p.new.Name, true)
		m.Set("new.kind", p.new.Kind, true)
	}
	if p.share != nil {
		m.Set("share.ID", p.share.ID, true)
		m.Set("share.itemID", p.share.ItemID, true)
		m.Set("share.userID", p.share.UserID, true)
		m.Set("share.roleID", p.share.RoleID, true)
		m.Set("share.level", p.share.Level, true)
	}
	if p.version != nil {
		m.Set("version.ID", p.version.ID, true)
		m.Set("version.itemID", p.version.ItemID, true)
	}
	if p.filter != nil {
		m.Set("filter.itemID", p.filter.ItemID, true)
		m.Set("filter.ownerID", p.filter.OwnerID, true)
		m.Set("filter.kind", p.filter.Kind, true)
		m.Set("filter.query", p.filter.Query, true)
	}
	if p.count > 0 {
		m.Set("count", p.count, true)
	}

	return m
}

// Format replaces props placeholders in the given string
func (p vaultActionProps) Format(in string, err error) string {
	var (
		// first non-empty string
		fns = func(ii ...interface{}) string {
			for _, i := range ii {
				if s := fmt.Sprintf("%v", i); len(s) > 0 {
					return s
				}
			}

			return ""
		}
		pairs = make([]string, 0, 24)
	)

	if p.item != nil {
		pairs = append(
			pairs,
			"{{item}}",
			fns(p.item.ID, p.item.Name, p.item.Kind),
		)
		pairs = append(pairs, "{{item.ID}}", fns(p.item.ID))
		pairs = append(pairs, "{{item.name}}", fns(p.item.Name))
		pairs = append(pairs, "{{item.kind}}", fns(p.item.Kind))
		pairs = append(pairs, "{{item.ownerID}}", fns(p.item.OwnerID))
	}
	if p.new != nil {
		pairs = append(pairs, "{{new.ID}}", fns(p.new.ID))
		pairs = append(pairs, "{{new.name}}", fns(p.new.Name))
	}
	if p.share != nil {
		pairs = append(pairs, "{{share.ID}}", fns(p.share.ID))
		pairs = append(pairs, "{{share.itemID}}", fns(p.share.ItemID))
		pairs = append(pairs, "{{share.level}}", fns(p.share.Level))
	}
	if p.version != nil {
		pairs = append(pairs, "{{version.ID}}", fns(p.version.ID))
		pairs = append(pairs, "{{version.itemID}}", fns(p.version.ItemID))
	}
	if p.filter != nil {
		pairs = append(pairs, "{{filter.query}}", fns(p.filter.Query))
	}
	if p.count > 0 {
		pairs = append(pairs, "{{count}}", fns(p.count))
	}
	return strings.NewReplacer(pairs...).Replace(in)
}

// String returns loggable description as string
func (a *vaultAction) String() string {
	var props = &vaultActionProps{}

	if a.props != nil {
		props = a.props
	}

	return props.Format(a.log, nil)
}

func (a *vaultAction) ToAction() *actionlog.Action {
	return &actionlog.Action{
		Resource:    a.resource,
		Action:      a.action,
		Severity:    a.severity,
		Description: a.String(),
		Meta:        a.props.Serialize(),
	}
}

// Action constructors

func VaultActionSearch(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "search",
		log:       "searched for vault items",
		severity:  actionlog.Info,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

func VaultActionLookup(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "lookup",
		log:       "looked up vault item {{item.ID}}",
		severity:  actionlog.Info,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

// VaultActionReveal — аудит чтения секрета: кто раскрыл значение.
func VaultActionReveal(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "reveal",
		log:       "revealed the secret of vault item {{item.ID}} ({{item.name}})",
		severity:  actionlog.Warning,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

func VaultActionCreate(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "create",
		log:       "created vault item {{item.ID}} ({{item.name}})",
		severity:  actionlog.Notice,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

func VaultActionUpdate(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "update",
		log:       "updated vault item {{item.ID}} ({{item.name}})",
		severity:  actionlog.Notice,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

func VaultActionDelete(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "delete",
		log:       "deleted vault item {{item.ID}} ({{item.name}})",
		severity:  actionlog.Warning,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

func VaultActionShareSet(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "share.set",
		log:       "set share {{share.ID}} (level {{share.level}}) on vault item {{item.ID}}",
		severity:  actionlog.Notice,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

func VaultActionShareRemove(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "share.remove",
		log:       "removed share {{share.ID}} from vault item {{item.ID}}",
		severity:  actionlog.Warning,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

func VaultActionVersionRestore(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "version.restore",
		log:       "restored vault item {{item.ID}} from version {{version.ID}}",
		severity:  actionlog.Warning,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

func VaultActionKeysRotate(props ...*vaultActionProps) *vaultAction {
	a := &vaultAction{
		timestamp: time.Now(),
		resource:  "system:vault",
		action:    "keys.rotate",
		log:       "re-encrypted {{count}} vault values under the current key",
		severity:  actionlog.Warning,
	}

	if len(props) > 0 {
		a.props = props[0]
	}

	return a
}

// Error helpers (same shape as the generated *ErrNotAllowed* funcs)

func VaultErrNotAllowedToRead(mm ...*vaultActionProps) *errors.Error {
	var p = &vaultActionProps{}
	if len(mm) > 0 {
		p = mm[0]
	}

	return errors.New(
		errors.KindInternal,

		p.Format("not allowed to read this vault item", nil),

		errors.Meta("type", "notAllowedToRead"),
		errors.Meta("resource", "system:vault"),
	)
}

func VaultErrNotAllowedToReveal(mm ...*vaultActionProps) *errors.Error {
	var p = &vaultActionProps{}
	if len(mm) > 0 {
		p = mm[0]
	}

	return errors.New(
		errors.KindInternal,

		p.Format("not allowed to reveal this vault item secret", nil),

		errors.Meta("type", "notAllowedToReveal"),
		errors.Meta("resource", "system:vault"),
	)
}

func VaultErrNotAllowedToManage(mm ...*vaultActionProps) *errors.Error {
	var p = &vaultActionProps{}
	if len(mm) > 0 {
		p = mm[0]
	}

	return errors.New(
		errors.KindInternal,

		p.Format("not allowed to manage this vault item", nil),

		errors.Meta("type", "notAllowedToManage"),
		errors.Meta("resource", "system:vault"),
	)
}

func VaultErrNotAllowedToRotateKeys(mm ...*vaultActionProps) *errors.Error {
	var p = &vaultActionProps{}
	if len(mm) > 0 {
		p = mm[0]
	}

	return errors.New(
		errors.KindInternal,

		p.Format("not allowed to rotate vault encryption keys", nil),

		errors.Meta("type", "notAllowedToRotateKeys"),
		errors.Meta("resource", "system:vault"),
	)
}

// recordAction mirrors the generated per-service recordAction helper.
func (svc vault) recordAction(ctx context.Context, props *vaultActionProps, actionFn func(...*vaultActionProps) *vaultAction, err error) error {
	if svc.actionlog == nil || actionFn == nil {
		return err
	} else if err == nil {
		svc.actionlog.Record(ctx, actionFn(props).ToAction())
		return nil
	}

	a := actionFn(props).ToAction()
	a.Error = err.Error()

	if c, ok := err.(*errors.Error); ok {
		m := c.Meta()
		a.Severity = actionlog.Severity(m.AsInt("severity"))
	}

	svc.actionlog.Record(ctx, a)

	return err
}
