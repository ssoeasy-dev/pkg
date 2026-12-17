package http

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"time"
)

// Имена cookie и заголовка, используемых API-слоем.
const (
	// SessionCookieName — cookie сессии (HttpOnly).
	SessionCookieName = "vh_session"
	// CSRFCookieName — cookie CSRF-токена (читаемая JS, HttpOnly=false).
	CSRFCookieName = "vh_csrf"
	// CSRFCookieHeader — заголовок, в котором клиент присылает CSRF-токен.
	CSRFCookieHeader = "X-CSRF-Token"
)

// tokenBytes — длина случайного токена (32 байта -> 43 символа base64url).
const tokenBytes = 32

// CookieOptions — общие настройки cookie. Дефолты:
//   - Path: "/";
//   - SameSite: Lax (если 0);
//   - MaxAge: 0 — session cookie (задайте секунды для постоянной cookie);
//   - HttpOnly задаётся хелпером: true для сессии, false для CSRF-токена.
type CookieOptions struct {
	Path     string
	Domain   string
	Secure   bool
	SameSite http.SameSite
	MaxAge   int // секунды; 0 — session cookie; < 0 — удалить
}

func (o CookieOptions) normalize() CookieOptions {
	if o.Path == "" {
		o.Path = "/"
	}
	if o.SameSite == 0 {
		o.SameSite = http.SameSiteLaxMode
	}
	return o
}

func newCookie(name, value string, httpOnly bool, opts CookieOptions) *http.Cookie {
	opts = opts.normalize()
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     opts.Path,
		Domain:   opts.Domain,
		Secure:   opts.Secure,
		HttpOnly: httpOnly,
		SameSite: opts.SameSite,
		MaxAge:   opts.MaxAge,
	}
}

// GenerateToken возвращает случайный токен (32 байта crypto/rand,
// base64url без padding) длиной 43 символа.
func GenerateToken() (string, error) {
	b := make([]byte, tokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("http: generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SetSessionCookie устанавливает cookie сессии vh_session.
// HttpOnly всегда true (значение сессии недоступно JS).
func SetSessionCookie(w http.ResponseWriter, value string, opts CookieOptions) {
	http.SetCookie(w, newCookie(SessionCookieName, value, true, opts))
}

// ClearSessionCookie удаляет cookie сессии: пустое значение, MaxAge<0
// (Max-Age=0) и Expires в прошлом. Path/Domain/Secure/SameSite берутся из
// opts, чтобы совпасть с исходной cookie.
func ClearSessionCookie(w http.ResponseWriter, opts CookieOptions) {
	c := newCookie(SessionCookieName, "", true, opts)
	c.MaxAge = -1
	c.Expires = time.Unix(1, 0).UTC()
	http.SetCookie(w, c)
}

// SetCSRFCookie устанавливает cookie CSRF-токена vh_csrf.
// HttpOnly всегда false — значение должен читать JS клиента для
// double-submit заголовка X-CSRF-Token.
func SetCSRFCookie(w http.ResponseWriter, value string, opts CookieOptions) {
	http.SetCookie(w, newCookie(CSRFCookieName, value, false, opts))
}

// ClearCSRFCookie удаляет cookie CSRF-токена.
func ClearCSRFCookie(w http.ResponseWriter, opts CookieOptions) {
	c := newCookie(CSRFCookieName, "", false, opts)
	c.MaxAge = -1
	c.Expires = time.Unix(1, 0).UTC()
	http.SetCookie(w, c)
}
