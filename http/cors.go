package http

import (
	"net/http"
	"strconv"
	"strings"

	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
)

// CORSOptions настраивает CORS-middleware.
//
// Дефолты:
//   - AllowedOrigins пуст — CORS выключен (ни один origin не разрешён):
//     безопасно по умолчанию, origin нужно перечислить явно;
//   - AllowedMethods: GET, POST, PUT, PATCH, DELETE, HEAD, OPTIONS;
//   - AllowedHeaders: Accept, Authorization, Content-Type, X-CSRF-Token, X-Request-ID, X-Trace-ID;
//   - AllowCredentials: false;
//   - MaxAge: 600 секунд (0 -> дефолт 600; < 0 — не отправлять заголовок).
//
// Поддержка "*":
//   - "*" действует только при AllowCredentials == false
//     (Access-Control-Allow-Origin: *);
//   - при AllowCredentials == true "*" игнорируется, разрешены только точные
//     значения из AllowedOrigins, и в ответ подставляется конкретный Origin
//     (произвольный Origin никогда не отражается).
type CORSOptions struct {
	AllowedOrigins   []string
	AllowedMethods   []string
	AllowedHeaders   []string
	AllowCredentials bool
	MaxAge           int
}

const defaultCORSMaxAge = 600

var (
	defaultCORSMethods = []string{
		http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodHead, http.MethodOptions,
	}
	defaultCORSHeaders = []string{
		"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "X-Request-ID", "X-Trace-ID",
	}
)

type corsConfig struct {
	origins          []string
	methods          []string
	headers          []string
	allowCredentials bool
	maxAge           int
}

// CORS реализует CORS по белому списку origin.
//
// Preflight (OPTIONS + Origin + Access-Control-Request-Method) обрабатывается
// без вызова next: разрешённый — 204 с CORS-заголовками, запрещённый origin,
// метод или заголовок — 403 через WriteError(ErrPermissionDenied).
// Обычные запросы с разрешённым Origin получают Access-Control-Allow-Origin
// (и Access-Control-Allow-Credentials при AllowCredentials=true) и Vary: Origin;
// запрещённый Origin получает ответ без CORS-заголовков (решение за браузером).
func CORS(opts CORSOptions) Middleware {
	cfg := corsConfig{
		origins:          append([]string(nil), opts.AllowedOrigins...),
		methods:          append([]string(nil), opts.AllowedMethods...),
		headers:          append([]string(nil), opts.AllowedHeaders...),
		allowCredentials: opts.AllowCredentials,
		maxAge:           opts.MaxAge,
	}
	if len(cfg.methods) == 0 {
		cfg.methods = append([]string(nil), defaultCORSMethods...)
	}
	if len(cfg.headers) == 0 {
		cfg.headers = append([]string(nil), defaultCORSHeaders...)
	}
	switch {
	case cfg.maxAge == 0:
		cfg.maxAge = defaultCORSMaxAge
	case cfg.maxAge < 0:
		cfg.maxAge = 0
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return
			}

			allowValue, allowed := cfg.resolveOrigin(origin)

			if isPreflight(r) {
				if !allowed ||
					!containsFold(cfg.methods, r.Header.Get("Access-Control-Request-Method")) ||
					!cfg.headersAllowed(r.Header.Get("Access-Control-Request-Headers")) {
					WriteError(w, r, pkgerrors.ErrPermissionDenied)
					return
				}

				h := w.Header()
				h.Add("Vary", "Origin")
				h.Set("Access-Control-Allow-Origin", allowValue)
				if cfg.allowCredentials && allowValue != "*" {
					h.Set("Access-Control-Allow-Credentials", "true")
				}
				h.Set("Access-Control-Allow-Methods", strings.Join(cfg.methods, ", "))
				h.Set("Access-Control-Allow-Headers", strings.Join(cfg.headers, ", "))
				if cfg.maxAge > 0 {
					h.Set("Access-Control-Max-Age", strconv.Itoa(cfg.maxAge))
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}

			if allowed {
				h := w.Header()
				h.Add("Vary", "Origin")
				h.Set("Access-Control-Allow-Origin", allowValue)
				if cfg.allowCredentials && allowValue != "*" {
					h.Set("Access-Control-Allow-Credentials", "true")
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// resolveOrigin возвращает значение Access-Control-Allow-Origin и признак
// разрешённого origin. "*" работает только без credentials.
func (c *corsConfig) resolveOrigin(origin string) (string, bool) {
	if !c.allowCredentials {
		for _, allowed := range c.origins {
			if allowed == "*" {
				return "*", true
			}
		}
	}
	for _, allowed := range c.origins {
		if allowed != "*" && allowed == origin {
			return origin, true
		}
	}
	return "", false
}

func (c *corsConfig) headersAllowed(requested string) bool {
	if strings.TrimSpace(requested) == "" {
		return true
	}
	for _, name := range strings.Split(requested, ",") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !containsFold(c.headers, name) {
			return false
		}
	}
	return true
}

func isPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions &&
		r.Header.Get("Origin") != "" &&
		r.Header.Get("Access-Control-Request-Method") != ""
}

func containsFold(list []string, target string) bool {
	for _, v := range list {
		if strings.EqualFold(v, target) {
			return true
		}
	}
	return false
}
