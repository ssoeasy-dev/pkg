package http

import (
	"context"
	stderrors "errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
	"github.com/ssoeasy-dev/pkg/logger/v2"
)

// ── Recover ───────────────────────────────────────────────────────

func TestRecover_Panic(t *testing.T) {
	tl := captureLogs(t)

	h := Recover()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("boom: secret panic value")
	}))
	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "boom") || strings.Contains(raw, "secret") {
		t.Fatalf("panic value leaked into body: %s", raw)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "internal error" {
		t.Fatalf("body = %+v, want errors=[internal error]", env)
	}

	rec2, ok := tl.find("http panic recovered")
	if !ok {
		t.Fatalf("expected panic log, got %+v", tl.recordsCopy())
	}
	if rec2.fields["panic"] != "boom: secret panic value" {
		t.Errorf("logged panic = %v", rec2.fields["panic"])
	}
	stack, _ := rec2.fields["stack"].(string)
	if !strings.Contains(stack, "TestRecover_Panic") || !strings.Contains(stack, "goroutine") {
		t.Errorf("expected non-empty stack trace, got %q", stack)
	}
	if rec2.fields["path"] != "/panic" {
		t.Errorf("logged path = %v", rec2.fields["path"])
	}
}

func TestRecover_PassThrough(t *testing.T) {
	captureLogs(t)
	h := Recover()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, "ok")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != `{"data":"ok"}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
}

func TestRecover_ErrAbortHandlerRepanics(t *testing.T) {
	captureLogs(t)
	h := Recover()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	}))

	defer func() {
		got := recover()
		if got != http.ErrAbortHandler {
			t.Fatalf("recover() = %v, want http.ErrAbortHandler", got)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	t.Fatal("expected panic http.ErrAbortHandler")
}

// ── RequestID ────────────────────────────────────────────────────

func TestRequestID(t *testing.T) {
	type tc struct {
		name      string
		header    string
		wantEcho  string
		wantSame  bool
		wantValid bool
	}
	cases := []tc{
		{name: "generated", header: "", wantSame: false, wantValid: true},
		{name: "propagated", header: "req-abc-123", wantEcho: "req-abc-123", wantSame: true, wantValid: true},
		{name: "trimmed", header: "  req-trim  ", wantEcho: "req-trim", wantSame: true, wantValid: true},
		{name: "invalid_space_replaced", header: "bad id", wantSame: false, wantValid: true},
		{name: "invalid_long_replaced", header: strings.Repeat("a", 129), wantSame: false, wantValid: true},
		{name: "invalid_control_replaced", header: "bad\nid", wantSame: false, wantValid: true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var gotCtx string
			var gotLoggerCtx any
			h := RequestID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotCtx = RequestIDFromContext(r.Context())
				gotLoggerCtx = r.Context().Value(logger.RequestIDKey)
				w.WriteHeader(http.StatusNoContent)
			}))
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if c.header != "" {
				req.Header.Set(HeaderRequestID, c.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			respID := rec.Header().Get(HeaderRequestID)
			if respID == "" {
				t.Fatal("response header X-Request-ID is empty")
			}
			if gotCtx != respID {
				t.Fatalf("context request id = %q, response header = %q", gotCtx, respID)
			}
			if got, _ := gotLoggerCtx.(string); got != respID {
				t.Fatalf("logger.RequestIDKey value = %v, response header = %q", gotLoggerCtx, respID)
			}
			if c.wantSame {
				if respID != c.wantEcho {
					t.Fatalf("X-Request-ID = %q, want %q", respID, c.wantEcho)
				}
				return
			}
			if respID == c.header {
				t.Fatalf("invalid/generated request id was not replaced: %q", respID)
			}
			if _, err := uuid.Parse(respID); err != nil {
				t.Fatalf("generated X-Request-ID = %q is not a UUID: %v", respID, err)
			}
		})
	}
}

func TestRequestIDFromContext_Empty(t *testing.T) {
	if got := RequestIDFromContext(context.Background()); got != "" {
		t.Fatalf("RequestIDFromContext(background) = %q, want empty", got)
	}
	if got := RequestIDFromContext(nil); got != "" { //nolint:staticcheck // проверяем защиту от nil
		t.Fatalf("RequestIDFromContext(nil) = %q, want empty", got)
	}
}

// ── Timeout ───────────────────────────────────────────────────────

func TestTimeout_SlowHandlerReturns504(t *testing.T) {
	captureLogs(t)
	done := make(chan struct{})
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		close(done)
	})

	h := Timeout(30 * time.Millisecond)(slow)
	req := httptest.NewRequest(http.MethodGet, "/slow", nil)
	rec := httptest.NewRecorder()

	start := time.Now()
	h.ServeHTTP(rec, req)
	elapsed := time.Since(start)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("slow handler did not return after context deadline")
	}

	if elapsed > 2*time.Second {
		t.Fatalf("timeout middleware waited for handler: elapsed=%v", elapsed)
	}
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("status = %d, want 504", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "context deadline exceeded" {
		t.Fatalf("body = %+v, want errors=[context deadline exceeded]", env)
	}
}

func TestTimeout_FastHandler(t *testing.T) {
	captureLogs(t)
	h := Timeout(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("handler context has no deadline")
		}
		WriteJSON(w, http.StatusOK, "fast")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/fast", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if rec.Body.String() != `{"data":"fast"}` {
		t.Fatalf("body = %q", rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type = %q", rec.Header().Get("Content-Type"))
	}
}

func TestTimeout_HandlerStartedResponseIsNotOverwritten(t *testing.T) {
	tl := captureLogs(t)
	done := make(chan struct{})
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial"))
		<-r.Context().Done()
		close(done)
	})

	h := Timeout(30 * time.Millisecond)(slow)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/started", nil))

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return")
	}

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (handler already started response)", rec.Code)
	}
	if rec.Body.String() != "partial" {
		t.Fatalf("body = %q, want partial (no 504 overwrite)", rec.Body.String())
	}
	if _, ok := tl.find("http request timed out after response started"); !ok {
		t.Fatalf("expected 'timed out after response started' log, got %+v", tl.recordsCopy())
	}
}

func TestTimeout_Disabled(t *testing.T) {
	captureLogs(t)
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Deadline(); ok {
			t.Error("disabled Timeout should not add a deadline")
		}
		w.WriteHeader(http.StatusOK)
	})
	h := Timeout(0)(inner)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestTimeout_NegativeDurationDisabled(t *testing.T) {
	captureLogs(t)
	h := Timeout(-time.Second)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Context().Deadline(); ok {
			t.Error("negative Timeout should not add a deadline")
		}
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}

// ── BodyLimit ─────────────────────────────────────────────────────

func TestBodyLimit_ContentLengthExceeded(t *testing.T) {
	captureLogs(t)
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	})
	h := BodyLimit(5)(next)

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("0123456789"))
	if req.ContentLength != 10 {
		t.Fatalf("setup: ContentLength = %d, want 10", req.ContentLength)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if called {
		t.Fatal("next must not be called when body exceeds limit")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "request body too large" {
		t.Fatalf("body = %+v", env)
	}
}

func TestBodyLimit_StreamingExceeded(t *testing.T) {
	captureLogs(t)
	called := false
	h := BodyLimit(5)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("0123456789"))
	req.ContentLength = -1 // неизвестная длина -> срабатывает MaxBytesReader
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if called {
		t.Fatal("next must not be called when body exceeds limit")
	}
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413", rec.Code)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "request body too large" {
		t.Fatalf("body = %+v", env)
	}
}

func TestBodyLimit_WithinLimit(t *testing.T) {
	captureLogs(t)
	var gotBody string
	var gotLen int64
	h := BodyLimit(100)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		gotBody = string(b)
		gotLen = r.ContentLength
		WriteJSON(w, http.StatusOK, "ok")
	}))

	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":1}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if gotBody != `{"a":1}` {
		t.Fatalf("handler body = %q", gotBody)
	}
	if gotLen != int64(len(gotBody)) {
		t.Fatalf("handler ContentLength = %d, want %d", gotLen, len(gotBody))
	}
}

func TestBodyLimit_Disabled(t *testing.T) {
	captureLogs(t)
	h := BodyLimit(0)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if string(b) != "0123456789" {
			t.Errorf("body = %q", b)
		}
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("0123456789")))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}

type failingReader struct {
	step int
}

func (f *failingReader) Read(p []byte) (int, error) {
	if f.step == 0 {
		f.step++
		return copy(p, "abc"), nil
	}
	return 0, stderrors.New("simulated read failure")
}

func TestBodyLimit_ReadError(t *testing.T) {
	tl := captureLogs(t)
	called := false
	h := BodyLimit(100)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	req := httptest.NewRequest(http.MethodPost, "/", &failingReader{})
	req.ContentLength = -1
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if called {
		t.Fatal("next must not be called on read error")
	}
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "failed to read request body" {
		t.Fatalf("body = %+v", env)
	}
	if _, ok := tl.find("http request body read failed"); !ok {
		t.Fatalf("expected body read failure log, got %+v", tl.recordsCopy())
	}
}

// ── CORS ─────────────────────────────────────────────────────────

func TestCORS_PreflightAllowed(t *testing.T) {
	tl := captureLogs(t)
	_ = tl
	nextCalled := false
	h := CORS(CORSOptions{
		AllowedOrigins: []string{"https://admin.example"},
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
	}))

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/orders", nil)
	req.Header.Set("Origin", "https://admin.example")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "Content-Type, X-CSRF-Token")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if nextCalled {
		t.Fatal("preflight must not call next")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://admin.example" {
		t.Fatalf("ACAO = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("ACAC = %q, want empty", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") {
		t.Fatalf("ACAM = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(got, "X-CSRF-Token") {
		t.Fatalf("ACAH = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "600" {
		t.Fatalf("Max-Age = %q, want 600", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Origin") {
		t.Fatalf("Vary = %q, want Origin", got)
	}
}

func TestCORS_PreflightDisallowedOrigin(t *testing.T) {
	captureLogs(t)
	nextCalled := false
	h := CORS(CORSOptions{AllowedOrigins: []string{"https://admin.example"}})(
		http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { nextCalled = true }))

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/orders", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if nextCalled {
		t.Fatal("preflight must not call next")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("ACAO = %q, want empty for disallowed origin", got)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "permission denied" {
		t.Fatalf("body = %+v, want errors=[permission denied]", env)
	}
}

func TestCORS_PreflightDisallowedMethodAndHeader(t *testing.T) {
	captureLogs(t)
	nextCalled := false
	h := CORS(CORSOptions{
		AllowedOrigins: []string{"https://admin.example"},
		AllowedMethods: []string{"GET", "POST"},
		AllowedHeaders: []string{"Content-Type"},
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { nextCalled = true }))

	tests := []struct {
		name   string
		method string
		header string
	}{
		{"method", "DELETE", ""},
		{"header", "POST", "X-Evil-Header"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodOptions, "/api/v1/orders", nil)
			req.Header.Set("Origin", "https://admin.example")
			req.Header.Set("Access-Control-Request-Method", tt.method)
			if tt.header != "" {
				req.Header.Set("Access-Control-Request-Headers", tt.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if nextCalled {
				t.Fatal("preflight must not call next")
			}
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
	}
}

func TestCORS_SimpleRequest(t *testing.T) {
	captureLogs(t)
	called := 0
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called++
		WriteJSON(w, http.StatusOK, "ok")
	})
	h := CORS(CORSOptions{AllowedOrigins: []string{"https://admin.example"}})(next)

	// разрешённый origin
	req := httptest.NewRequest(http.MethodGet, "/api/v1/orders", nil)
	req.Header.Set("Origin", "https://admin.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if called != 1 {
		t.Fatalf("next called %d times, want 1", called)
	}
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://admin.example" {
		t.Fatalf("ACAO = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("ACAC = %q, want empty", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Origin") {
		t.Fatalf("Vary = %q, want Origin", got)
	}

	// запрещённый origin: next вызывается, CORS-заголовков нет
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/orders", nil)
	req2.Header.Set("Origin", "https://evil.example")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if called != 2 {
		t.Fatalf("next called %d times, want 2", called)
	}
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("ACAO = %q, want empty for disallowed origin", got)
	}

	// без Origin: next вызывается, CORS-заголовков нет
	req3 := httptest.NewRequest(http.MethodGet, "/api/v1/orders", nil)
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if called != 3 {
		t.Fatalf("next called %d times, want 3", called)
	}
	if got := rec3.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("ACAO = %q, want empty without Origin", got)
	}
}

func TestCORS_WildcardRequiresNoCredentials(t *testing.T) {
	captureLogs(t)
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusOK)
	})

	// "*" без credentials -> ACAO: *
	h := CORS(CORSOptions{AllowedOrigins: []string{"*"}})(next)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Origin", "https://any.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("ACAO = %q, want *", got)
	}
	if !nextCalled {
		t.Fatal("next not called for wildcard origin")
	}

	// "*" с credentials -> не разрешён (произвольный origin не отражается)
	nextCalled = false
	hCred := CORS(CORSOptions{AllowedOrigins: []string{"*"}, AllowCredentials: true})(next)
	req2 := httptest.NewRequest(http.MethodOptions, "/", nil)
	req2.Header.Set("Origin", "https://any.example")
	req2.Header.Set("Access-Control-Request-Method", "POST")
	rec2 := httptest.NewRecorder()
	hCred.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("preflight status = %d, want 403 with wildcard+credentials", rec2.Code)
	}
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("ACAO = %q, want empty", got)
	}
	if nextCalled {
		t.Fatal("next must not be called")
	}

	// обычный запрос с "*" + credentials: без CORS-заголовков, next вызван
	req3 := httptest.NewRequest(http.MethodGet, "/", nil)
	req3.Header.Set("Origin", "https://any.example")
	rec3 := httptest.NewRecorder()
	hCred.ServeHTTP(rec3, req3)
	if got := rec3.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("ACAO = %q, want empty when wildcard+credentials", got)
	}
	if !nextCalled {
		t.Fatal("next should still be called for non-preflight")
	}
}

func TestCORS_CredentialsExactOrigin(t *testing.T) {
	captureLogs(t)
	h := CORS(CORSOptions{
		AllowedOrigins:   []string{"https://admin.example"},
		AllowCredentials: true,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))

	req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	req.Header.Set("Origin", "https://admin.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "https://admin.example" {
		t.Fatalf("ACAO = %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("ACAC = %q, want true", got)
	}
	if got := rec.Header().Get("Vary"); !strings.Contains(got, "Origin") {
		t.Fatalf("Vary = %q", got)
	}
}

func TestCORS_DefaultHeadersIncludeTraceID(t *testing.T) {
	captureLogs(t)
	nextCalled := false
	h := CORS(CORSOptions{
		AllowedOrigins: []string{"https://admin.example"},
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { nextCalled = true }))

	req := httptest.NewRequest(http.MethodOptions, "/api/v1/orders", nil)
	req.Header.Set("Origin", "https://admin.example")
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "Content-Type, X-CSRF-Token, X-Request-ID, X-Trace-ID")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if nextCalled {
		t.Fatal("preflight must not call next")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	acah := rec.Header().Get("Access-Control-Allow-Headers")
	for _, want := range []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token", "X-Request-ID", "X-Trace-ID"} {
		if !strings.Contains(acah, want) {
			t.Fatalf("Access-Control-Allow-Headers = %q, want %q", acah, want)
		}
	}
}

func TestCORS_DefaultsAndOptions(t *testing.T) {
	captureLogs(t)

	// MaxAge < 0 отключает заголовок; кастомные методы/заголовки.
	h := CORS(CORSOptions{
		AllowedOrigins: []string{"https://admin.example"},
		AllowedMethods: []string{"GET"},
		AllowedHeaders: []string{"X-Custom"},
		MaxAge:         -1,
	})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))

	req := httptest.NewRequest(http.MethodOptions, "/", nil)
	req.Header.Set("Origin", "https://admin.example")
	req.Header.Set("Access-Control-Request-Method", "GET")
	req.Header.Set("Access-Control-Request-Headers", "X-Custom")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}
	if got := rec.Header().Get("Access-Control-Max-Age"); got != "" {
		t.Fatalf("Max-Age = %q, want empty", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Methods"); got != "GET" {
		t.Fatalf("ACAM = %q, want GET", got)
	}

	// пустой AllowedOrigins -> CORS выключен
	deny := CORS(CORSOptions{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.Header.Set("Origin", "https://admin.example")
	rec2 := httptest.NewRecorder()
	deny.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || rec2.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("empty origins: status=%d ACAO=%q", rec2.Code, rec2.Header().Get("Access-Control-Allow-Origin"))
	}
}

// ── Chain ────────────────────────────────────────────────────────

func TestChain_Order(t *testing.T) {
	captureLogs(t)
	var order []string
	mw := func(name string) Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name+":before")
				next.ServeHTTP(w, r)
				order = append(order, name+":after")
			})
		}
	}
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order = append(order, "handler")
	}), mw("A"), mw("B"))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))

	want := []string{"A:before", "B:before", "handler", "B:after", "A:after"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", order, want)
	}
}

func TestChain_NilMiddlewareSkipped(t *testing.T) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}), nil, RequestID(), nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("status = %d, want 418", rec.Code)
	}
}

func TestStatusFromErrorMiddlewareEnvelope(t *testing.T) {
	// Проверка, что WriteError и middleware используют один конверт.
	captureLogs(t)
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteError(w, r, pkgerrors.New(pkgerrors.ErrNotFound, "order not found"))
	}), Recover(), RequestID())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/orders/1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	if rec.Header().Get(HeaderRequestID) == "" {
		t.Fatal("expected X-Request-ID response header")
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "order not found" {
		t.Fatalf("body = %+v", env)
	}
}

func TestWithRequestID_SetsLoggerKey(t *testing.T) {
	ctx := WithRequestID(context.Background(), "req-logger-1")
	if got := ctx.Value(logger.RequestIDKey); got != "req-logger-1" {
		t.Fatalf("ctx[logger.RequestIDKey] = %v, want req-logger-1", got)
	}
	if got := RequestIDFromContext(ctx); got != "req-logger-1" {
		t.Fatalf("RequestIDFromContext = %q, want req-logger-1", got)
	}
	// nil-контекст не паникует.
	nilCtx := WithRequestID(nil, "req-logger-2") //nolint:staticcheck // проверяем защиту от nil
	if got := RequestIDFromContext(nilCtx); got != "req-logger-2" {
		t.Fatalf("RequestIDFromContext = %q, want req-logger-2", got)
	}
}
