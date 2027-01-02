package license

// Реестр адресов агентов и проверки прав агентов на Runtime
// (contracts/agent-permit.md §5.2, §7.1, FR-029/FR-031). Провайдер реестра
// подключается из system/service (чтобы pkg/license не импортировал aiagent).

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
)

var (
	agentProvMu sync.RWMutex
	agentProvFn func() []AgentEndpoint
)

// SetAgentEndpointProvider подключает (или отключает при nil) поставщика
// реестра известных адресов агентов.
func SetAgentEndpointProvider(fn func() []AgentEndpoint) {
	agentProvMu.Lock()
	defer agentProvMu.Unlock()
	agentProvFn = fn
}

func agentEndpoints() []AgentEndpoint {
	agentProvMu.RLock()
	fn := agentProvFn
	agentProvMu.RUnlock()
	if fn == nil {
		return nil
	}
	return fn()
}

func normalizeHandle(h string) string {
	return strings.ToLower(strings.TrimSpace(h))
}

// agentGrantSlugs возвращает грант агента из снимка (nil, false — нет гранта).
func (rt *Runtime) agentGrantSlugs(handle string) ([]string, bool) {
	snap := rt.Snapshot()
	if snap.Agents == nil {
		return nil, false
	}
	slugs, ok := snap.Agents[normalizeHandle(handle)]
	return slugs, ok
}

// checkAgentOperation — общая проверка прав вызова агента (FR-029/FR-031).
func (rt *Runtime) checkAgentOperation(handle string, targetNS uint64) error {
	if rt.mode == "off" {
		return nil
	}

	ev := rt.Snapshot().Evaluate(rt.EffectiveNow())
	if rt.mode == "warn" {
		if ev.DenyCode != "" {
			rt.IncWarnAgent(ev.DenyCode)
		}
		return nil
	}

	// enforce
	if ev.DenyCode != "" {
		return &CodeError{Code: ev.DenyCode, Message: "license check failed: " + ev.DenyCode}
	}

	grant, ok := rt.agentGrantSlugs(handle)
	if !ok {
		return &CodeError{Code: CodeAgentNotLicensed, Message: "agent not licensed: " + handle}
	}

	if len(grant) == 1 && grant[0] == "*" {
		if targetNS > 0 {
			// "*" разрешает любое лицензированное пространство.
			snap := rt.Snapshot()
			slot, ok := snap.Slots[targetNS]
			if !ok {
				return &CodeError{Code: CodeNamespaceNotLicensed, Message: "namespace is not licensed"}
			}
			_ = slot
			return nil
		}
		return nil
	}

	// Конкретный список slug: требуется определённое пространство.
	if targetNS == 0 {
		return &CodeError{Code: CodeAgentNamespaceNotLicensed, Message: "agent " + handle + " requires a namespace"}
	}

	snap := rt.Snapshot()
	slot, ok := snap.Slots[targetNS]
	if !ok {
		return &CodeError{Code: CodeNamespaceNotLicensed, Message: "namespace is not licensed"}
	}
	for _, s := range grant {
		if s == slot.Slug {
			return nil
		}
	}
	return &CodeError{
		Code:    CodeAgentNamespaceNotLicensed,
		Message: "agent " + handle + " not allowed in namespace " + slot.Slug,
	}
}

// CheckAgentOperation — публичная проверка прав (без выпуска permit).
func (rt *Runtime) CheckAgentOperation(handle string, _ string, targetNS uint64) error {
	return rt.checkAgentOperation(handle, targetNS)
}

// CheckAgentCatalog — разрешена ли публикация tools/skills/живых узлов
// сервиса (в off/warn — всегда true; в enforce — грант + пара с реестром).
func (rt *Runtime) CheckAgentCatalog(handle string, baseURL string) bool {
	if rt.mode == "off" || rt.mode == "warn" {
		return true
	}

	if _, ok := rt.agentGrantSlugs(handle); !ok {
		return false
	}

	want := cleanBase(baseURL)
	if want == "" {
		return false
	}
	for _, e := range agentEndpoints() {
		if normalizeHandle(e.Handle) == normalizeHandle(handle) && cleanBase(e.BaseURL) == want {
			return true
		}
	}
	return false
}

// CheckAgentBaseURL проверяет пару (handle, baseURL) по реестру; возвращает
// канонический handle при совпадении (off/warn — пустой handle и nil-ошибка
// при несовпадении; enforce — agent_endpoint_not_licensed).
func (rt *Runtime) CheckAgentBaseURL(handle string, baseURL string) (string, error) {
	h := normalizeHandle(handle)
	want := cleanBase(baseURL)
	if want == "" {
		if rt.mode == "enforce" {
			return "", &CodeError{Code: CodeAgentEndpointNotLicensed, Message: "agent endpoint not licensed"}
		}
		return "", nil
	}

	for _, e := range agentEndpoints() {
		if normalizeHandle(e.Handle) == h && cleanBase(e.BaseURL) == want {
			return e.Handle, nil
		}
	}

	if rt.mode == "enforce" {
		return "", &CodeError{Code: CodeAgentEndpointNotLicensed, Message: "agent endpoint not licensed"}
	}
	return "", nil
}

// ResolveAgentEndpoint находит handle по полному URL (longest-prefix, D-14).
func (rt *Runtime) ResolveAgentEndpoint(fullURL string) (handle string, entryBaseURL string, known bool, ambiguous bool) {
	h, base, known, ambiguous := resolveAgentEndpointIn(agentEndpoints(), fullURL)
	if ambiguous && rt.mode == "enforce" {
		return h, base, known, true
	}
	return h, base, known, ambiguous
}

// PrepareAgentHTTPCall — общая точка: удаление входящего заголовка, проверка
// прав (Operation/Result), нормализация query namespaceID, выпуск permit
// (включая off/warn — для бесшовного перехода агентов на required=true).
func (rt *Runtime) PrepareAgentHTTPCall(ctx context.Context, req *http.Request, bodyBytes []byte, canonicalHandle string, contextNS uint64, kind AgentAccessKind) error {
	req.Header.Del(HeaderLicenseLease)

	if kind == AgentAccessDiagnostic {
		return nil
	}

	if err := rt.checkAgentOperation(canonicalHandle, 0); err != nil {
		// Проверка гранта/глобального состояния: targetNS проверяется ниже
		// по итоговому ns (checkAgentOperation с 0 не требует конкретного ns
		// только для ["*"]).
		if rt.mode == "enforce" {
			grant, ok := rt.agentGrantSlugs(canonicalHandle)
			if !ok {
				return err
			}
			if len(grant) != 1 || grant[0] != "*" {
				// Нужен конкретный ns — продолжаем к вычислению targetNS.
			} else {
				return nil
			}
		} else {
			return nil
		}
	}

	// Сбор namespaceID из body и query.
	bodyNS, hasBodyNS, err := namespaceIDFromBody(bodyBytes)
	if err != nil {
		return err
	}
	q := req.URL.Query()
	queryNSValues := nonEmptyQueryNS(q["namespaceID"])

	// Согласованность body/query: разные непустые значения — отказ.
	for _, qv := range queryNSValues {
		if hasBodyNS && qv != bodyNS {
			return &CodeError{Code: CodeAgentNamespaceNotLicensed, Message: "conflicting namespaceID in body and query"}
		}
	}

	if rt.mode == "enforce" {
		if hasBodyNS {
			if err := rt.CheckNamespaceBusiness(ctx, bodyNS); err != nil {
				return err
			}
		}
		for _, qv := range queryNSValues {
			if err := rt.CheckNamespaceBusiness(ctx, qv); err != nil {
				return err
			}
		}
	}

	// Итоговый ns: body → query → contextNS.
	var targetNS uint64
	if hasBodyNS {
		targetNS = bodyNS
	} else if len(queryNSValues) > 0 {
		targetNS = queryNSValues[0]
	} else {
		targetNS = contextNS
	}

	if err := rt.checkAgentOperation(canonicalHandle, targetNS); err != nil {
		return err
	}

	nsStr := ""
	if targetNS > 0 {
		nsStr = strconv.FormatUint(targetNS, 10)
	}
	if nsStr != "" {
		q.Set("namespaceID", nsStr)
	} else {
		q.Del("namespaceID")
	}
	req.URL.RawQuery = q.Encode()

	// Выпуск permit (в том числе в off/warn).
	secret := strings.TrimSpace(os.Getenv("LICENSE_LEASE_SECRET"))
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("AGENT_SHARED_SECRET"))
	}
	if secret == "" {
		return nil
	}

	claims, err := NewPlatformLeaseClaims(canonicalHandle, req.Method, req.URL.EscapedPath(), nsStr, req.ContentLength, bodyBytes, rt.EffectiveNow(), defaultLeaseTTL)
	if err != nil {
		return err
	}
	token, err := IssueLease(DeriveLeaseKey(secret), claims)
	if err != nil {
		return err
	}
	req.Header.Set(HeaderLicenseLease, token)
	return nil
}

// namespaceIDFromBody извлекает namespaceID из JSON-объекта тела (число или
// десятичная строка).
func namespaceIDFromBody(body []byte) (uint64, bool, error) {
	if len(body) == 0 {
		return 0, false, nil
	}
	var obj struct {
		NamespaceID json.RawMessage `json:"namespaceID"`
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	if err := dec.Decode(&obj); err != nil || len(obj.NamespaceID) == 0 {
		return 0, false, nil
	}

	raw := strings.TrimSpace(string(obj.NamespaceID))
	if raw == "" || raw == "null" {
		return 0, false, nil
	}

	var n uint64
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(obj.NamespaceID, &s); err != nil {
			return 0, false, nil
		}
		s = strings.TrimSpace(s)
		if s == "" || s == "0" {
			return 0, false, nil
		}
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil || v == 0 {
			return 0, false, &CodeError{Code: CodeSchemaInvalid, Message: "invalid namespaceID in body", Meta: map[string]any{"field": "namespaceID"}}
		}
		n = v
	} else {
		if err := json.Unmarshal(obj.NamespaceID, &n); err != nil || n == 0 {
			return 0, false, nil
		}
	}
	return n, true, nil
}

// nonEmptyQueryNS возвращает валидные непустые значения query namespaceID.
func nonEmptyQueryNS(values []string) []uint64 {
	out := make([]uint64, 0, len(values))
	for _, v := range values {
		v = strings.TrimSpace(v)
		if v == "" || v == "0" {
			continue
		}
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n == 0 {
			continue
		}
		out = append(out, n)
	}
	return out
}
