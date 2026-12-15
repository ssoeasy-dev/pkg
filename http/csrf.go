package http

import (
	"crypto/subtle"
	"errors"
	"net/http"

	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
)

// CSRFOptions настраивает CSRF-middleware (double-submit cookie).
//
// Дефолты:
//   - CookieName: "vh_csrf" (CSRFCookieName);
//   - HeaderName: "X-CSRF-Token" (CSRFCookieHeader);
//   - Path: "/";
//   - SameSite: Lax;
//   - MaxAge: 0 (session cookie).
type CSRFOptions struct {
	CookieName string
	HeaderName string
	Path       string
	Domain     string
	Secure     bool
	SameSite   http.SameSite
	MaxAge     int
	// SkipPaths — точные пути запросов, для которых проверка не выполняется
	// (например, "/api/v1/webhooks/yookassa").
	SkipPaths []string
	// Skip — произвольный предикат исключения (например, вебхуки или
	// служебные пути). Проверяется раньше SkipPaths и метода.
	Skip func(*http.Request) bool
}

// CSRF реализует double-submit cookie защиту:
//
//   - безопасные методы (GET, HEAD, OPTIONS, TRACE) пропускаются; если при
//     этом cookie CSRF отсутствует, middleware генерирует токен и ставит
//     cookie (HttpOnly=false, Secure/Path/SameSite из опций);
//   - небезопасные методы (POST, PUT, PATCH, DELETE и любые другие)
//     требуют совпадения заголовка HeaderName (по умолчанию X-CSRF-Token)
//     с cookie CSRFCookieName; сравнение constant-time (crypto/subtle);
//   - при отсутствии cookie/заголовка или несовпадении — 403 через
//     WriteError(errors.ErrPermissionDenied);
//   - SkipPaths (точное совпадение r.URL.Path) и Skip предикат обходят
//     проверку полностью.
func CSRF(opts CSRFOptions) Middleware {
	if opts.CookieName == "" {
		opts.CookieName = CSRFCookieName
	}
	if opts.HeaderName == "" {
		opts.HeaderName = CSRFCookieHeader
	}
	if opts.Path == "" {
		opts.Path = "/"
	}
	if opts.SameSite == 0 {
		opts.SameSite = http.SameSiteLaxMode
	}

	skipPaths := make(map[string]struct{}, len(opts.SkipPaths))
	for _, p := range opts.SkipPaths {
		skipPaths[p] = struct{}{}
	}
	cookieOpts := CookieOptions{
		Path:     opts.Path,
		Domain:   opts.Domain,
		Secure:   opts.Secure,
		SameSite: opts.SameSite,
		MaxAge:   opts.MaxAge,
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if opts.Skip != nil && opts.Skip(r) {
				next.ServeHTTP(w, r)
				return
			}
			if r.URL != nil {
				if _, ok := skipPaths[r.URL.Path]; ok {
					next.ServeHTTP(w, r)
					return
				}
			}

			if isSafeMethod(r.Method) {
				if _, err := r.Cookie(opts.CookieName); errors.Is(err, http.ErrNoCookie) {
					token, genErr := GenerateToken()
					if genErr != nil {
						logError(r.Context(), "http csrf token generation failed", map[string]any{
							"error": genErr.Error(),
						})
						WriteError(w, r, pkgerrors.NewCause(pkgerrors.ErrInternal, genErr, "failed to generate csrf token"))
						return
					}
					SetCSRFCookieWithName(w, opts.CookieName, token, cookieOpts)
				}
				next.ServeHTTP(w, r)
				return
			}

			cookie, err := r.Cookie(opts.CookieName)
			if err != nil || cookie.Value == "" {
				WriteError(w, r, pkgerrors.ErrPermissionDenied)
				return
			}
			headerValue := r.Header.Get(opts.HeaderName)
			if headerValue == "" ||
				subtle.ConstantTimeCompare([]byte(headerValue), []byte(cookie.Value)) != 1 {
				WriteError(w, r, pkgerrors.ErrPermissionDenied)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// isSafeMethod сообщает, является ли метод HTTP-безопасным (не меняет
// состояние) и не требующим CSRF-токена.
func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

// SetCSRFCookieWithName — установка CSRF-cookie с произвольным именем
// (нужна CSRF-middleware при CSRFOptions.CookieName != "vh_csrf").
// HttpOnly всегда false.
func SetCSRFCookieWithName(w http.ResponseWriter, name, value string, opts CookieOptions) {
	http.SetCookie(w, newCookie(name, value, false, opts))
}
