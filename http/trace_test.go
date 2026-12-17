package http

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/ssoeasy-dev/pkg/logger/v2"
)

// ── TraceID ──────────────────────────────────────────────────────

func TestTraceID(t *testing.T) {
	type tc struct {
		name     string
		header   string
		wantEcho string
		wantSame bool
	}
	cases := []tc{
		{name: "generated", header: "", wantSame: false},
		{name: "propagated", header: "trace-abc-123", wantEcho: "trace-abc-123", wantSame: true},
		{name: "trimmed", header: "  trace-trim  ", wantEcho: "trace-trim", wantSame: true},
		{name: "invalid_space_replaced", header: "bad trace", wantSame: false},
		{name: "invalid_long_replaced", header: strings.Repeat("a", 129), wantSame: false},
		{name: "invalid_control_replaced", header: "bad\ntrace", wantSame: false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var gotCtx string
			var gotLoggerCtx any
			h := TraceID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotCtx = TraceIDFromContext(r.Context())
				gotLoggerCtx = r.Context().Value(logger.TraceIDKey)
				w.WriteHeader(http.StatusNoContent)
			}))
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if c.header != "" {
				req.Header.Set(HeaderTraceID, c.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			respID := rec.Header().Get(HeaderTraceID)
			if respID == "" {
				t.Fatal("response header X-Trace-ID is empty")
			}
			if gotCtx != respID {
				t.Fatalf("context trace id = %q, response header = %q", gotCtx, respID)
			}
			if got, _ := gotLoggerCtx.(string); got != respID {
				t.Fatalf("logger.TraceIDKey value = %v, response header = %q", gotLoggerCtx, respID)
			}
			if c.wantSame {
				if respID != c.wantEcho {
					t.Fatalf("X-Trace-ID = %q, want %q", respID, c.wantEcho)
				}
				return
			}
			if respID == c.header {
				t.Fatalf("invalid/generated trace id was not replaced: %q", respID)
			}
			if _, err := uuid.Parse(respID); err != nil {
				t.Fatalf("generated X-Trace-ID = %q is not a UUID: %v", respID, err)
			}
		})
	}
}

func TestTraceIDFromContext_Empty(t *testing.T) {
	if got := TraceIDFromContext(context.Background()); got != "" {
		t.Fatalf("TraceIDFromContext(background) = %q, want empty", got)
	}
	if got := TraceIDFromContext(nil); got != "" { //nolint:staticcheck // проверяем защиту от nil
		t.Fatalf("TraceIDFromContext(nil) = %q, want empty", got)
	}
}

func TestWithTraceID_SetsLoggerKey(t *testing.T) {
	ctx := WithTraceID(context.Background(), "trace-logger-1")
	if got := ctx.Value(logger.TraceIDKey); got != "trace-logger-1" {
		t.Fatalf("ctx[logger.TraceIDKey] = %v, want trace-logger-1", got)
	}
	if got := TraceIDFromContext(ctx); got != "trace-logger-1" {
		t.Fatalf("TraceIDFromContext = %q, want trace-logger-1", got)
	}
	// nil-контекст не паникует.
	nilCtx := WithTraceID(nil, "trace-logger-2") //nolint:staticcheck // проверяем защиту от nil
	if got := TraceIDFromContext(nilCtx); got != "trace-logger-2" {
		t.Fatalf("TraceIDFromContext = %q, want trace-logger-2", got)
	}
}

// TestTraceID_SharedAcrossRequests проверяет, что два запроса с одним входящим
// X-Trace-ID получают одинаковый trace-id, но разные request-id.
func TestTraceID_SharedAcrossRequests(t *testing.T) {
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := TraceIDFromContext(r.Context()); got != "trace-shared-1" {
			t.Errorf("handler trace id = %q, want trace-shared-1", got)
		}
		if got := RequestIDFromContext(r.Context()); got == "" {
			t.Error("handler request id is empty")
		}
		w.WriteHeader(http.StatusNoContent)
	}), TraceID(), RequestID())

	do := func() (traceID, requestID string) {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(HeaderTraceID, "trace-shared-1")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Header().Get(HeaderTraceID), rec.Header().Get(HeaderRequestID)
	}

	trace1, req1 := do()
	trace2, req2 := do()

	if trace1 != "trace-shared-1" || trace2 != "trace-shared-1" {
		t.Fatalf("trace ids = %q, %q, want trace-shared-1", trace1, trace2)
	}
	if req1 == "" || req2 == "" {
		t.Fatalf("request ids = %q, %q, want non-empty", req1, req2)
	}
	if req1 == req2 {
		t.Fatalf("request id must be per-request, got same %q for both", req1)
	}
	if _, err := uuid.Parse(req1); err != nil {
		t.Fatalf("request id %q is not a UUID: %v", req1, err)
	}
	if _, err := uuid.Parse(req2); err != nil {
		t.Fatalf("request id %q is not a UUID: %v", req2, err)
	}
}

// TestTraceID_ReusesContextValue проверяет повторный вызов TraceID и
// заранее установленный в контексте trace-id: без входящего заголовка
// существующее значение сохраняется, а не генерируется новое.
func TestTraceID_ReusesContextValue(t *testing.T) {
	t.Run("nested middleware", func(t *testing.T) {
		var outerID, innerID string
		inner := TraceID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			innerID = TraceIDFromContext(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))
		outer := TraceID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			outerID = TraceIDFromContext(r.Context())
			rec := httptest.NewRecorder()
			inner.ServeHTTP(rec, r)
			if got := rec.Header().Get(HeaderTraceID); got != outerID {
				t.Errorf("inner X-Trace-ID = %q, want %q", got, outerID)
			}
			w.Header().Set(HeaderTraceID, TraceIDFromContext(r.Context()))
			w.WriteHeader(http.StatusNoContent)
		}))

		rec := httptest.NewRecorder()
		outer.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		if outerID == "" {
			t.Fatal("outer trace id is empty")
		}
		if innerID != outerID {
			t.Fatalf("inner trace id = %q, want outer %q", innerID, outerID)
		}
		if got := rec.Header().Get(HeaderTraceID); got != outerID {
			t.Fatalf("response X-Trace-ID = %q, want %q", got, outerID)
		}
	})

	t.Run("preloaded context", func(t *testing.T) {
		var gotCtx string
		h := TraceID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotCtx = TraceIDFromContext(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req = req.WithContext(WithTraceID(req.Context(), "trace-from-ctx"))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if gotCtx != "trace-from-ctx" {
			t.Fatalf("handler trace id = %q, want trace-from-ctx", gotCtx)
		}
		if got := rec.Header().Get(HeaderTraceID); got != "trace-from-ctx" {
			t.Fatalf("response X-Trace-ID = %q, want trace-from-ctx", got)
		}
	})

	t.Run("valid incoming header wins over context", func(t *testing.T) {
		var gotCtx string
		h := TraceID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotCtx = TraceIDFromContext(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req = req.WithContext(WithTraceID(req.Context(), "trace-from-ctx"))
		req.Header.Set(HeaderTraceID, "trace-from-header")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if gotCtx != "trace-from-header" {
			t.Fatalf("handler trace id = %q, want trace-from-header", gotCtx)
		}
		if got := rec.Header().Get(HeaderTraceID); got != "trace-from-header" {
			t.Fatalf("response X-Trace-ID = %q, want trace-from-header", got)
		}
	})

	t.Run("invalid incoming header generates new UUID", func(t *testing.T) {
		var gotCtx string
		h := TraceID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotCtx = TraceIDFromContext(r.Context())
			w.WriteHeader(http.StatusNoContent)
		}))
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req = req.WithContext(WithTraceID(req.Context(), "trace-from-ctx"))
		req.Header.Set(HeaderTraceID, "bad trace id")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		respID := rec.Header().Get(HeaderTraceID)
		if respID == "trace-from-ctx" || respID == "bad trace id" {
			t.Fatalf("invalid header must be replaced with a new UUID, got %q", respID)
		}
		if gotCtx != respID {
			t.Fatalf("context trace id = %q, response header = %q", gotCtx, respID)
		}
		if _, err := uuid.Parse(respID); err != nil {
			t.Fatalf("generated X-Trace-ID = %q is not a UUID: %v", respID, err)
		}
	})
}

// TestTraceID_EmptyContext проверяет безопасность middleware при пустом
// запросе (без контекста, заголовков и URL).
func TestTraceID_EmptyContext(t *testing.T) {
	var gotCtx string
	h := TraceID()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCtx = TraceIDFromContext(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, &http.Request{})

	respID := rec.Header().Get(HeaderTraceID)
	if respID == "" || gotCtx != respID {
		t.Fatalf("context trace id = %q, response header = %q", gotCtx, respID)
	}
	if _, err := uuid.Parse(respID); err != nil {
		t.Fatalf("generated X-Trace-ID = %q is not a UUID: %v", respID, err)
	}
}
