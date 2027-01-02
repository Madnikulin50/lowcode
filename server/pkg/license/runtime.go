package license

// Неизменяемый снимок прав в памяти и глобальный Runtime
// (data-model.md §6): горячие проверки пространств — O(1) по atomic.Pointer
// без обращений к БД, ФС и сети. Проверки агентов добавляются в US2
// (agent_runtime.go).

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

type (
	// SlotInfo — резерв слота за пространством в снимке.
	SlotInfo struct {
		NamespaceID uint64
		Slug        string
		SlotKey     string
		ReservedAt  time.Time
	}

	// Snapshot — неизменяемый снимок прав; после публикации не мутируется.
	Snapshot struct {
		Mode             string // эффективный режим: off | warn | enforce
		ConfiguredMode   string // исходная строка режима из env
		InvalidModeValue bool   // непустое неизвестное значение env

		HasToken       bool
		StaticDenyCode string // "" или точный код статической ошибки токена
		Claims         *Claims

		IssuedAt   time.Time
		NotBefore  time.Time // эффективный (notBefore, если непустой, иначе issuedAt)
		ExpiresAt  *time.Time
		GraceHours int

		TokenSHA256  string
		ActivationID uint64

		Slots map[uint64]SlotInfo

		HasNamespaceLimit bool
		MaxNamespaces     uint64
		NamespaceSlugList []string
		Agents            map[string][]string // US2; в US1 не проверяется
		Workers           map[string][]string // ключ работника → slug namespace или ["*"]

		Serial    string
		LicenseID string
		Revision  uint64
		Customer  string

		ActiveLicenseRefMaxRevision uint64

		LastLoadedAt         time.Time
		FingerprintCheckedAt time.Time
		LastReloadError      string
	}

	// Evaluation — результат Evaluate: состояние и коды для баннера/отказа.
	Evaluation struct {
		State        string
		DenyCode     string // код реальной блокировки ("" в off/warn/valid/grace)
		ObservedCode string // информационный код для баннера
		ExpiringSoon bool
		GraceUntil   *time.Time // не-nil только в grace
	}
)

// Состояния лицензии (contracts/rest-api.md §2, FR-022).
const (
	StateDisabled             = "disabled"
	StateUnlicensed           = "unlicensed"
	StateValid                = "valid"
	StateGrace                = "grace"
	StateExpired              = "expired"
	StateInvalid              = "invalid"
	StateNotYetValid          = "not_yet_valid"
	StateBindingMismatch      = "binding_mismatch"
	StateBindingUnavailable   = "binding_unavailable"
	StateRevisionRollback     = "revision_rollback"
	StateVerifierUnconfigured = "verifier_unconfigured"
)

const expiringSoonWindow = 30 * 24 * time.Hour

// Evaluate — детерминированная функция состояния по времени (§6.2, шаги 1–7).
func (s *Snapshot) Evaluate(effectiveNow time.Time) Evaluation {
	return s.evaluate(effectiveNow, true)
}

// TokenStateName — состояние подписанного токена без учёта Mode.
func (s *Snapshot) TokenStateName(now time.Time) string {
	if !s.HasToken {
		return ""
	}
	return s.evaluate(now, false).State
}

func (s *Snapshot) evaluate(now time.Time, withMode bool) Evaluation {
	var out Evaluation
	now = now.UTC()

	if withMode && s.Mode == "off" {
		out.State = StateDisabled
		return out
	}

	if !s.HasToken {
		out.State = StateUnlicensed
		out.DenyCode = CodeMissing
		out.ObservedCode = CodeMissing
		s.finishEvaluate(&out, now)
		return out
	}

	if s.StaticDenyCode != "" {
		out.DenyCode = s.StaticDenyCode
		out.ObservedCode = s.StaticDenyCode
		switch s.StaticDenyCode {
		case CodeVerifierUnconfigured:
			out.State = StateVerifierUnconfigured
		case CodeBindingMismatch:
			out.State = StateBindingMismatch
		case CodeBindingUnavailable:
			out.State = StateBindingUnavailable
		case CodeRevisionRollback:
			out.State = StateRevisionRollback
		default:
			out.State = StateInvalid
		}
		return out
	}

	if now.Add(15 * time.Minute).Before(s.IssuedAt) {
		out.State = StateNotYetValid
		out.DenyCode = CodeClockInvalid
		out.ObservedCode = CodeClockInvalid
		return out
	}

	if now.Add(5 * time.Minute).Before(s.NotBefore) {
		out.State = StateNotYetValid
		out.DenyCode = CodeNotYetValid
		out.ObservedCode = CodeNotYetValid
		return out
	}

	if s.ExpiresAt != nil {
		if now.After(*s.ExpiresAt) && s.GraceHours == 0 {
			out.State = StateExpired
			out.DenyCode = CodeExpired
			out.ObservedCode = CodeExpired
			return out
		}

		graceEnd := s.ExpiresAt.Add(time.Duration(s.GraceHours) * time.Hour)
		if now.After(graceEnd) {
			out.State = StateExpired
			out.DenyCode = CodeExpired
			out.ObservedCode = CodeExpired
			return out
		}
		if now.After(*s.ExpiresAt) {
			out.State = StateGrace
			out.ObservedCode = CodeGraceActive
			graceEndCopy := graceEnd
			out.GraceUntil = &graceEndCopy
			return out
		}
	}

	out.State = StateValid
	s.finishEvaluate(&out, now)
	return out
}

func (s *Snapshot) finishEvaluate(out *Evaluation, now time.Time) {
	if out.State == StateGrace {
		out.ExpiringSoon = false
		return
	}
	if s.ExpiresAt != nil && !now.After(*s.ExpiresAt) && !s.ExpiresAt.After(now.Add(expiringSoonWindow)) {
		out.ExpiringSoon = true
	}
}

// Runtime — атомарно заменяемый снимок + часы + счётчики warn-режима.
type Runtime struct {
	snapshot atomic.Pointer[Snapshot]

	mode           string
	configuredMode string
	invalidMode    bool

	clock atomic.Pointer[Clock]

	warnNs     atomic.Uint64
	warnAgent  atomic.Uint64
	warnWorker atomic.Uint64

	warnObserver atomic.Value // func(kind string, nsID uint64, code string)
	lastWarnCall atomic.Int64
}

// ParseLicenseMode разбирает сырое значение LICENSE_MODE.
func ParseLicenseMode(rawMode string) (effective, configured string, invalid bool) {
	trimmed := strings.TrimSpace(rawMode)
	if trimmed == "" {
		return "off", "off", false
	}

	switch strings.ToLower(trimmed) {
	case "off":
		return "off", "off", false
	case "warn":
		return "warn", "warn", false
	case "enforce":
		return "enforce", "enforce", false
	}

	// Неизвестное непустое значение — fail-closed.
	return "enforce", trimmed, true
}

// NewRuntime конструирует Runtime и немедленно публикует НЕ-nil начальный
// снимок (Snapshot() никогда не возвращает nil).
func NewRuntime(rawMode string, clk *Clock) *Runtime {
	effective, configured, invalid := ParseLicenseMode(rawMode)

	if clk == nil {
		clk = NewSystemClock(time.Time{})
	}

	rt := &Runtime{
		mode:           effective,
		configuredMode: configured,
		invalidMode:    invalid,
	}
	rt.clock.Store(clk)
	rt.snapshot.Store(&Snapshot{
		Mode:              effective,
		ConfiguredMode:    configured,
		InvalidModeValue:  invalid,
		HasToken:          false,
		Slots:             map[uint64]SlotInfo{},
		Agents:            map[string][]string{},
		Workers:           map[string][]string{},
		NamespaceSlugList: []string{},
	})
	return rt
}

// NewRuntimeFromEnv — Runtime из LICENSE_MODE окружения процесса.
func NewRuntimeFromEnv(clk *Clock) *Runtime {
	return NewRuntime(os.Getenv("LICENSE_MODE"), clk)
}

func (rt *Runtime) Mode() string            { return rt.mode }
func (rt *Runtime) ConfiguredMode() string  { return rt.configuredMode }
func (rt *Runtime) InvalidModeValue() bool  { return rt.invalidMode }
func (rt *Runtime) EffectiveNow() time.Time { return rt.clock.Load().EffectiveNow() }
func (rt *Runtime) Clock() *Clock           { return rt.clock.Load() }
func (rt *Runtime) Snapshot() *Snapshot     { return rt.snapshot.Load() }
func (rt *Runtime) EvaluateNow() Evaluation { return rt.Snapshot().Evaluate(rt.EffectiveNow()) }

// SetClock заменяет часы Runtime.
func (rt *Runtime) SetClock(c *Clock) {
	if c != nil {
		rt.clock.Store(c)
	}
}

// Replace атомарно публикует глубокую копию снимка (nil — игнорируется).
// После Replace мутация исходных карт/срезов вызывающим кодом не влияет на
// опубликованный снимок.
func (rt *Runtime) Replace(s *Snapshot) {
	if s == nil {
		return
	}

	cp := *s

	cp.Slots = make(map[uint64]SlotInfo, len(s.Slots))
	for k, v := range s.Slots {
		cp.Slots[k] = v
	}

	cp.Agents = make(map[string][]string, len(s.Agents))
	for k, v := range s.Agents {
		vv := make([]string, len(v))
		copy(vv, v)
		cp.Agents[k] = vv
	}

	cp.Workers = copyGrants(s.Workers)

	if s.NamespaceSlugList != nil {
		sl := make([]string, len(s.NamespaceSlugList))
		copy(sl, s.NamespaceSlugList)
		cp.NamespaceSlugList = sl
	}

	if s.Claims != nil {
		cl := *s.Claims
		if s.Claims.NamespaceSlugs != nil {
			sl := make([]string, len(s.Claims.NamespaceSlugs))
			copy(sl, s.Claims.NamespaceSlugs)
			cl.NamespaceSlugs = sl
		}
		if s.Claims.Agents != nil {
			am := make(map[string][]string, len(s.Claims.Agents))
			for k, v := range s.Claims.Agents {
				vv := make([]string, len(v))
				copy(vv, v)
				am[k] = vv
			}
			cl.Agents = am
		}
		if s.Claims.Workers != nil {
			cl.Workers = copyGrants(s.Claims.Workers)
		}
		cp.Claims = &cl
	}

	if s.ExpiresAt != nil {
		ex := *s.ExpiresAt
		cp.ExpiresAt = &ex
	}

	rt.snapshot.Store(&cp)
}

// SetWarnObserver регистрирует callback наблюдения warn-режима
// (kind: "namespace" | "agent" | "worker"). Вызывается троттлированно, без блокировки
// горячего пути.
func (rt *Runtime) SetWarnObserver(fn func(kind string, nsID uint64, code string)) {
	if fn == nil {
		rt.warnObserver.Store((func(string, uint64, string))(nil))
		return
	}
	rt.warnObserver.Store(fn)
}

const warnThrottle = time.Second

func (rt *Runtime) notifyWarn(kind string, nsID uint64, code string) {
	now := time.Now().UnixNano()
	if now-rt.lastWarnCall.Load() < int64(warnThrottle) {
		return
	}
	rt.lastWarnCall.Store(now)

	fn, _ := rt.warnObserver.Load().(func(string, uint64, string))
	if fn != nil {
		fn(kind, nsID, code)
	}
}

// CheckNamespaceBusiness — горячая проверка бизнес-операции в пространстве.
func (rt *Runtime) CheckNamespaceBusiness(_ context.Context, namespaceID uint64) error {
	return rt.checkNamespace(namespaceID)
}

// CheckNamespaceBackground — проверка для фоновых потоков (Kafka ingest, RAG).
func (rt *Runtime) CheckNamespaceBackground(namespaceID uint64) error {
	return rt.checkNamespace(namespaceID)
}

func (rt *Runtime) checkNamespace(namespaceID uint64) error {
	if rt.mode == "off" {
		return nil
	}

	ev := rt.Snapshot().Evaluate(rt.EffectiveNow())

	if rt.mode == "warn" {
		if ev.DenyCode != "" {
			rt.warnNs.Add(1)
			rt.notifyWarn("namespace", namespaceID, ev.DenyCode)
			return nil
		}
		if namespaceID == 0 {
			rt.warnNs.Add(1)
			rt.notifyWarn("namespace", namespaceID, CodeNamespaceNotLicensed)
			return nil
		}
		if _, ok := rt.Snapshot().Slots[namespaceID]; !ok {
			rt.warnNs.Add(1)
			rt.notifyWarn("namespace", namespaceID, CodeNamespaceNotLicensed)
		}
		return nil
	}

	// enforce
	if ev.DenyCode != "" {
		return &CodeError{Code: ev.DenyCode, Message: "license check failed: " + ev.DenyCode}
	}
	if namespaceID == 0 {
		return &CodeError{Code: CodeNamespaceNotLicensed, Message: "namespace is not licensed"}
	}
	if _, ok := rt.Snapshot().Slots[namespaceID]; !ok {
		return &CodeError{Code: CodeNamespaceNotLicensed, Message: "namespace is not licensed"}
	}
	return nil
}

// AllowsNamespaceInList — разрешено ли пространство в списках навигации
// (Enabled не учитывается — только слот и глобальное состояние).
func (rt *Runtime) AllowsNamespaceInList(namespaceID uint64) bool {
	if rt.mode == "off" || rt.mode == "warn" {
		return true
	}

	ev := rt.Snapshot().Evaluate(rt.EffectiveNow())
	if ev.DenyCode != "" {
		return false
	}
	_, ok := rt.Snapshot().Slots[namespaceID]
	return ok
}

func (rt *Runtime) WarnNamespaceCount() uint64 { return rt.warnNs.Load() }
func (rt *Runtime) WarnAgentCount() uint64     { return rt.warnAgent.Load() }
func (rt *Runtime) WarnWorkerCount() uint64    { return rt.warnWorker.Load() }

// IncWarnAgent инкрементирует счётчик warn-нарушений агентов (US2).
func (rt *Runtime) IncWarnAgent(code string) {
	rt.warnAgent.Add(1)
	rt.notifyWarn("agent", 0, code)
}

// CheckWorker проверяет право запуска ИИ-работника с ключом лицензирования
// licenseKey (ключ шаблона или "custom") в namespace со slug namespaceSlug.
// off — без проверок; warn — полная оценка со счётчиком и наблюдателем
// (kind "worker"), но без блокировки; enforce — отказ с кодом причины.
func (rt *Runtime) CheckWorker(licenseKey, namespaceSlug string) error {
	if rt.mode == "off" {
		return nil
	}

	code, msg := rt.evaluateWorker(licenseKey, namespaceSlug)
	if code == "" {
		return nil
	}

	if rt.mode == "warn" {
		rt.warnWorker.Add(1)
		rt.notifyWarn("worker", 0, code)
		return nil
	}
	return &CodeError{Code: code, Message: msg}
}

// CheckAgent проверяет право использовать агента платформы с ручкой handle в
// namespace со slug namespaceSlug по грантам claims.agents. Режимы как у
// CheckWorker: off — без проверок, warn — счётчик без блокировки, enforce —
// отказ с кодом agent_not_licensed или agent_namespace_not_licensed.
func (rt *Runtime) CheckAgent(handle, namespaceSlug string) error {
	if rt.mode == "off" {
		return nil
	}

	snap := rt.Snapshot()
	code, msg := "", ""
	if ev := snap.Evaluate(rt.EffectiveNow()); ev.DenyCode != "" {
		code, msg = ev.DenyCode, "license check failed: "+ev.DenyCode
	} else if slugs, ok := snap.Agents[handle]; !ok {
		code, msg = CodeAgentNotLicensed, "agent is not licensed"
	} else {
		code, msg = CodeAgentNamespaceNotLicensed, "agent is not licensed for this namespace"
		for _, s := range slugs {
			if s == "*" || s == namespaceSlug {
				return nil
			}
		}
	}

	if rt.mode == "warn" {
		rt.IncWarnAgent(code)
		return nil
	}
	return &CodeError{Code: code, Message: msg}
}

// AllowsWorkerInList — предлагать ли работника для вызова в списках:
// в enforce нелицензированные скрываются, в off и warn показываются всегда.
func (rt *Runtime) AllowsWorkerInList(licenseKey, namespaceSlug string) bool {
	if rt.mode != "enforce" {
		return true
	}
	code, _ := rt.evaluateWorker(licenseKey, namespaceSlug)
	return code == ""
}

// WorkerKeyLicensed — есть ли у ключа работника грант хотя бы на один
// namespace; нужен для пометки «не лицензирован» в списке администратора.
// В off и warn пометки нет: нарушение там не блокирует работу.
func (rt *Runtime) WorkerKeyLicensed(licenseKey string) bool {
	if rt.mode != "enforce" {
		return true
	}
	snap := rt.Snapshot()
	if ev := snap.Evaluate(rt.EffectiveNow()); ev.DenyCode != "" {
		return false
	}
	_, ok := snap.Workers[licenseKey]
	return ok
}

// evaluateWorker возвращает код отказа ("" — разрешено) без учёта режима.
func (rt *Runtime) evaluateWorker(licenseKey, namespaceSlug string) (code, msg string) {
	snap := rt.Snapshot()
	if ev := snap.Evaluate(rt.EffectiveNow()); ev.DenyCode != "" {
		return ev.DenyCode, "license check failed: " + ev.DenyCode
	}

	slugs, ok := snap.Workers[licenseKey]
	if !ok {
		return CodeWorkerNotLicensed, "worker is not licensed"
	}
	for _, s := range slugs {
		if s == "*" || s == namespaceSlug {
			return "", ""
		}
	}
	return CodeWorkerNamespaceNotLicensed, "worker is not licensed for this namespace"
}

func copyGrants(src map[string][]string) map[string][]string {
	out := make(map[string][]string, len(src))
	for k, v := range src {
		vv := make([]string, len(v))
		copy(vv, v)
		out[k] = vv
	}
	return out
}

// Глобальный реестр Runtime (в тестах без инициализации — режим off).
var (
	defaultRuntime atomic.Pointer[Runtime]
)

func init() {
	defaultRuntime.Store(NewRuntime("off", nil))
}

// Default возвращает глобальный Runtime (никогда не nil).
func Default() *Runtime { return defaultRuntime.Load() }

// SetDefault заменяет глобальный Runtime.
func SetDefault(rt *Runtime) {
	if rt != nil {
		defaultRuntime.Store(rt)
	}
}
