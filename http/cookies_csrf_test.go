package http

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// ── Cookie helpers ────────────────────────────────────────────────

func TestCookieConstants(t *testing.T) {
	if SessionCookieName != "vh_session" {
		t.Fatalf("SessionCookieName = %q", SessionCookieName)
	}
	if CSRFCookieName != "vh_csrf" {
		t.Fatalf("CSRFCookieName = %q", CSRFCookieName)
	}
	if CSRFCookieHeader != "X-CSRF-Token" {
		t.Fatalf("CSRFCookieHeader = %q", CSRFCookieHeader)
	}
}

func findCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("cookie %q not found in %v", name, rec.Result().Cookies())
	return nil
}

func TestSetSessionCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	SetSessionCookie(rec, "sess-value", CookieOptions{
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   3600,
		Domain:   "example.com",
	})
	c := findCookie(t, rec, SessionCookieName)
	if c.Value != "sess-value" {
		t.Errorf("Value = %q", c.Value)
	}
	if !c.HttpOnly {
		t.Error("session cookie must be HttpOnly")
	}
	if c.Path != "/" {
		t.Errorf("Path = %q, want /", c.Path)
	}
	if !c.Secure {
		t.Error("Secure = false, want true")
	}
	if c.SameSite != http.SameSiteStrictMode {
		t.Errorf("SameSite = %v, want Strict", c.SameSite)
	}
	if c.MaxAge != 3600 {
		t.Errorf("MaxAge = %d, want 3600", c.MaxAge)
	}
	if c.Domain != "example.com" {
		t.Errorf("Domain = %q", c.Domain)
	}
}

func TestSetSessionCookie_Defaults(t *testing.T) {
	rec := httptest.NewRecorder()
	SetSessionCookie(rec, "v", CookieOptions{})
	c := findCookie(t, rec, SessionCookieName)
	if c.Path != "/" {
		t.Errorf("default Path = %q, want /", c.Path)
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("default SameSite = %v, want Lax", c.SameSite)
	}
	if !c.HttpOnly {
		t.Error("session cookie must be HttpOnly by default")
	}
	if c.MaxAge != 0 {
		t.Errorf("default MaxAge = %d, want 0 (session cookie)", c.MaxAge)
	}
}

func TestClearSessionCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	ClearSessionCookie(rec, CookieOptions{Path: "/admin", Secure: true})
	c := findCookie(t, rec, SessionCookieName)
	if c.Value != "" {
		t.Errorf("Value = %q, want empty", c.Value)
	}
	if c.MaxAge >= 0 {
		t.Errorf("MaxAge = %d, want < 0", c.MaxAge)
	}
	if !c.Expires.Before(time.Now()) {
		t.Errorf("Expires = %v, want in the past", c.Expires)
	}
	if c.Path != "/admin" {
		t.Errorf("Path = %q, want /admin", c.Path)
	}
	if !c.HttpOnly {
		t.Error("cleared session cookie must be HttpOnly")
	}
	if !c.Secure {
		t.Error("cleared session cookie must keep Secure")
	}
}

func TestSetCSRFCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	SetCSRFCookie(rec, "csrf-value", CookieOptions{Secure: true, MaxAge: 7200})
	c := findCookie(t, rec, CSRFCookieName)
	if c.Value != "csrf-value" {
		t.Errorf("Value = %q", c.Value)
	}
	if c.HttpOnly {
		t.Error("CSRF cookie must be readable by JS (HttpOnly=false)")
	}
	if c.Path != "/" {
		t.Errorf("Path = %q, want /", c.Path)
	}
	if !c.Secure {
		t.Error("Secure = false, want true")
	}
	if c.MaxAge != 7200 {
		t.Errorf("MaxAge = %d, want 7200", c.MaxAge)
	}
}

func TestClearCSRFCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	ClearCSRFCookie(rec, CookieOptions{})
	c := findCookie(t, rec, CSRFCookieName)
	if c.Value != "" {
		t.Errorf("Value = %q, want empty", c.Value)
	}
	if c.MaxAge >= 0 {
		t.Errorf("MaxAge = %d, want < 0", c.MaxAge)
	}
	if c.HttpOnly {
		t.Error("CSRF cookie must be HttpOnly=false")
	}
}

func TestGenerateToken(t *testing.T) {
	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		tok, err := GenerateToken()
		if err != nil {
			t.Fatalf("GenerateToken: %v", err)
		}
		if len(tok) != 43 {
			t.Fatalf("token length = %d, want 43", len(tok))
		}
		if strings.ContainsAny(tok, "+/=") {
			t.Fatalf("token %q is not base64url without padding", tok)
		}
		if _, dup := seen[tok]; dup {
			t.Fatalf("duplicate token generated: %q", tok)
		}
		seen[tok] = struct{}{}
	}
}

// ── CSRF ──────────────────────────────────────────────────────────

func TestCSRF_SafeMethodsPassWithoutToken(t *testing.T) {
	captureLogs(t)
	for _, m := range []string{http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace} {
		t.Run(m, func(t *testing.T) {
			called := false
			h := CSRF(CSRFOptions{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				WriteJSON(w, http.StatusOK, "ok")
			}))
			req := httptest.NewRequest(m, "/api/v1/orders", nil)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if !called {
				t.Fatal("safe method must reach next without token")
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200", rec.Code)
			}
			// без cookie CSRF middleware выдаёт новый токен
			c := findCookie(t, rec, CSRFCookieName)
			if c.Value == "" {
				t.Fatal("CSRF cookie not set on safe request")
			}
			if c.HttpOnly {
				t.Error("CSRF cookie must be HttpOnly=false")
			}
		})
	}
}

func TestCSRF_SafeMethodKeepsExistingCookie(t *testing.T) {
	captureLogs(t)
	var gotCookie string
	h := CSRF(CSRFOptions{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(CSRFCookieName); err == nil {
			gotCookie = c.Value
		}
		WriteJSON(w, http.StatusOK, "ok")
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: "existing-token"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if gotCookie != "existing-token" {
		t.Fatalf("handler saw cookie %q, want existing-token", gotCookie)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == CSRFCookieName {
			t.Fatalf("existing CSRF cookie must not be re-set, got %q", c.Value)
		}
	}
}

func TestCSRF_UnsafeMethods(t *testing.T) {
	captureLogs(t)
	const token = "csrf-token-abc123"

	tests := []struct {
		name       string
		method     string
		cookies    []*http.Cookie
		headers    map[string]string
		wantStatus int
		wantCalled bool
	}{
		{name: "post_no_cookie_no_header", method: http.MethodPost, wantStatus: http.StatusForbidden},
		{name: "post_cookie_no_header", method: http.MethodPost,
			cookies: []*http.Cookie{{Name: CSRFCookieName, Value: token}}, wantStatus: http.StatusForbidden},
		{name: "post_header_no_cookie", method: http.MethodPost,
			headers: map[string]string{CSRFCookieHeader: token}, wantStatus: http.StatusForbidden},
		{name: "post_wrong_header", method: http.MethodPost,
			cookies: []*http.Cookie{{Name: CSRFCookieName, Value: token}},
			headers: map[string]string{CSRFCookieHeader: "wrong-token"}, wantStatus: http.StatusForbidden},
		{name: "post_wrong_cookie", method: http.MethodPost,
			cookies: []*http.Cookie{{Name: CSRFCookieName, Value: "other"}},
			headers: map[string]string{CSRFCookieHeader: token}, wantStatus: http.StatusForbidden},
		{name: "post_empty_cookie", method: http.MethodPost,
			cookies: []*http.Cookie{{Name: CSRFCookieName, Value: ""}},
			headers: map[string]string{CSRFCookieHeader: ""}, wantStatus: http.StatusForbidden},
		{name: "post_match", method: http.MethodPost,
			cookies: []*http.Cookie{{Name: CSRFCookieName, Value: token}},
			headers: map[string]string{CSRFCookieHeader: token}, wantStatus: http.StatusOK, wantCalled: true},
		{name: "put_match", method: http.MethodPut,
			cookies: []*http.Cookie{{Name: CSRFCookieName, Value: token}},
			headers: map[string]string{CSRFCookieHeader: token}, wantStatus: http.StatusOK, wantCalled: true},
		{name: "patch_match", method: http.MethodPatch,
			cookies: []*http.Cookie{{Name: CSRFCookieName, Value: token}},
			headers: map[string]string{CSRFCookieHeader: token}, wantStatus: http.StatusOK, wantCalled: true},
		{name: "delete_match", method: http.MethodDelete,
			cookies: []*http.Cookie{{Name: CSRFCookieName, Value: token}},
			headers: map[string]string{CSRFCookieHeader: token}, wantStatus: http.StatusOK, wantCalled: true},
		{name: "delete_missing", method: http.MethodDelete, wantStatus: http.StatusForbidden},
		{name: "put_missing", method: http.MethodPut, wantStatus: http.StatusForbidden},
		{name: "patch_missing", method: http.MethodPatch, wantStatus: http.StatusForbidden},
		{name: "custom_method_is_unsafe", method: "PROPFIND", wantStatus: http.StatusForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			h := CSRF(CSRFOptions{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				WriteJSON(w, http.StatusOK, "ok")
			}))
			req := httptest.NewRequest(tt.method, "/api/v1/orders", nil)
			for _, c := range tt.cookies {
				req.AddCookie(c)
			}
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if called != tt.wantCalled {
				t.Fatalf("next called = %v, want %v", called, tt.wantCalled)
			}
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if tt.wantStatus == http.StatusForbidden {
				if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
					t.Fatalf("Content-Type = %q, want application/json", ct)
				}
				var env ErrorResponse
				decodeJSONBody(t, rec.Body.Bytes(), &env)
				if len(env.Errors) != 1 || env.Errors[0] != "permission denied" {
					t.Fatalf("body = %+v, want errors=[permission denied]", env)
				}
			}
		})
	}
}

func TestCSRF_SkipPaths(t *testing.T) {
	captureLogs(t)
	h := CSRF(CSRFOptions{
		SkipPaths: []string{"/api/v1/webhooks/yookassa"},
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, "ok")
	}))

	// вебхук без токена проходит
	req := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/yookassa", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("skip path status = %d, want 200", rec.Code)
	}

	// другой путь без токена -> 403
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/other", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("non-skip path status = %d, want 403", rec2.Code)
	}

	// skip path с query string матчится по Path
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/webhooks/yookassa?token=x", nil)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("skip path with query status = %d, want 200", rec3.Code)
	}
}

func TestCSRF_SkipPredicate(t *testing.T) {
	captureLogs(t)
	h := CSRF(CSRFOptions{
		Skip: func(r *http.Request) bool {
			return r.Header.Get("X-Internal-Skip") == "1"
		},
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, "ok")
	}))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/orders", nil)
	req.Header.Set("X-Internal-Skip", "1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("predicate skip status = %d, want 200", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/orders", nil)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("no skip status = %d, want 403", rec2.Code)
	}
}

func TestCSRF_CustomNamesAndSecure(t *testing.T) {
	captureLogs(t)
	h := CSRF(CSRFOptions{
		CookieName: "my_csrf",
		HeaderName: "X-My-CSRF",
		Secure:     true,
		Path:       "/admin",
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, "ok")
	}))

	// safe GET выдаёт cookie с кастомным именем и атрибутами
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin", nil))
	c := findCookie(t, rec, "my_csrf")
	if c.HttpOnly {
		t.Error("custom CSRF cookie must be HttpOnly=false")
	}
	if !c.Secure {
		t.Error("custom CSRF cookie must be Secure")
	}
	if c.Path != "/admin" {
		t.Errorf("Path = %q, want /admin", c.Path)
	}

	// дефолтное имя X-CSRF-Token не подходит
	req := httptest.NewRequest(http.MethodPost, "/admin", nil)
	req.AddCookie(&http.Cookie{Name: "my_csrf", Value: c.Value})
	req.Header.Set(CSRFCookieHeader, c.Value)
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("default header status = %d, want 403 with custom HeaderName", rec2.Code)
	}

	// кастомный заголовок подходит
	req3 := httptest.NewRequest(http.MethodPost, "/admin", nil)
	req3.AddCookie(&http.Cookie{Name: "my_csrf", Value: c.Value})
	req3.Header.Set("X-My-CSRF", c.Value)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("custom header status = %d, want 200", rec3.Code)
	}
}

func TestCSRF_ConstantTimeCompareLengthMismatch(t *testing.T) {
	captureLogs(t)
	h := CSRF(CSRFOptions{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, "ok")
	}))
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: "short"})
	req.Header.Set(CSRFCookieHeader, "much-longer-token-value")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
}

func TestCSRF_NonNilRequestWithoutURL(t *testing.T) {
	captureLogs(t)
	h := CSRF(CSRFOptions{SkipPaths: []string{"/x"}})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, "ok")
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.URL = nil
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}
