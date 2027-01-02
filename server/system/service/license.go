package service

// LicenseService — активации, снимок прав, слоты пространств, sidecar
// высокого водораздела (data-model.md §5–8, contracts/license-token.md §1.3,
// contracts/rest-api.md §2–4). Транзакции: LockLicenseState первым
// оператором store.Tx до любых SELECT; actionlog и sidecar — только после
// успешного коммита.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	composeType "github.com/madnikulin50/lowcode/server/compose/types"
	"github.com/madnikulin50/lowcode/server/pkg/actionlog"
	pkgauth "github.com/madnikulin50/lowcode/server/pkg/auth"
	pkgerrors "github.com/madnikulin50/lowcode/server/pkg/errors"
	"github.com/madnikulin50/lowcode/server/pkg/filter"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"github.com/madnikulin50/lowcode/server/store"
	"github.com/madnikulin50/lowcode/server/system/types"
	"go.uber.org/zap"
)

type (
	// LicenseAccessControl — минимальный RBAC-контракт сервиса (реализован
	// accessControl из access_control.go; в тестах — фейк).
	LicenseAccessControl interface {
		CanReadLicense(ctx context.Context) bool
		CanActivateLicense(ctx context.Context) bool
		CanAssignLicenseNamespaces(ctx context.Context) bool
	}

	LicenseService struct {
		st store.Storer
		ac LicenseAccessControl

		verifier *license.Verifier
		rt       *license.Runtime
		fp       *license.FingerprintReader
		sidecar  *licenseSidecar

		// stateMu сериализует фоновый пересчёт высокого водораздела со
		// снимком (активации идут через store.Tx и не конфликтуют).
		stateMu sync.Mutex

		rec actionlog.Recorder

		// probeCache/агенты добавляются в US2.
	}

	LicenseServiceOption func(*LicenseService)
)

var DefaultLicense *LicenseService

func WithLicenseVerifier(v *license.Verifier) LicenseServiceOption {
	return func(s *LicenseService) { s.verifier = v }
}

func WithLicenseRuntime(rt *license.Runtime) LicenseServiceOption {
	return func(s *LicenseService) { s.rt = rt }
}

func WithLicenseClock(_ *license.Clock) LicenseServiceOption {
	return func(s *LicenseService) { /* часы живут в Runtime */ }
}

func WithLicenseSidecar(sc *licenseSidecar) LicenseServiceOption {
	return func(s *LicenseService) {
		if sc != nil {
			s.sidecar = sc
		}
	}
}

func WithLicenseAccessControl(ac LicenseAccessControl) LicenseServiceOption {
	return func(s *LicenseService) { s.ac = ac }
}

func WithLicenseRecorder(rec actionlog.Recorder) LicenseServiceOption {
	return func(s *LicenseService) { s.rec = rec }
}

func WithLicenseFingerprintReader(fp *license.FingerprintReader) LicenseServiceOption {
	return func(s *LicenseService) { s.fp = fp }
}

func NewLicenseService(st store.Storer, opts ...LicenseServiceOption) *LicenseService {
	s := &LicenseService{
		st:       st,
		ac:       DefaultAccessControl,
		verifier: license.DefaultVerifier(),
		rt:       license.Default(),
		fp:       license.NewFingerprintReader("", nil),
		sidecar:  newLicenseSidecar(""),
		rec:      DefaultActionlog,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// effectiveNow — внутреннее время Runtime.
func (s *LicenseService) effectiveNow() time.Time { return s.rt.EffectiveNow() }

// requireInteractiveLicenseUser отклоняет неинтерактивных субъектов
// (service token агента, provisioner, federation и аноним).
func (s *LicenseService) requireInteractiveLicenseUser(ctx context.Context) error {
	ident := pkgauth.GetIdentityFromContext(ctx)
	if ident == nil || ident.Identity() == 0 {
		return &license.CodeError{Code: license.CodeInteractiveUserRequired, Message: "interactive user required"}
	}

	handle := ident.String()
	if u, ok := ident.(*types.User); ok {
		handle = u.Handle
	}
	if isSystemLicenseActor(ident.Identity(), handle) {
		return &license.CodeError{Code: license.CodeInteractiveUserRequired, Message: "service users cannot manage license"}
	}
	return nil
}

func isSystemLicenseActor(id uint64, handle string) bool {
	for _, u := range []*types.User{pkgauth.ServiceUserOrNil(), pkgauth.ProvisionUser(), pkgauth.FederationUser()} {
		if u == nil {
			continue
		}
		if u.ID == id || (handle != "" && u.Handle == handle) {
			return true
		}
	}
	for _, h := range []string{pkgauth.ServiceUserHandle, pkgauth.ProvisionUserHandle, pkgauth.FederationUserHandle} {
		if handle == h {
			return true
		}
	}
	return false
}

// maxRevisionFor возвращает высокий водораздел maxRevision по licenseRef:
// max(история БД, sidecar).
func (s *LicenseService) maxRevisionFor(ctx context.Context, ref string) uint64 {
	var dbMax uint64
	set, _, err := store.SearchLicenseActivations(ctx, s.st, types.LicenseActivationFilter{
		LicenseRef: ref,
		Sorting:    filter.Sorting{Sort: filter.SortExprSet{{Column: "revision", Descending: true}}},
		Paging:     filter.Paging{Limit: 1},
	})
	if err == nil && len(set) > 0 {
		dbMax = set[0].Revision
	}

	_, merged, _ := s.sidecar.loadAndMerge(nil, map[string]uint64{})
	if v, ok := merged[ref]; ok && v > dbMax {
		return v
	}
	return dbMax
}

// LoadStateRow читает singleton-строку состояния (nil, если ещё не создана).
func (s *LicenseService) LoadStateRow(ctx context.Context) (*types.LicenseState, error) {
	row, err := store.LookupLicenseStateByID(ctx, s.st, types.LicenseStateSingletonID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return row, nil
}

// activeActivation загружает активную активацию по указателю состояния.
func (s *LicenseService) activeActivation(ctx context.Context, state *types.LicenseState) (*types.LicenseActivation, error) {
	if state == nil || state.ActiveActivationID == 0 {
		return nil, nil
	}
	act, err := store.LookupLicenseActivationByID(ctx, s.st, state.ActiveActivationID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	return act, err
}

// loadReservations читает все активные резервы слотов.
func (s *LicenseService) loadReservations(ctx context.Context, st store.Storer) (types.LicenseNamespaceSet, error) {
	set, _, err := store.SearchLicenseNamespaces(ctx, st, types.LicenseNamespaceFilter{})
	if err != nil {
		return nil, err
	}
	return set, nil
}

// existingNamespaceIDsByID возвращает map неудалённых пространств (для свежих slug).
func (s *LicenseService) existingNamespaces(ctx context.Context, st store.Storer) (map[uint64]*composeType.Namespace, error) {
	set, _, err := store.SearchComposeNamespaces(ctx, st, composeType.NamespaceFilter{Deleted: filter.StateExcluded})
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]*composeType.Namespace, len(set))
	for _, ns := range set {
		out[ns.ID] = ns
	}
	return out, nil
}

// slotIntFromKey парсит "s:<i>" → i (или -1).
func slotIntFromKey(key string) int {
	if !strings.HasPrefix(key, "s:") {
		return -1
	}
	i, err := strconv.Atoi(key[2:])
	if err != nil {
		return -1
	}
	return i
}

// assignOneSlotKey выбирает SlotKey для нового резерва (data-model.md §8.1).
func assignOneSlotKey(existing types.LicenseNamespaceSet, hasLimit bool, maxN uint64, namespaceID, newRowID uint64) (string, error) {
	for _, e := range existing {
		if e.NamespaceID == namespaceID {
			return e.SlotKey, nil // идемпотентный успех
		}
	}

	if !hasLimit {
		return "u:" + strconv.FormatUint(newRowID, 10), nil
	}

	n := int(maxN)
	if len(existing) >= n {
		return "", &license.CodeError{Code: license.CodeNamespaceQuotaExceeded, Message: "namespace slot quota exceeded"}
	}

	used := make(map[int]bool, len(existing))
	for _, e := range existing {
		if i := slotIntFromKey(e.SlotKey); i >= 0 && i < n {
			used[i] = true
		}
	}
	for i := 0; i < n; i++ {
		if !used[i] {
			return "s:" + strconv.Itoa(i), nil
		}
	}
	// недостижимо при len(existing) < n
	return "", &license.CodeError{Code: license.CodeNamespaceQuotaExceeded, Message: "namespace slot quota exceeded"}
}

// validateSlotTarget проверяет пространство-цель резерва: существование,
// неудалённость и slug по списку токена.
func (s *LicenseService) validateSlotTarget(ctx context.Context, st store.Storer, namespaceID uint64, slugs []string) error {
	ns, err := store.LookupComposeNamespaceByID(ctx, st, namespaceID)
	if errors.Is(err, store.ErrNotFound) {
		return &license.CodeError{Code: license.CodeNamespaceNotLicensed, Message: "namespace not found", Meta: map[string]any{"details": []LicenseSlotConflict{{NamespaceID: strconv.FormatUint(namespaceID, 10), Code: license.CodeNamespaceNotLicensed, ReasonCode: "namespace_not_found"}}}}
	}
	if err != nil {
		return err
	}
	if ns.DeletedAt != nil {
		return &license.CodeError{Code: license.CodeNamespaceNotLicensed, Message: "namespace is deleted"}
	}
	if len(slugs) > 0 && !containsString(slugs, ns.Slug) {
		return &license.CodeError{
			Code:    license.CodeNamespaceSlugNotLicensed,
			Message: "namespace slug not licensed: " + ns.Slug,
			Meta: map[string]any{"details": []LicenseSlotConflict{{
				NamespaceID: strconv.FormatUint(namespaceID, 10),
				Slug:        ns.Slug,
				Code:        license.CodeNamespaceSlugNotLicensed,
				ReasonCode:  "slug_not_allowed",
			}}},
		}
	}
	return nil
}

func containsString(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// diffNamespaceIDs возвращает наборы добавить/удалить для целевого списка.
func diffReservations(existing types.LicenseNamespaceSet, target []uint64) (add []uint64, remove []uint64) {
	cur := map[uint64]bool{}
	for _, e := range existing {
		cur[e.NamespaceID] = true
	}
	tgt := map[uint64]bool{}
	for _, id := range target {
		if !tgt[id] {
			tgt[id] = true
			if !cur[id] {
				add = append(add, id)
			}
		}
	}
	for _, e := range existing {
		if !tgt[e.NamespaceID] {
			remove = append(remove, e.NamespaceID)
		}
	}
	return add, remove
}

// Precheck проверяет токен без записи состояния.
func (s *LicenseService) Precheck(ctx context.Context, token, serialConfirm string, namespaceIDs []uint64) (*LicensePrecheckPayload, error) {
	if !s.ac.CanActivateLicense(ctx) {
		return nil, pkgerrors.Unauthorized("not allowed to activate license")
	}

	now := s.effectiveNow()
	out := &LicensePrecheckPayload{
		Binding:   &StatusBindingDetails{},
		Conflicts: []LicenseSlotConflict{},
	}
	out.Limits.NamespaceSlugs = []string{}

	normalized := strings.Join(strings.Fields(token), "")
	sum := sha256.Sum256([]byte(normalized))
	out.TokenSHA256 = hex.EncodeToString(sum[:])

	pt, err := s.verifier.ParseAndVerify(token)
	if err != nil {
		out.Code = license.CodeOf(err)
		out.Message = err.Error()
		if ce, ok := err.(*license.CodeError); ok {
			_ = ce
		}
		return out, nil
	}

	c := pt.Claims
	out.Valid = true
	out.Serial = c.Serial
	out.LicenseID = c.LicenseID
	out.Revision = c.Revision
	out.Binding.Mode = c.Binding.Mode
	out.Binding.Source = c.Binding.Source
	out.Binding.Fingerprint = c.Binding.Hash
	out.Limits.MaxNamespaces = c.MaxNamespaces
	out.Limits.NamespaceSlugs = append([]string{}, c.NamespaceSlugs...)

	if serialConfirm != "" && !strings.EqualFold(strings.TrimSpace(serialConfirm), c.Serial) {
		out.CanActivate = false
		out.Code = license.CodeSchemaInvalid
		out.Message = "serialConfirm does not match token serial"
		return out, nil
	}

	// Откат ревизии — до проверки слотов.
	maxRev := s.maxRevisionFor(ctx, c.LicenseID)
	if c.Revision < maxRev {
		out.CanActivate = false
		out.Code = license.CodeRevisionRollback
		out.Message = fmt.Sprintf("revision %d below max seen %d", c.Revision, maxRev)
		return out, nil
	}

	// Конфликты слотов с текущими резервами (nil namespaceIDs = сохранить).
	conflicts, err := s.slotConflicts(ctx, c, namespaceIDs)
	if err != nil {
		return nil, err
	}
	out.Conflicts = conflicts
	if len(conflicts) > 0 {
		out.CanActivate = false
		out.Code = license.CodeSlotConflict
		out.Message = "current slot reservations conflict with token limits"
		return out, nil
	}

	// Сроки при активации сейчас.
	if c.ExpiresAt != "" {
		exp, _ := time.Parse(time.RFC3339, c.ExpiresAt)
		if now.After(exp.Add(time.Duration(c.GraceHours) * time.Hour)) {
			out.CanActivate = false
			out.Code = license.CodeExpired
			out.Message = "token already expired beyond grace"
			return out, nil
		}
		if now.After(exp) {
			out.StateIfActivated = license.StateGrace
		} else {
			out.StateIfActivated = license.StateValid
		}
	} else {
		out.StateIfActivated = license.StateValid
	}
	if nb := c.NotBefore; nb != "" && nb != c.IssuedAt {
		if t, err := time.Parse(time.RFC3339, nb); err == nil && now.Add(5*time.Minute).Before(t) {
			out.CanActivate = false
			out.Code = license.CodeNotYetValid
			out.Message = "token not yet valid"
			return out, nil
		}
	}

	// Привязка.
	bc := s.fp.CheckBinding(c.Binding, now)
	out.Binding.Available = bc.Status != license.StatusUnavailable
	out.Binding.Matches = bc.Status == license.StatusMatch
	out.Binding.CheckedAt = bc.CheckedAt.Format(time.RFC3339)
	out.Binding.WarningCode = ""
	if bc.Status == license.StatusUnavailable {
		out.CanActivate = false
		out.Code = license.CodeBindingUnavailable
		out.Message = "binding source unavailable: " + bc.UnavailableReason
		return out, nil
	}
	if bc.Status == license.StatusMismatch {
		out.CanActivate = false
		out.Code = license.CodeBindingMismatch
		out.Message = "binding mismatch"
		return out, nil
	}

	out.CanActivate = true
	out.Code = ""
	out.Message = ""
	return out, nil
}

// slotConflicts вычисляет конфликты целевого набора резервов с лимитами токена.
// namespaceIDs == nil — сохранить текущие резервы.
func (s *LicenseService) slotConflicts(ctx context.Context, c license.Claims, namespaceIDs []uint64) ([]LicenseSlotConflict, error) {
	var out []LicenseSlotConflict

	existing, err := s.loadReservations(ctx, s.st)
	if err != nil {
		return nil, err
	}

	target := map[uint64]bool{}
	if namespaceIDs == nil {
		for _, e := range existing {
			target[e.NamespaceID] = true
		}
	} else {
		for _, id := range namespaceIDs {
			target[id] = true
		}
	}

	// 1. Несуществующие/удалённые пространства.
	for id := range target {
		ns, err := store.LookupComposeNamespaceByID(ctx, s.st, id)
		if errors.Is(err, store.ErrNotFound) || (err == nil && ns.DeletedAt != nil) {
			out = append(out, LicenseSlotConflict{
				NamespaceID: strconv.FormatUint(id, 10),
				Code:        license.CodeNamespaceNotLicensed,
				ReasonCode:  "namespace_not_found",
			})
			delete(target, id)
		} else if err != nil {
			return nil, err
		}
	}

	// 2. Запрещённые slug.
	if len(c.NamespaceSlugs) > 0 {
		for id := range target {
			ns, err := store.LookupComposeNamespaceByID(ctx, s.st, id)
			if err != nil {
				return nil, err
			}
			if !containsString(c.NamespaceSlugs, ns.Slug) {
				out = append(out, LicenseSlotConflict{
					NamespaceID: strconv.FormatUint(id, 10),
					Slug:        ns.Slug,
					Code:        license.CodeNamespaceSlugNotLicensed,
					ReasonCode:  "slug_not_allowed",
				})
			}
		}
	}

	// 3. Превышение лимита.
	if c.MaxNamespaces != nil && uint64(len(target)) > *c.MaxNamespaces {
		out = append(out, LicenseSlotConflict{
			Code:       license.CodeNamespaceQuotaExceeded,
			ReasonCode: "reserved_count_exceeds_max",
		})
	}

	if out == nil {
		out = []LicenseSlotConflict{}
	}
	return out, nil
}

// Activate активирует токен (идемпотентно), опционально заменяя резервы.
func (s *LicenseService) Activate(ctx context.Context, token, serialConfirm string, namespaceIDs []uint64) (*LicenseStatusPayload, error) {
	if !s.ac.CanActivateLicense(ctx) {
		return nil, pkgerrors.Unauthorized("not allowed to activate license")
	}
	if err := s.requireInteractiveLicenseUser(ctx); err != nil {
		return nil, err
	}

	pc, err := s.Precheck(ctx, token, serialConfirm, namespaceIDs)
	if err != nil {
		return nil, err
	}
	if !pc.Valid || !pc.CanActivate {
		code := pc.Code
		if code == "" {
			code = license.CodeSchemaInvalid
		}
		meta := map[string]any{}
		if len(pc.Conflicts) > 0 {
			meta["details"] = map[string]any{"conflicts": pc.Conflicts}
		}
		s.recordAction(ctx, buildLicenseActivateFailedAction(code, pc.TokenSHA256, failedClaims(pc)))
		return nil, &license.CodeError{Code: code, Message: pc.Message, Meta: meta}
	}

	pt, err := s.verifier.ParseAndVerify(token)
	if err != nil {
		return nil, err
	}
	c := pt.Claims

	// Действующий пользователь для ActivatedBy.
	actorID := pkgauth.GetIdentityFromContext(ctx).Identity()

	// Слоты до/после для actionlog.
	slotsBefore := s.sortedReservationIDs(ctx)

	var activateMeta map[string]any

	err = store.Tx(ctx, s.st, func(ctx context.Context, ts store.Storer) error {
		// 1. Singleton lock — первый оператор транзакции.
		lk, ok := ts.(interface {
			LockLicenseState(ctx context.Context, at time.Time) error
		})
		if !ok {
			return fmt.Errorf("transactional store must expose LockLicenseState")
		}
		if err := lk.LockLicenseState(ctx, s.effectiveNow()); err != nil {
			// Нет singleton (свежая БД) — создаём.
			if err := store.CreateLicenseState(ctx, ts, &types.LicenseState{ID: types.LicenseStateSingletonID}); err != nil {
				return err
			}
			if err := lk.LockLicenseState(ctx, s.effectiveNow()); err != nil {
				return err
			}
		}

		stateRow, err := store.LookupLicenseStateByID(ctx, ts, types.LicenseStateSingletonID)
		if err != nil {
			return err
		}

		existing, err := s.loadReservations(ctx, ts)
		if err != nil {
			return err
		}

		var active *types.LicenseActivation
		var hist *types.LicenseActivation
		if stateRow.ActiveActivationID != 0 {
			active, err = store.LookupLicenseActivationByID(ctx, ts, stateRow.ActiveActivationID)
			if errors.Is(err, store.ErrNotFound) {
				active = nil
			} else if err != nil {
				return err
			}
		}

		reactivate := false
		if active != nil && active.TokenSHA256 == pt.TokenSHA256 {
			// Тот же токен: идемпотентный успех; резервы приводим к
			// переданному набору (nil = оставить как есть).
			activateMeta = map[string]any{
				"licenseId": c.LicenseID, "serial": c.Serial, "revision": c.Revision,
				"bindingMode": c.Binding.Mode, "bindingSource": c.Binding.Source,
				"slotsBefore": slotsBefore, "slotsAfter": slotsBefore, "source": "api",
			}
			if namespaceIDs != nil {
				add, remove := diffReservations(existing, sortedUnique(namespaceIDs))
				if err := s.applySlotChanges(ctx, ts, existing, add, remove, c, actorID); err != nil {
					return err
				}
				activateMeta["slotsAfter"] = s.sortedReservationIDs(ctx)
			}
			return nil
		}

		// Ранее активированный токен из истории (не активный сейчас):
		// допустим только при revision == maxRevision.
		hist = s.findActivationBySHA(ctx, ts, pt.TokenSHA256)
		if hist != nil {
			reactivate = true
			activateMeta = map[string]any{
				"licenseId": c.LicenseID, "serial": c.Serial, "revision": c.Revision,
				"bindingMode": c.Binding.Mode, "bindingSource": c.Binding.Source,
				"slotsBefore": slotsBefore, "slotsAfter": slotsBefore, "source": "api",
				"reason": "reactivate_existing",
			}
		}

		if activateMeta == nil {
			activateMeta = map[string]any{
				"licenseId": c.LicenseID, "serial": c.Serial, "revision": c.Revision,
				"bindingMode": c.Binding.Mode, "bindingSource": c.Binding.Source,
				"slotsBefore": slotsBefore, "slotsAfter": slotsBefore, "source": "api",
			}
		}
		if active != nil {
			activateMeta["previousLicenseId"] = active.LicenseRef
			activateMeta["previousRevision"] = active.Revision
		}

		// Новая строка истории (UNIQUE token_sha256 / (license_ref, revision)
		// защищают от гонок повторной активации).
		act := &types.LicenseActivation{
			ID:              nextID(),
			LicenseRef:      c.LicenseID,
			Serial:          c.Serial,
			Revision:        c.Revision,
			Customer:        c.Customer,
			Token:           pt.NormalizedToken,
			TokenSHA256:     pt.TokenSHA256,
			IssuedAt:        mustParseRFC3339(c.IssuedAt),
			GraceHours:      c.GraceHours,
			BindingMode:     c.Binding.Mode,
			BindingSource:   c.Binding.Source,
			FingerprintHash: c.Binding.Hash,
			ActivatedAt:     s.effectiveNow(),
			ActivatedBy:     actorID,
		}
		if c.NotBefore != "" {
			t := mustParseRFC3339(c.NotBefore)
			act.NotBefore = &t
		}
		if c.ExpiresAt != "" {
			t := mustParseRFC3339(c.ExpiresAt)
			act.ExpiresAt = &t
		}

		if reactivate {
			// Подтверждаем указатель на существующую строку истории.
			act = hist
		} else {
			if err := store.CreateLicenseActivation(ctx, ts, act); err != nil {
				if errors.Is(err, store.ErrNotUnique) {
					return &license.CodeError{Code: license.CodeRevisionRollback, Message: "same revision already activated"}
				}
				return err
			}
		}

		// Приведение резервов к целевому набору.
		var target []uint64
		if namespaceIDs == nil {
			for _, e := range existing {
				target = append(target, e.NamespaceID)
			}
		} else {
			target = sortedUnique(namespaceIDs)
		}
		add, remove := diffReservations(existing, target)
		if err := s.applySlotChanges(ctx, ts, existing, add, remove, c, actorID); err != nil {
			return err
		}

		stateRow.ActiveActivationID = act.ID
		now := s.effectiveNow()
		stateRow.UpdatedAt = &now
		if err := store.UpdateLicenseState(ctx, ts, stateRow); err != nil {
			return err
		}

		if activateMeta != nil {
			activateMeta["slotsAfter"] = s.sortedReservationIDs(ctx)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Sidecar: maxRevision/lastObservedAt после коммита; ошибка — WARN only.
	s.updateSidecarAfterActivation(c)

	s.recordAction(ctx, buildLicenseActivateAction(activateMeta))

	// Синхронный пересчёт снимка до ответа.
	if err := s.ReloadSnapshot(ctx); err != nil {
		zap.L().Warn("license snapshot reload after activation failed", zap.Error(err))
	}

	return s.Status(ctx)
}

func failedClaims(pc *LicensePrecheckPayload) *license.Claims {
	if pc.Valid {
		return &license.Claims{LicenseID: pc.LicenseID, Serial: pc.Serial, Revision: pc.Revision}
	}
	return nil
}

func (s *LicenseService) findActivationBySHA(ctx context.Context, st store.Storer, sha string) *types.LicenseActivation {
	set, _, err := store.SearchLicenseActivations(ctx, st, types.LicenseActivationFilter{TokenSHA256: sha})
	if err != nil || len(set) == 0 {
		return nil
	}
	return set[0]
}

func (s *LicenseService) sortedReservationIDs(ctx context.Context) []uint64 {
	existing, err := s.loadReservations(ctx, s.st)
	if err != nil {
		return []uint64{}
	}
	ids := make([]uint64, 0, len(existing))
	for _, e := range existing {
		ids = append(ids, e.NamespaceID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func sortedUnique(in []uint64) []uint64 {
	set := map[uint64]bool{}
	out := make([]uint64, 0, len(in))
	for _, id := range in {
		if !set[id] {
			set[id] = true
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func mustParseRFC3339(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t.UTC()
}

// applySlotChanges применяет добавления/удаления резервов (уже в TX).
func (s *LicenseService) applySlotChanges(ctx context.Context, ts store.Storer, existing types.LicenseNamespaceSet, add, remove []uint64, c license.Claims, actorID uint64) error {
	byNs := map[uint64]*types.LicenseNamespace{}
	for _, e := range existing {
		byNs[e.NamespaceID] = e
	}

	for _, id := range remove {
		if e, ok := byNs[id]; ok {
			if err := store.DeleteLicenseNamespaceByID(ctx, ts, e.ID); err != nil {
				return err
			}
		}
	}

	// current аккумулирует строки, созданные в этой TX, чтобы выбор
	// свободного SlotKey видел уже вставленные резервы (unique_slot_key).
	current := filterOutRemoved(existing, remove)
	for _, id := range add {
		if err := s.validateSlotTarget(ctx, ts, id, c.NamespaceSlugs); err != nil {
			return err
		}
		newID := nextID()
		key, err := assignOneSlotKey(current, c.MaxNamespaces != nil, derefMax(c.MaxNamespaces), id, newID)
		if err != nil {
			return err
		}
		row := &types.LicenseNamespace{ID: newID, NamespaceID: id, SlotKey: key, CreatedBy: actorID}
		if err := store.CreateLicenseNamespace(ctx, ts, row); err != nil {
			return err
		}
		current = append(current, row)
	}
	return nil
}

func filterOutRemoved(existing types.LicenseNamespaceSet, removed []uint64) types.LicenseNamespaceSet {
	rm := map[uint64]bool{}
	for _, id := range removed {
		rm[id] = true
	}
	out := make(types.LicenseNamespaceSet, 0, len(existing))
	for _, e := range existing {
		if !rm[e.NamespaceID] {
			out = append(out, e)
		}
	}
	return out
}

func derefMax(m *uint64) uint64 {
	if m == nil {
		return 0
	}
	return *m
}

// copyGrantMap копирует карту грантов (handle/worker → slugs) в снимок,
// чтобы мутации claims внешнего кода не протекали в Runtime.
func copyGrantMap(src map[string][]string) map[string][]string {
	out := make(map[string][]string, len(src))
	for k, v := range src {
		vv := make([]string, len(v))
		copy(vv, v)
		out[k] = vv
	}
	return out
}

// updateSidecarAfterActivation поднимает maxRevision в sidecar после коммита.
func (s *LicenseService) updateSidecarAfterActivation(c license.Claims) {
	_, mergedMax, _ := s.sidecar.loadAndMerge(nil, map[string]uint64{})
	if mergedMax == nil {
		mergedMax = map[string]uint64{}
	}
	mergedMax[c.LicenseID] = mergeMaxRevision(mergedMax[c.LicenseID], c.Revision)

	sf := &LicenseStateFile{
		Version:        licenseStateFileVersion,
		LastObservedAt: s.effectiveNow().Format(time.RFC3339),
		MaxRevisions:   map[string]RevisionRecord{},
	}
	for ref, rev := range mergedMax {
		sf.MaxRevisions[ref] = RevisionRecord{
			MaxRevision: rev,
			LastSeenAt:  s.effectiveNow().Format(time.RFC3339),
		}
	}
	if err := s.sidecar.save(sf); err != nil {
		zap.L().Warn("license sidecar save failed", zap.Error(err))
	}
}

// SetNamespaceSlot резервирует/освобождает слот вручную.
func (s *LicenseService) SetNamespaceSlot(ctx context.Context, namespaceID uint64, reserved bool) error {
	if !s.ac.CanAssignLicenseNamespaces(ctx) {
		return pkgerrors.Unauthorized("not allowed to assign license slots")
	}
	if err := s.requireInteractiveLicenseUser(ctx); err != nil {
		return err
	}

	err := store.Tx(ctx, s.st, func(ctx context.Context, ts store.Storer) error {
		lk, ok := ts.(interface {
			LockLicenseState(ctx context.Context, at time.Time) error
		})
		if !ok {
			return fmt.Errorf("transactional store must expose LockLicenseState")
		}
		if err := lk.LockLicenseState(ctx, s.effectiveNow()); err != nil {
			if err := store.CreateLicenseState(ctx, ts, &types.LicenseState{ID: types.LicenseStateSingletonID}); err != nil {
				return err
			}
			if err := lk.LockLicenseState(ctx, s.effectiveNow()); err != nil {
				return err
			}
		}

		existing, err := s.loadReservations(ctx, ts)
		if err != nil {
			return err
		}

		if !reserved {
			for _, e := range existing {
				if e.NamespaceID == namespaceID {
					if err := store.DeleteLicenseNamespaceByID(ctx, ts, e.ID); err != nil {
						return err
					}
					break
				}
			}
			// Идемпотентный успех при отсутствии резерва.
			return nil
		}

		// Резервирование: глобальное состояние и лимиты активного токена
		// проверяются в enforce строго; в off/warn без валидного токена —
		// свободное планирование.
		mode := s.rt.Mode()
		claims := s.rt.Snapshot().Claims
		if mode == "enforce" {
			ev := s.rt.Snapshot().Evaluate(s.effectiveNow())
			if ev.DenyCode != "" {
				return &license.CodeError{Code: ev.DenyCode, Message: "license check failed: " + ev.DenyCode}
			}
		}
		if claims != nil {
			if err := s.validateSlotTarget(ctx, ts, namespaceID, claims.NamespaceSlugs); err != nil {
				return err
			}
			if claims.MaxNamespaces != nil {
				if _, exists := findReservation(existing, namespaceID); !exists && len(existing) >= int(*claims.MaxNamespaces) {
					return &license.CodeError{Code: license.CodeNamespaceQuotaExceeded, Message: "namespace slot quota exceeded"}
				}
			}
		} else if mode == "enforce" {
			return &license.CodeError{Code: license.CodeMissing, Message: "no active license"}
		}

		if _, exists := findReservation(existing, namespaceID); exists {
			return nil // идемпотентный успех
		}

		newID := nextID()
		key, err := assignOneSlotKey(existing, claims != nil && claims.MaxNamespaces != nil, derefMax(maxOf(claims)), namespaceID, newID)
		if err != nil {
			return err
		}
		return store.CreateLicenseNamespace(ctx, ts, &types.LicenseNamespace{
			ID: newID, NamespaceID: namespaceID, SlotKey: key, CreatedBy: pkgauth.GetIdentityFromContext(ctx).Identity(),
		})
	})
	if err != nil {
		return err
	}

	// FR-042: снимок обновляется синхронно до ответа — следующие бизнес-проверки
	// видят новое состояние резервов без ожидания фонового цикла.
	if err := s.ReloadSnapshot(ctx); err != nil {
		zap.L().Warn("license snapshot reload after slot change failed", zap.Error(err))
	}
	return nil
}

func findReservation(set types.LicenseNamespaceSet, nsID uint64) (*types.LicenseNamespace, bool) {
	for _, e := range set {
		if e.NamespaceID == nsID {
			return e, true
		}
	}
	return nil, false
}

func maxOf(c *license.Claims) *uint64 {
	if c == nil {
		return nil
	}
	return c.MaxNamespaces
}

// recordAction пишет actionlog (после коммита; bootstrap ctx без identity →
// ActorID=0 автоматически).
func (s *LicenseService) recordAction(ctx context.Context, a *actionlog.Action) {
	if s.rec == nil || a == nil {
		return
	}
	s.rec.Record(ctx, a)
}

// ActivateBootstrap активирует LICENSE_FILE при старте (ActivatedBy=0).
func (s *LicenseService) ActivateBootstrap(ctx context.Context) {
	path := strings.TrimSpace(os.Getenv("LICENSE_FILE"))
	if path == "" {
		return
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		zap.L().Warn("license bootstrap: cannot read LICENSE_FILE", zap.String("path", path), zap.Error(err))
		s.markReloadError("license_file_unreadable")
		return
	}

	bCtx := pkgauth.SetIdentityToContext(ctx, pkgauth.Authenticated(0))
	if _, err := s.Activate(bCtx, string(raw), "", nil); err != nil {
		code := license.CodeOf(err)
		// Идемпотентный повтор той же ревизии — INFO, не WARN.
		if code == license.CodeRevisionRollback {
			zap.L().Info("license bootstrap: file revision not above active, ignored", zap.String("path", path))
			return
		}
		zap.L().Warn("license bootstrap: activation failed", zap.String("path", path), zap.String("code", code), zap.Error(err))
		s.markReloadError("license_file_invalid")
		return
	}
	zap.L().Info("license bootstrap: activated from LICENSE_FILE", zap.String("path", path))
}

func (s *LicenseService) markReloadError(code string) {
	snap := *s.rt.Snapshot()
	snap.LastReloadError = code
	s.rt.Replace(&snap)
}

// ReloadSnapshot пересобирает снимок из БД и публикует его в Runtime.
func (s *LicenseService) ReloadSnapshot(ctx context.Context) error {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()

	stateRow, err := s.LoadStateRow(ctx)
	if err != nil {
		s.snapshotKeepOld("db_unavailable")
		return err
	}

	act, err := s.activeActivation(ctx, stateRow)
	if err != nil {
		s.snapshotKeepOld("db_unavailable")
		return err
	}

	reservations, err := s.loadReservations(ctx, s.st)
	if err != nil {
		s.snapshotKeepOld("db_unavailable")
		return err
	}

	namespaces, err := s.existingNamespaces(ctx, s.st)
	if err != nil {
		s.snapshotKeepOld("db_unavailable")
		return err
	}

	now := s.effectiveNow()

	// Высокий водораздел времени: БД + sidecar.
	var dbFloor *time.Time
	if stateRow != nil && stateRow.LastObservedAt != nil {
		dbFloor = stateRow.LastObservedAt
	}
	floor, _, _ := s.sidecar.loadAndMerge(dbFloor, nil)
	if floor.After(now) {
		s.rt.Clock().SetAtomicFloor(floor)
		now = s.effectiveNow()
	}

	snap := &license.Snapshot{
		Mode:              s.rt.Mode(),
		ConfiguredMode:    s.rt.ConfiguredMode(),
		InvalidModeValue:  s.rt.InvalidModeValue(),
		HasToken:          false,
		Slots:             map[uint64]license.SlotInfo{},
		Agents:            map[string][]string{},
		NamespaceSlugList: []string{},
		ActivationID:      0,
		LastLoadedAt:      now,
	}

	if act != nil {
		pt, err := s.verifier.ParseAndVerify(act.Token)
		if err != nil {
			// Активная строка не проходит повторную проверку подписи —
			// статический отказ без прав из колонок.
			snap.HasToken = true
			snap.StaticDenyCode = license.CodeOf(err)
			snap.TokenSHA256 = act.TokenSHA256
			snap.ActivationID = act.ID
		} else {
			c := pt.Claims
			snap.HasToken = true
			snap.Claims = &c
			snap.TokenSHA256 = pt.TokenSHA256
			snap.ActivationID = act.ID
			snap.IssuedAt = mustParseRFC3339(c.IssuedAt)
			snap.NotBefore = mustParseRFC3339(c.NotBefore)
			if c.NotBefore == "" {
				snap.NotBefore = snap.IssuedAt
			}
			if c.ExpiresAt != "" {
				t := mustParseRFC3339(c.ExpiresAt)
				snap.ExpiresAt = &t
			}
			snap.GraceHours = c.GraceHours
			snap.HasNamespaceLimit = c.MaxNamespaces != nil
			snap.MaxNamespaces = derefMax(c.MaxNamespaces)
			snap.NamespaceSlugList = append([]string{}, c.NamespaceSlugs...)
			// Гранты агентов/работников: без копии из claims снимок всегда
			// пустой и enforce отклоняет любой вызов агента (поймано живым
			// E2E-4: токен содержит grants, а runtime их не видел).
			if c.Agents != nil {
				snap.Agents = copyGrantMap(c.Agents)
			}
			if c.Workers != nil {
				snap.Workers = copyGrantMap(c.Workers)
			}
			snap.Serial = c.Serial
			snap.LicenseID = c.LicenseID
			snap.Revision = c.Revision
			snap.Customer = c.Customer

			// Привязка: пересчитываем при устаревании кэша (5 минут).
			if now.Sub(s.rt.Snapshot().FingerprintCheckedAt) > 5*time.Minute {
				bc := s.fp.CheckBinding(c.Binding, now)
				snap.FingerprintCheckedAt = now
				switch bc.Status {
				case license.StatusMismatch:
					snap.StaticDenyCode = license.CodeBindingMismatch
				case license.StatusUnavailable:
					snap.StaticDenyCode = license.CodeBindingUnavailable
				}
			} else {
				snap.FingerprintCheckedAt = s.rt.Snapshot().FingerprintCheckedAt
				snap.StaticDenyCode = s.rt.Snapshot().StaticDenyCode
				if s.rt.Snapshot().StaticDenyCode == license.CodeBindingMismatch ||
					s.rt.Snapshot().StaticDenyCode == license.CodeBindingUnavailable {
					// сохраняем прежний статус привязки до истечения кэша
				}
			}

			// Анти-откат: maxRevision (БД + sidecar) против revision токена.
			maxRev := s.maxRevisionFor(ctx, c.LicenseID)
			snap.ActiveLicenseRefMaxRevision = maxRev
			if c.Revision < maxRev {
				snap.StaticDenyCode = license.CodeRevisionRollback
			}
		}
	}

	// Слоты: только по существующим неудалённым пространствам.
	for _, r := range reservations {
		ns, ok := namespaces[r.NamespaceID]
		if !ok {
			continue
		}
		snap.Slots[r.NamespaceID] = license.SlotInfo{
			NamespaceID: r.NamespaceID,
			Slug:        ns.Slug,
			SlotKey:     r.SlotKey,
			ReservedAt:  r.CreatedAt,
		}
	}

	s.rt.Replace(snap)
	// Мгновенное удаление инструментов/skills нелицензированных агентов из
	// активного каталога (фоновый refreshRemotes может ещё держать их).
	s.dropUnlicensedAgentCatalog()
	return nil
}

// snapshotKeepOld сохраняет прежний валидный снимок с пометкой ошибки.
func (s *LicenseService) snapshotKeepOld(code string) {
	snap := *s.rt.Snapshot()
	snap.LastReloadError = code
	snap.LastLoadedAt = s.effectiveNow()
	s.rt.Replace(&snap)
}

// Status формирует статусный payload (details — только с правом read).
func (s *LicenseService) Status(ctx context.Context) (*LicenseStatusPayload, error) {
	now := s.effectiveNow()
	snap := s.rt.Snapshot()
	ev := snap.Evaluate(now)

	out := &LicenseStatusPayload{
		Mode:             snap.Mode,
		ConfiguredMode:   snap.ConfiguredMode,
		InvalidModeValue: snap.InvalidModeValue,
		State:            ev.State,
		TokenState:       snap.TokenStateName(now),
		DenyCode:         ev.DenyCode,
		ObservedCode:     ev.ObservedCode,
		ExpiringSoon:     ev.ExpiringSoon,
		ServerTime:       now.Format(time.RFC3339),
		CheckedAt:        now.Format(time.RFC3339),
		Permissions: LicensePermissions{
			Read:     s.ac.CanReadLicense(ctx),
			Activate: s.ac.CanActivateLicense(ctx),
			Assign:   s.ac.CanAssignLicenseNamespaces(ctx),
		},
	}
	if snap.ExpiresAt != nil {
		t := snap.ExpiresAt.UTC().Format(time.RFC3339)
		out.ExpiresAt = &t
	}
	if ev.GraceUntil != nil {
		t := ev.GraceUntil.UTC().Format(time.RFC3339)
		out.GraceUntil = &t
	}
	if !snap.NotBefore.IsZero() {
		t := snap.NotBefore.UTC().Format(time.RFC3339)
		out.NotBefore = &t
	}

	if !out.Permissions.Read {
		return out, nil
	}

	// Admin details.
	details := &LicenseAdminDetails{
		GraceHours: snap.GraceHours,
		Binding:    &StatusBindingDetails{},
		Limits: LicenseLimitsDetails{
			MaxNamespaces:  nil,
			UsedSlots:      len(snap.Slots),
			NamespaceSlugs: []string{},
		},
		Agents:      []LicenseAgentGrant{},
		Workers:     []LicenseWorkerGrant{},
		Warn:        LicenseWarnCounters{NamespaceViolations: s.rt.WarnNamespaceCount(), AgentViolations: s.rt.WarnAgentCount(), WorkerViolations: s.rt.WarnWorkerCount()},
		Clock:       LicenseClockDetails{},
		StateFile:   LicenseStateFileDetails{},
		ReloadError: snap.LastReloadError,
	}
	if len(snap.NamespaceSlugList) > 0 {
		details.Limits.NamespaceSlugs = append([]string{}, snap.NamespaceSlugList...)
	}
	if snap.HasNamespaceLimit {
		m := snap.MaxNamespaces
		details.Limits.MaxNamespaces = &m
	}
	if snap.HasToken {
		details.Serial = snap.Serial
		details.LicenseID = snap.LicenseID
		details.Revision = snap.Revision
		details.Customer = snap.Customer
		if !snap.IssuedAt.IsZero() {
			details.IssuedAt = snap.IssuedAt.UTC().Format(time.RFC3339)
		}
		if snap.Claims != nil {
			details.Binding.Mode = snap.Claims.Binding.Mode
			details.Binding.Source = snap.Claims.Binding.Source
			details.Binding.Fingerprint = snap.Claims.Binding.Hash
			bc := s.fp.CheckBinding(snap.Claims.Binding, now)
			details.Binding.Available = bc.Status != license.StatusUnavailable
			details.Binding.Matches = bc.Status == license.StatusMatch
			details.Binding.CheckedAt = bc.CheckedAt.Format(time.RFC3339)
		}
		agents := make([]string, 0, len(snap.Agents))
		for h := range snap.Agents {
			agents = append(agents, h)
		}
		sort.Strings(agents)
		for _, h := range agents {
			details.Agents = append(details.Agents, LicenseAgentGrant{Handle: h, NamespaceSlugs: snap.Agents[h]})
		}
	}
	if snap.ActivationID != 0 {
		details.ActiveActivationID = strconv.FormatUint(snap.ActivationID, 10)
	}

	enabled, path, warnCode := s.sidecar.statusInfo()
	details.StateFile = LicenseStateFileDetails{Enabled: enabled, Path: path, WarningCode: warnCode}

	if row, err := s.LoadStateRow(ctx); err == nil && row != nil && row.LastObservedAt != nil {
		t := row.LastObservedAt.UTC().Format(time.RFC3339)
		details.Clock.LastObservedAt = &t
	}

	out.Details = details
	return out, nil
}

// Fingerprints возвращает кандидатов привязки и статус активной привязки.
func (s *LicenseService) Fingerprints(ctx context.Context) (*LicenseFingerprintsPayload, error) {
	if !s.ac.CanReadLicense(ctx) {
		return nil, pkgerrors.Unauthorized("not allowed to read license")
	}

	out := &LicenseFingerprintsPayload{
		Candidates:    s.fp.Candidates(),
		ActiveBinding: nil,
	}

	snap := s.rt.Snapshot()
	if snap.HasToken && snap.Claims != nil {
		now := s.effectiveNow()
		bc := s.fp.CheckBinding(snap.Claims.Binding, now)
		out.ActiveBinding = &ActiveBindingInfo{
			Mode:              bc.Mode,
			Source:            bc.Source,
			Status:            bc.Status,
			CheckedAt:         bc.CheckedAt.Format(time.RFC3339),
			UnavailableReason: bc.UnavailableReason,
		}
	}
	return out, nil
}

// RequestCode формирует LICREQ1 для выбранной пары (mode, source).
func (s *LicenseService) RequestCode(ctx context.Context, mode, source string) (*LicenseRequestCodePayload, error) {
	if !s.ac.CanActivateLicense(ctx) {
		return nil, pkgerrors.Unauthorized("not allowed to activate license")
	}
	if err := s.requireInteractiveLicenseUser(ctx); err != nil {
		return nil, err
	}

	if !license.ValidBindingPair(mode, source) {
		return nil, &license.CodeError{Code: license.CodeSchemaInvalid, Message: "invalid mode/source pair", Meta: map[string]any{"field": "source"}}
	}

	// Хеш отпечатка выбранного источника.
	var fpHash string
	for _, c := range s.fp.Candidates() {
		if c.Mode == mode && c.Source == source {
			if !c.Available {
				return nil, &license.CodeError{Code: license.CodeBindingUnavailable, Message: "binding source unavailable: " + c.UnavailableReason}
			}
			fpHash = c.Fingerprint
			break
		}
	}
	if fpHash == "" {
		return nil, &license.CodeError{Code: license.CodeBindingUnavailable, Message: "binding source unavailable"}
	}

	req := license.LicenseRequest{
		V:           1,
		Product:     "lowcode",
		Mode:        mode,
		Source:      source,
		Fingerprint: fpHash,
		GeneratedAt: s.effectiveNow().Format(time.RFC3339),
	}
	for _, c := range s.fp.Candidates() {
		if c.Mode == mode && c.Source == source && c.WarningCode != "" {
			req.WarningCode = c.WarningCode
		}
	}

	enc, err := license.EncodeLicenseRequest(req)
	if err != nil {
		return nil, err
	}
	return &LicenseRequestCodePayload{RequestCode: enc, WarningCode: req.WarningCode}, nil
}

// Namespaces возвращает таблицу пространств с признаками резерва.
func (s *LicenseService) Namespaces(ctx context.Context, query string) (*LicenseNamespacesPayload, error) {
	if !s.ac.CanReadLicense(ctx) {
		return nil, pkgerrors.Unauthorized("not allowed to read license")
	}

	snap := s.rt.Snapshot()
	ev := snap.Evaluate(s.effectiveNow())

	filter := composeType.NamespaceFilter{Deleted: filter.StateExcluded}
	if query != "" {
		filter.Query = query
	}
	set, _, err := store.SearchComposeNamespaces(ctx, s.st, filter)
	if err != nil {
		return nil, err
	}

	out := &LicenseNamespacesPayload{
		Items: make([]LicenseNamespaceItem, 0, len(set)),
		Slots: LicenseSlotsInfo{
			HasLimit:      snap.HasNamespaceLimit,
			MaxNamespaces: snap.MaxNamespaces,
			UsedSlots:     len(snap.Slots),
		},
	}
	if snap.HasNamespaceLimit {
		avail := int(snap.MaxNamespaces) - len(snap.Slots)
		if avail < 0 {
			avail = 0
		}
		out.Slots.AvailableSlots = &avail
	}

	for _, ns := range set {
		slot, reserved := snap.Slots[ns.ID]
		item := LicenseNamespaceItem{
			NamespaceID:    strconv.FormatUint(ns.ID, 10),
			Slug:           ns.Slug,
			Name:           ns.Name,
			Enabled:        ns.Enabled,
			Reserved:       reserved,
			LicenseAllowed: len(snap.NamespaceSlugList) == 0 || containsString(snap.NamespaceSlugList, ns.Slug),
		}
		if reserved {
			item.SlotKey = slot.SlotKey
			if i := slotIntFromKey(slot.SlotKey); i >= 0 {
				item.SlotIndex = &i
			}
		}
		// Usable = разрешён слотом, лицензией и глобальным состоянием
		// (Enabled показывается, но в usable не входит — это флаг владельца).
		item.Usable = item.Reserved && item.LicenseAllowed && ev.DenyCode == ""
		switch {
		case !item.LicenseAllowed:
			item.ReasonCode = license.CodeNamespaceSlugNotLicensed
		case !item.Reserved:
			item.ReasonCode = license.CodeNamespaceNotLicensed
		case ev.DenyCode != "":
			item.ReasonCode = ev.DenyCode
		default:
			item.ReasonCode = ""
		}
		out.Items = append(out.Items, item)
	}

	return out, nil
}

// Activations возвращает неизменяемую историю активаций (курсорная пагинация
// в порядке id DESC).
func (s *LicenseService) Activations(ctx context.Context, limit int, cursor string) (*LicenseActivationsPayload, error) {
	if !s.ac.CanReadLicense(ctx) {
		return nil, pkgerrors.Unauthorized("not allowed to read license")
	}

	if limit <= 0 || limit > 100 {
		limit = 50
	}

	f := types.LicenseActivationFilter{
		Paging: filter.Paging{Limit: uint(limit)},
		Sorting: filter.Sorting{Sort: filter.SortExprSet{
			{Column: "id", Descending: true},
		}},
	}

	if cursor != "" {
		pc := &filter.PagingCursor{}
		if err := pc.Decode(cursor); err != nil {
			return nil, &license.CodeError{Code: license.CodeSchemaInvalid, Message: "invalid pageCursor", Meta: map[string]any{"field": "pageCursor"}}
		}
		f.PageCursor = pc
	}

	set, fOut, err := store.SearchLicenseActivations(ctx, s.st, f)
	if err != nil {
		return nil, err
	}

	snap := s.rt.Snapshot()
	out := &LicenseActivationsPayload{
		Items: make([]LicenseActivationItem, 0, len(set)),
		Limit: limit,
	}
	for _, a := range set {
		out.Items = append(out.Items, LicenseActivationItem{
			ActivationID:    strconv.FormatUint(a.ID, 10),
			LicenseID:       a.LicenseRef,
			Serial:          a.Serial,
			Revision:        a.Revision,
			Customer:        a.Customer,
			TokenSHA256:     a.TokenSHA256,
			IssuedAt:        a.IssuedAt.UTC().Format(time.RFC3339),
			ExpiresAt:       formatTimePtr(a.ExpiresAt),
			GraceHours:      a.GraceHours,
			BindingMode:     a.BindingMode,
			BindingSource:   a.BindingSource,
			FingerprintHash: a.FingerprintHash,
			ActivatedAt:     a.ActivatedAt.UTC().Format(time.RFC3339),
			ActivatedBy:     strconv.FormatUint(a.ActivatedBy, 10),
			Active:          a.ID == snap.ActivationID,
		})
	}

	if fOut.NextPage != nil {
		out.NextCursor = fOut.NextPage.String()
		out.HasMore = true
	}
	return out, nil
}

func formatTimePtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// StartBackground запускает фоновый цикл лицензии: периодический пересчёт
// высокого водораздела времени, повторное чтение привязки и аудит переходов
// состояний. Останавливается отменой ctx.
func (s *LicenseService) StartBackground(ctx context.Context) {
	go s.backgroundLoop(ctx)
}

func (s *LicenseService) backgroundLoop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	var lastState string
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.backgroundTick(ctx, &lastState)
		}
	}
}

func (s *LicenseService) backgroundTick(ctx context.Context, lastState *string) {
	// Высокий водораздел времени.
	floor := s.rt.Clock().PersistHighWater()

	now := s.effectiveNow()

	// Персистентная фиксация floor: БД + sidecar (best-effort).
	if row, err := s.LoadStateRow(ctx); err == nil && row != nil {
		row.LastObservedAt = &floor
		t := now
		row.UpdatedAt = &t
		if err := store.UpdateLicenseState(ctx, s.st, row); err != nil {
			zap.L().Warn("license: persist high-water failed", zap.Error(err))
		}
	}

	_, mergedMax, _ := s.sidecar.loadAndMerge(nil, nil)
	sf := &LicenseStateFile{
		Version:        licenseStateFileVersion,
		LastObservedAt: floor.Format(time.RFC3339),
		MaxRevisions:   map[string]RevisionRecord{},
	}
	for ref, rev := range mergedMax {
		sf.MaxRevisions[ref] = RevisionRecord{MaxRevision: rev, LastSeenAt: now.Format(time.RFC3339)}
	}
	if err := s.sidecar.save(sf); err != nil {
		zap.L().Warn("license: sidecar save failed", zap.Error(err))
	}

	// Пересборка снимка (повторное чтение привязки раз в ≤5 минут, свежие
	// slug пространств, гонки активаций из других узлов — вне v1).
	if err := s.ReloadSnapshot(ctx); err != nil {
		zap.L().Warn("license: snapshot reload failed", zap.Error(err))
	}

	// Аудит переходов состояния (один раз на переход).
	ev := s.rt.Snapshot().Evaluate(s.effectiveNow())
	if *lastState != "" && ev.State != *lastState {
		s.recordAction(ctx, buildLicenseStateChangeAction(ev.State))
	}
	*lastState = ev.State
}
