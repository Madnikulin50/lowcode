package aiagent

// Лицензионная инфраструктура удалённых сервисов (specs/010 US2,
// contracts/agent-permit.md §7.1): кэш метаданных permit из /meta,
// реестр адресов для pkg/license, фильтрация каталога по лицензии.

import (
	"context"
	"strconv"
	"strings"
	"sync"

	"github.com/madnikulin50/lowcode/server/pkg/chat"
	"github.com/madnikulin50/lowcode/server/pkg/license"
)

var (
	remoteLeaseMu   sync.RWMutex
	remoteLeaseMeta = map[string]remoteLeaseMetaRec{}
)

type remoteLeaseMetaRec struct {
	lease    string
	required bool
}

// recordRemoteLeaseMeta сохраняет признаки поддержки permit из /meta агента.
func recordRemoteLeaseMeta(baseURL, lease string, required bool) {
	remoteLeaseMu.Lock()
	defer remoteLeaseMu.Unlock()
	remoteLeaseMeta[strings.TrimRight(baseURL, "/")] = remoteLeaseMetaRec{lease: lease, required: required}
}

// LastRemoteLeaseMeta возвращает сохранённые признаки поддержки permit агента.
func LastRemoteLeaseMeta(baseURL string) (lease string, required bool) {
	remoteLeaseMu.RLock()
	defer remoteLeaseMu.RUnlock()
	rec, ok := remoteLeaseMeta[strings.TrimRight(baseURL, "/")]
	if !ok {
		return "", false
	}
	return rec.lease, rec.required
}

// AgentEndpoints отдаёт реестр известных адресов агентов для pkg/license
// (провайдер подключается из system/service через license.SetAgentEndpointProvider).
func AgentEndpoints() []license.AgentEndpoint {
	var out []license.AgentEndpoint
	seen := map[string]bool{}
	for _, conn := range EffectiveConnectors() {
		handle := strings.ToLower(strings.TrimSpace(conn.Handle))
		if handle == "" || ReservedKitName(handle) || seen[handle] {
			continue
		}
		seen[handle] = true
		out = append(out, license.AgentEndpoint{
			Handle:  handle,
			BaseURL: conn.URL,
			Enabled: conn.IsEnabled(),
			Source:  "env",
		})
	}
	return out
}

// DropUnlicensedRemotes немедленно убирает из активного каталога наборы
// инструментов нелицензированных сервисов (allow — предикат лицензии).
func (c *Catalog) DropUnlicensedRemotes(allow func(handle, baseURL string) bool) {
	if c == nil || allow == nil {
		return
	}
	for _, conn := range EffectiveConnectors() {
		handle := strings.ToLower(strings.TrimSpace(conn.Handle))
		if handle == "" || ReservedKitName(handle) {
			continue
		}
		if !allow(handle, conn.URL) {
			c.Unregister(handle)
			setRemoteSkills(handle, RemoteService{})
		}
	}
}

// chatEnvNamespaceID извлекает namespaceID из контекста чата (uint64 или строка).
func chatEnvNamespaceID(ctx context.Context) uint64 {
	v := ctx.Value(chat.EnvNamespaceID)
	switch t := v.(type) {
	case uint64:
		return t
	case int:
		if t > 0 {
			return uint64(t)
		}
	case string:
		if n, err := strconv.ParseUint(strings.TrimSpace(t), 10, 64); err == nil {
			return n
		}
	}
	return 0
}
