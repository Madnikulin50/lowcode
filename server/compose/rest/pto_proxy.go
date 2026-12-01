package rest

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"

	"github.com/madnikulin50/lowcode/server/pkg/auth"
)

// Прокси к ПТО-агенту: UI-блоки (ВОР, действия по комплекту) ходят на
// платформу со своей сессией, платформа — на агент. Так агент остаётся
// недоступным из браузера напрямую (ни CORS, ни отдельной авторизации).

var (
	ptoProxyOnce sync.Once
	ptoProxy     *httputil.ReverseProxy
	ptoProxyErr  error
)

func ptoAgentProxy() (*httputil.ReverseProxy, error) {
	ptoProxyOnce.Do(func() {
		raw := strings.TrimRight(strings.TrimSpace(os.Getenv("PTO_AGENT_URL")), "/")
		if raw == "" {
			raw = "http://127.0.0.1:8101"
		}
		target, err := url.Parse(raw)
		if err != nil {
			ptoProxyErr = err
			return
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		director := proxy.Director
		proxy.Director = func(req *http.Request) {
			director(req)
			// /compose/pto/kits/... → /kits/...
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
		}
		proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeAIResponsesError(w, http.StatusBadGateway, "pto_agent_unavailable", "ПТО-агент недоступен")
		}
		ptoProxy = proxy
	})
	return ptoProxy, ptoProxyErr
}

// MountPtoProxyRoutes — /pto/* (hand-written; protected group).
func MountPtoProxyRoutes(r chi.Router) {
	r.Handle("/pto/*", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !auth.GetIdentityFromContext(req.Context()).Valid() {
			writeAIResponsesError(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		proxy, err := ptoAgentProxy()
		if err != nil {
			writeAIResponsesError(w, http.StatusServiceUnavailable, "pto_proxy_misconfigured", err.Error())
			return
		}
		proxy.ServeHTTP(w, req)
	}))
}
