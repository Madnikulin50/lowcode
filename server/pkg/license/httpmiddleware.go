package license

// HTTP middleware пространств (contracts/rest-api.md §5.1–5.4): бизнес-отказы
// 403 до handler; на lifecycle-маршрутах перезапись api.Send 200 → реальный
// 409/403 по meta.code; бизнес-ветка — без обёртки ResponseWriter (стриминг,
// Flusher, кастомные статусы сохраняются).
//
// Классификация — по пути запроса, а не по chi RoutePattern(): middleware
// chi-уровня выполняется до полного роутинга (RoutePattern на этом этапе ещё
// неполный), а семантика "/namespace/{id}/..." полностью определяется путём.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

const captureMaxBytes = 4 << 20

// NamespaceHTTPMiddleware — проверка лицензии пространства для HTTP-роутеров
// compose и anomaly. Подключается через r.Use в приватной группе после auth.
func NamespaceHTTPMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			cls, namespaceID := classifyNamespacePath(r.Method, r.URL.Path)

			switch cls {
			case pathClassOther:
				next.ServeHTTP(w, r)

			case pathClassCollectionLifecycle:
				captureSmallJSON(w, r, next, HTTPErrNamespaceLifecycle)

			case pathClassMetadata:
				next.ServeHTTP(w, r)

			case pathClassLifecycle:
				captureSmallJSON(w, r, next, HTTPErrNamespaceLifecycle)

			case pathClassClone:
				if err := Default().CheckNamespaceBusiness(r.Context(), namespaceID); err != nil {
					WriteHTTPError(w, http.StatusForbidden, err)
					return
				}
				captureSmallJSON(w, r, next, HTTPErrNamespaceLifecycle)

			case pathClassBusiness:
				if err := Default().CheckNamespaceBusiness(r.Context(), namespaceID); err != nil {
					WriteHTTPError(w, http.StatusForbidden, err)
					return
				}
				next.ServeHTTP(w, r)
			}
		})
	}
}

type pathClass int

const (
	pathClassOther pathClass = iota
	pathClassCollectionLifecycle
	pathClassMetadata
	pathClassLifecycle
	pathClassClone
	pathClassBusiness
)

// apiRelativeNamespacePath нормализует полный путь запроса к виду
// "/namespace/..." относительно точки монтирования REST API. В проде
// middleware видит URL целиком: compose смонтирован как "/api/compose"
// (пути "/api/compose/namespace/..."), anomaly — как "/api/namespace/...",
// в dev-конфигурации без webapp API живёт в корне ("/compose/namespace/...").
// Во всех случаях искомый сегмент — последнее вхождение "/namespace" —
// глубже него в compose/anomaly API маршрутов с "namespace" нет.
func apiRelativeNamespacePath(p string) string {
	i := strings.LastIndex(p, "/namespace")
	if i < 0 {
		return p
	}
	if i+len("/namespace") == len(p) {
		return p[i:]
	}
	if p[i+len("/namespace")] == '/' {
		return p[i:]
	}
	return p
}

// classifyNamespacePath разбирает путь запроса относительно корня API
// (/namespace/...). Возвращает класс маршрута и namespaceID (0, если не
// применимо). Нечисловой сегмент id не считается пространственным маршрутом —
// такой запрос уйдёт в штатную обработку (404/валидация) без маскировки.
func classifyNamespacePath(method, p string) (pathClass, uint64) {
	p = apiRelativeNamespacePath(p)

	if p != "/namespace" && !strings.HasPrefix(p, "/namespace/") {
		return pathClassOther, 0
	}

	rest := strings.TrimPrefix(p, "/namespace")
	if rest == "" || rest == "/" {
		// POST /namespace — создание пространства (коллекционный lifecycle).
		if method == http.MethodPost {
			return pathClassCollectionLifecycle, 0
		}
		return pathClassOther, 0
	}

	seg, tail, _ := strings.Cut(rest[1:], "/")

	// Коллекционные импорт-маршруты без {namespaceID}.
	if seg == "import" {
		if method == http.MethodPost && (tail == "" || isSingleSegment(tail)) {
			return pathClassCollectionLifecycle, 0
		}
		return pathClassOther, 0
	}

	id, err := strconv.ParseUint(seg, 10, 64)
	if err != nil || id == 0 {
		return pathClassOther, 0
	}

	// Точные маршруты метаданных пространства.
	if tail == "" {
		switch method {
		case http.MethodGet, http.MethodDelete:
			return pathClassMetadata, id
		case http.MethodPost:
			return pathClassLifecycle, id
		}
		return pathClassBusiness, id
	}

	if tail == "translation" && (method == http.MethodGet || method == http.MethodPatch) {
		return pathClassMetadata, id
	}

	if tail == "clone" && method == http.MethodPost {
		return pathClassClone, id
	}

	// Восстановление версий пространства — lifecycle (квота/slug релевантны).
	if method == http.MethodPost && strings.HasPrefix(tail, "versions/") {
		return pathClassLifecycle, id
	}

	return pathClassBusiness, id
}

// isSingleSegment — ровно один сегмент пути ("{sessionID}").
func isSingleSegment(s string) bool {
	if s == "" || strings.HasPrefix(s, "/") {
		return false
	}
	return !strings.Contains(strings.TrimSuffix(s, "/"), "/")
}

// captureResponseWriter захватывает статус, заголовки и тело до 4 МиБ;
// при переполнении — прямой сброс в downstream и прозрачная передача остатка.
type captureResponseWriter struct {
	header      http.Header
	buf         bytes.Buffer
	status      int
	w           http.ResponseWriter
	overflow    bool
	wroteHeader bool
}

func (cw *captureResponseWriter) Header() http.Header {
	if cw.overflow {
		return cw.w.Header()
	}
	return cw.header
}

func (cw *captureResponseWriter) WriteHeader(status int) {
	if cw.overflow {
		if !cw.wroteHeader {
			cw.wroteHeader = true
			cw.w.WriteHeader(status)
		}
		return
	}
	if cw.wroteHeader {
		return
	}
	cw.wroteHeader = true
	cw.status = status
}

func (cw *captureResponseWriter) Write(b []byte) (int, error) {
	if cw.overflow {
		if !cw.wroteHeader {
			cw.wroteHeader = true
			cw.w.WriteHeader(cw.status)
		}
		return cw.w.Write(b)
	}
	if !cw.wroteHeader {
		cw.WriteHeader(http.StatusOK)
	}
	if cw.buf.Len()+len(b) > captureMaxBytes {
		// Переполнение: сбрасываем захваченное и переключаемся в прозрачный
		// режим; JSON-разбор и перезапись не выполняются.
		cw.overflow = true
		dst := cw.w.Header()
		for k, vv := range cw.header {
			dst.Del(k)
			for _, v := range vv {
				dst.Add(k, v)
			}
		}
		dst.Del("Content-Length")
		cw.w.WriteHeader(cw.status)
		if _, err := cw.w.Write(cw.buf.Bytes()); err != nil {
			return 0, err
		}
		cw.buf.Reset()
		return cw.w.Write(b)
	}
	return cw.buf.Write(b)
}

// Flush no-op до сброса буфера, чтобы handler с Flusher не ломался на
// lifecycle-маршрутах.
func (cw *captureResponseWriter) Flush() {}

// captureSmallJSON оборачивает handler только на lifecycle-маршрутах и
// перезаписывает лицензионные api.Send-200 ответы в реальные HTTP-статусы.
func captureSmallJSON(w http.ResponseWriter, r *http.Request, next http.Handler, ctxKind HTTPErrContext) {
	cw := &captureResponseWriter{header: http.Header{}, status: http.StatusOK, w: w}
	next.ServeHTTP(cw, r)

	if cw.overflow {
		return
	}

	body := cw.buf.Bytes()

	var parsed map[string]json.RawMessage
	if len(body) > 0 && json.Unmarshal(body, &parsed) == nil {
		if rawErr, ok := parsed["error"]; ok {
			var errObj map[string]json.RawMessage
			if json.Unmarshal(rawErr, &errObj) == nil {
				code := extractMetaCode(errObj["meta"])
				if code != "" && IsLicenseCode(code) {
					msg := extractMessage(errObj["message"])
					codeErr := &CodeError{Code: code, Message: msg}
					if rawMeta, ok := errObj["meta"]; ok {
						var metaObj map[string]json.RawMessage
						if json.Unmarshal(rawMeta, &metaObj) == nil {
							if det, ok := metaObj["details"]; ok && len(det) <= maxDetailsBytes {
								var detVal any
								if json.Unmarshal(det, &detVal) == nil {
									codeErr.Meta = map[string]any{"details": detVal}
								}
							}
						}
					}
					WriteHTTPError(w, HTTPStatusForError(codeErr, ctxKind), codeErr)
					return
				}
			}
		}
	}

	// Не лицензионная ошибка/успех — побайтово с исходным статусом.
	dst := w.Header()
	for k, vv := range cw.header {
		dst.Del(k)
		for _, v := range vv {
			dst.Add(k, v)
		}
	}
	dst.Del("Content-Length")
	w.WriteHeader(cw.status)
	_, _ = w.Write(body)
}

func extractMetaCode(meta json.RawMessage) string {
	if len(meta) == 0 {
		return ""
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(meta, &m) != nil {
		return ""
	}
	raw, ok := m["code"]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil || s == "" {
		return ""
	}
	return s
}

func extractMessage(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}
