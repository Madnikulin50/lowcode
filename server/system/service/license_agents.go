package service

// Агенты лицензии (specs/010 US2): обзор грантов/endpoint, проба permit
// (probe-lease), подключение провайдера адресов из aiagent и мгновенный
// сброс каталога удалённых инструментов при пересчёте прав.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/madnikulin50/lowcode/server/pkg/aiagent"
	"github.com/madnikulin50/lowcode/server/pkg/license"
	"go.uber.org/zap"
)

type (
	// LicenseAgentsPayload — обзор для GET /license/agents.
	LicenseAgentsPayload struct {
		Grants    []LicenseAgentGrant `json:"grants"`
		Endpoints []licenseAgentEP    `json:"endpoints"`
	}

	licenseAgentEP struct {
		Handle         string `json:"handle"`
		BaseURL        string `json:"baseURL"`
		Source         string `json:"source"`
		LeaseSupport   string `json:"leaseSupport"`
		LeaseRequired  bool   `json:"leaseRequired"`
		CatalogAllowed bool   `json:"catalogAllowed"`
	}

	// LicenseProbeLeasePayload — результат POST /license/agents/probe-lease.
	LicenseProbeLeasePayload struct {
		Handle        string `json:"handle"`
		BaseURL       string `json:"baseURL"`
		OK            bool   `json:"ok"`
		Code          string `json:"code"`
		Reason        string `json:"reason"`
		LeaseSupport  string `json:"leaseSupport"`
		LeaseRequired bool   `json:"leaseRequired"`
	}
)

// LicenseRBACError помечает RBAC-отказ от лицензионного (Op — операция).
type LicenseRBACError struct{ Op string }

func (e *LicenseRBACError) Error() string { return "not allowed to " + e.Op + " license agents" }

// AgentsOverview собирает гранты активной лицензии и известные endpoint'ы.
func (s *LicenseService) AgentsOverview(ctx context.Context) (*LicenseAgentsPayload, error) {
	if !s.ac.CanReadLicense(ctx) {
		return nil, &LicenseRBACError{Op: "read"}
	}

	snap := s.rt.Snapshot()
	out := &LicenseAgentsPayload{
		Grants:    []LicenseAgentGrant{},
		Endpoints: []licenseAgentEP{},
	}

	handles := make([]string, 0, len(snap.Agents))
	for h := range snap.Agents {
		handles = append(handles, h)
	}
	sortStrings(handles)
	for _, h := range handles {
		out.Grants = append(out.Grants, LicenseAgentGrant{
			Handle:         h,
			NamespaceSlugs: snap.Agents[h],
		})
	}

	for _, ep := range aiagent.AgentEndpoints() {
		lease, required := aiagent.LastRemoteLeaseMeta(ep.BaseURL)
		out.Endpoints = append(out.Endpoints, licenseAgentEP{
			Handle:         ep.Handle,
			BaseURL:        ep.BaseURL,
			Source:         ep.Source,
			LeaseSupport:   lease,
			LeaseRequired:  required,
			CatalogAllowed: s.rt.CheckAgentCatalog(ep.Handle, ep.BaseURL),
		})
	}

	return out, nil
}

func sortStrings(in []string) {
	for i := 1; i < len(in); i++ {
		for j := i; j > 0 && in[j-1] > in[j]; j-- {
			in[j-1], in[j] = in[j], in[j-1]
		}
	}
}

// ProbeAgentLease выполняет диагностическую пробу permit на агенте
// (POST <base>/license-lease/verify) и нормализует ответ.
func (s *LicenseService) ProbeAgentLease(ctx context.Context, handle, baseURL string) (*LicenseProbeLeasePayload, error) {
	if !s.ac.CanActivateLicense(ctx) {
		return nil, &LicenseRBACError{Op: "probe"}
	}

	canonical, err := s.rt.CheckAgentBaseURL(handle, baseURL)
	if err != nil {
		return nil, err
	}
	if canonical == "" {
		return nil, &license.CodeError{Code: license.CodeAgentEndpointNotLicensed, Message: "agent endpoint not registered"}
	}

	secret := strings.TrimSpace(os.Getenv("LICENSE_LEASE_SECRET"))
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("AGENT_SHARED_SECRET"))
	}
	if secret == "" {
		return nil, &license.CodeError{Code: license.CodeLeaseRequired, Message: "no lease secret configured"}
	}

	target := strings.TrimRight(baseURL, "/") + "/license-lease/verify"
	body := []byte(`{}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	rt := license.Default()
	rtNS := uint64(0)
	if err := rt.PrepareAgentHTTPCall(ctx, req, body, canonical, rtNS, license.AgentAccessOperation); err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return &LicenseProbeLeasePayload{
			Handle: canonical, BaseURL: baseURL,
			OK: false, Code: "unreachable", Reason: err.Error(),
			LeaseSupport: probeLeaseSupport(baseURL),
		}, nil
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	code, reason := probeCodeFromResponse(resp.StatusCode, raw)

	out := &LicenseProbeLeasePayload{
		Handle:       canonical,
		BaseURL:      baseURL,
		OK:           resp.StatusCode == http.StatusOK,
		Code:         code,
		Reason:       reason,
		LeaseSupport: probeLeaseSupport(baseURL),
	}
	_, out.LeaseRequired = aiagent.LastRemoteLeaseMeta(baseURL)
	return out, nil
}

func probeLeaseSupport(baseURL string) string {
	lease, required := aiagent.LastRemoteLeaseMeta(baseURL)
	switch {
	case lease != "":
		return lease
	case required:
		return "required"
	default:
		return "unknown"
	}
}

// probeCodeFromResponse извлекает код/причину из ответа агента
// (rest-api.md §3.6).
func probeCodeFromResponse(status int, raw []byte) (code, reason string) {
	var body struct {
		Error  string `json:"error"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal(raw, &body) == nil {
		if body.Error != "" {
			code = body.Error
		}
		if body.Reason != "" {
			reason = body.Reason
		}
	}
	if code == "" {
		switch status {
		case http.StatusOK:
			code = "ok"
		case http.StatusForbidden:
			code = "forbidden"
		case http.StatusServiceUnavailable:
			code = "unavailable"
		default:
			code = "http_" + itoa(status)
		}
	}
	return code, reason
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [8]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// dropUnlicensedAgentCatalog сразу убирает инструменты нелицензированных
// агентов из активного каталога (вызывается после ReloadSnapshot).
func (s *LicenseService) dropUnlicensedAgentCatalog() {
	aiagent.DefaultCatalog().DropUnlicensedRemotes(func(handle, baseURL string) bool {
		return s.rt.CheckAgentCatalog(handle, baseURL)
	})
}

var _ = zap.NewNop
