package rest

// Прокси к ПТО-агенту с лицензированием (specs/010 US2, FR-030/FR-031,
// contracts/agent-permit.md §7.2): внешний guard по namespaceID + RBAC +
// грант агента pto; внутри — permitRoundTripper с выпуском X-License-Lease
// по финальному запросу после Director.

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	composeService "github.com/madnikulin50/lowcode/server/compose/service"
	"github.com/madnikulin50/lowcode/server/pkg/auth"
	"github.com/madnikulin50/lowcode/server/pkg/license"
)

// buildPtoAgentProxy строит ReverseProxy на цель rawBase с
// permitRoundTripper (свежий прокси на каждый вызов — без sync.Once).
func buildPtoAgentProxy(rawBase string) (*httputil.ReverseProxy, error) {
	target, err := url.Parse(rawBase)
	if err != nil {
		return nil, err
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	director := proxy.Director
	proxy.Director = func(req *http.Request) {
		director(req)
		path := req.URL.Path
		for _, prefix := range []string{"/api/compose/pto", "/compose/pto"} {
			if strings.HasPrefix(path, prefix) {
				path = strings.TrimPrefix(path, prefix)
				break
			}
		}
		if path == "" {
			path = "/"
		}
		req.URL.Path = path
		req.Host = target.Host
		// Входящий permit клиента никогда не пробрасывается (§5.2 шаг 1).
		req.Header.Del(license.HeaderLicenseLease)
	}
	proxy.Transport = &permitRoundTripper{base: http.DefaultTransport}
	return proxy, nil
}

// permitRoundTripper выпускает permit для защищённых путей ПТО после Director.
type permitRoundTripper struct {
	base http.RoundTripper
}

func (t *permitRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}

	// Диагностика и worker-results — без permit (FR-031).
	if isPtoDiagnostic(req.Method, req.URL.EscapedPath()) {
		return base.RoundTrip(req)
	}

	// Тело: non-stream (≤8MiB и известная длина) буферизуется и
	// восстанавливается; stream не читается.
	var bodyBytes []byte
	if req.Body != nil && !license.IsStreamBody(req.ContentLength) {
		raw, err := io.ReadAll(io.LimitReader(req.Body, license.MaxBodyHashBytes+1))
		if err != nil {
			return nil, err
		}
		req.Body.Close()
		if int64(len(raw)) > license.MaxBodyHashBytes {
			// Больше лимита после чтения — режим stream с фактическим телом;
			// permit в stream-режиме без чтения тела уже невозможен — отказ.
			return nil, &license.CodeError{Code: license.CodeLeaseInvalid, Message: "pto proxy body too large"}
		}
		bodyBytes = raw
		req.Body = io.NopCloser(bytes.NewReader(raw))
		req.ContentLength = int64(len(raw))
		req.GetBody = func() (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(raw)), nil
		}
	}

	ns, _ := strconv.ParseUint(req.URL.Query().Get("namespaceID"), 10, 64)
	kind := license.AgentAccessOperation
	if req.Method == http.MethodGet {
		kind = license.AgentAccessResult
	}

	if err := license.Default().PrepareAgentHTTPCall(req.Context(), req, bodyBytes, "pto", ns, kind); err != nil {
		return nil, err
	}
	return base.RoundTrip(req)
}

// isPtoDiagnostic — диагностические маршруты агента без permit.
func isPtoDiagnostic(method, escapedPath string) bool {
	if method == http.MethodGet && (escapedPath == "/health" || strings.HasSuffix(escapedPath, "/status")) {
		return true
	}
	if method == http.MethodPost && strings.HasSuffix(escapedPath, "/worker-results") {
		return true
	}
	return false
}

// isPtoProtected — защищённые бизнес-пути ПТО (список 6.3.3).
func isPtoProtected(method, escapedPath string) bool {
	if isPtoDiagnostic(method, escapedPath) {
		return false
	}
	segments := strings.Split(escapedPath, "/")
	last := ""
	if len(segments) > 0 {
		last = segments[len(segments)-1]
	}
	switch {
	case method == http.MethodPost && (last == "files" || last == "processing" || last == "restart"):
		return true
	case method == http.MethodGet && (last == "vor.xlsx" || last == "vor.json" || last == "extraction"):
		return true
	case method == http.MethodGet && len(segments) >= 3 && segments[len(segments)-2] == "files":
		return true
	}
	return false
}

// MountPtoProxyRoutes — /pto/* (hand-written; protected group).
func MountPtoProxyRoutes(r chi.Router) {
	mountPtoProxyWithTarget(r, ptoAgentBaseURL())
}

func ptoAgentBaseURL() string {
	raw := strings.TrimRight(strings.TrimSpace(os.Getenv("PTO_AGENT_URL")), "/")
	if raw == "" {
		raw = "http://127.0.0.1:8101"
	}
	return raw
}

// mountPtoProxyWithTarget регистрирует обработчик с явным адресом upstream.
func mountPtoProxyWithTarget(r chi.Router, rawBase string) {
	proxy, err := buildPtoAgentProxy(rawBase)
	if err != nil {
		proxy = nil
	}

	r.Handle("/pto/*", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		ctx := req.Context()
		if !auth.GetIdentityFromContext(ctx).Valid() {
			writeAIResponsesError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		if proxy == nil {
			writeAIResponsesError(w, http.StatusBadGateway, "pto_agent_unavailable", "ПТО-агент недоступен")
			return
		}

		path := ptoInnerPath(req.URL.Path)
		if isPtoProtected(req.Method, path) {
			if err := checkPtoProxyLicense(ctx, req, rawBase); err != nil {
				if code := license.CodeOf(err); code != "" {
					license.WriteHTTPError(w, http.StatusForbidden, err)
					return
				}
				writeAIResponsesError(w, http.StatusForbidden, "forbidden", err.Error())
				return
			}
		}

		proxy.ServeHTTP(w, req)
	}))
}

func ptoInnerPath(p string) string {
	for _, prefix := range []string{"/api/compose/pto", "/compose/pto"} {
		if strings.HasPrefix(p, prefix) {
			return strings.TrimPrefix(p, prefix)
		}
	}
	return p
}

// checkPtoProxyLicense — внешний guard защищённых путей (§7.2): namespaceID
// обязателен в enforce; RBAC чтения пространства; слот пространства; грант pto.
func checkPtoProxyLicense(ctx context.Context, req *http.Request, ptoBase string) error {
	nsID, _ := strconv.ParseUint(req.URL.Query().Get("namespaceID"), 10, 64)
	rt := license.Default()

	if nsID == 0 {
		if rt.Mode() == "enforce" {
			return &license.CodeError{Code: license.CodeNamespaceNotLicensed, Message: "namespaceID is required for protected PTO operations"}
		}
	} else {
		if _, err := composeService.DefaultNamespace.FindByID(ctx, nsID); err != nil {
			return err
		}
		if err := rt.CheckNamespaceBusiness(ctx, nsID); err != nil {
			return err
		}
	}

	if _, err := rt.CheckAgentBaseURL("pto", ptoBase); err != nil {
		return err
	}
	return rt.CheckAgentOperation("pto", ptoBase, nsID)
}
