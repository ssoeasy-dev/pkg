package http

import (
	"context"
	"encoding/json"
	stderrors "errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
	"github.com/ssoeasy-dev/pkg/logger/v2"
)

// ── Тестовый логгер ───────────────────────────────────────────────

type logRecord struct {
	msg    string
	fields map[string]any
}

type testLogger struct {
	mu      sync.Mutex
	records []logRecord
}

func (l *testLogger) add(_ context.Context, msg string, fields map[string]any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	cp := make(map[string]any, len(fields))
	for k, v := range fields {
		cp[k] = v
	}
	l.records = append(l.records, logRecord{msg: msg, fields: cp})
}

func (l *testLogger) Debug(ctx context.Context, msg string, fields map[string]any) {
	l.add(ctx, msg, fields)
}
func (l *testLogger) Info(ctx context.Context, msg string, fields map[string]any) {
	l.add(ctx, msg, fields)
}
func (l *testLogger) Warn(ctx context.Context, msg string, fields map[string]any) {
	l.add(ctx, msg, fields)
}
func (l *testLogger) Error(ctx context.Context, msg string, fields map[string]any) {
	l.add(ctx, msg, fields)
}

func (l *testLogger) recordsCopy() []logRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]logRecord, len(l.records))
	copy(out, l.records)
	return out
}

func (l *testLogger) find(msg string) (logRecord, bool) {
	for _, rec := range l.recordsCopy() {
		if rec.msg == msg {
			return rec, true
		}
	}
	return logRecord{}, false
}

// captureLogs подменяет error-логгер кита на тестовый и возвращает тестовый
// логгер; после окончания теста восстанавливает тихий логгер TestMain.
func captureLogs(t *testing.T) *testLogger {
	t.Helper()
	tl := &testLogger{}
	SetErrorLogger(tl)
	t.Cleanup(func() {
		SetErrorLogger(logger.NewLogger(logger.Test, "http"))
	})
	return tl
}

func decodeJSONBody(t *testing.T, body []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(body, v); err != nil {
		t.Fatalf("body is not valid JSON: %v; body=%q", err, string(body))
	}
}

// ── WriteError ────────────────────────────────────────────────────

func TestWriteError_StructuredWithCause(t *testing.T) {
	tl := captureLogs(t)
	cause := stderrors.New("pg: connection refused to 10.0.0.5:5432")
	err := pkgerrors.NewCause(pkgerrors.ErrUnavailable, cause, "orders service unavailable")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/orders/42", nil)
	rec := httptest.NewRecorder()
	WriteError(rec, req, err)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "10.0.0.5") || strings.Contains(raw, "connection refused") {
		t.Fatalf("technical cause leaked into response body: %s", raw)
	}

	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "orders service unavailable" {
		t.Fatalf("body = %+v, want errors=[orders service unavailable]", env)
	}

	rec2 := &logRecord{}
	found := false
	for _, r := range tl.recordsCopy() {
		if r.msg == "http error response" {
			rec2 = &r
			found = true
		}
	}
	if !found {
		t.Fatalf("expected log record 'http error response', got %+v", tl.recordsCopy())
	}
	tech, _ := rec2.fields["technical"].(string)
	if !strings.Contains(tech, "10.0.0.5") || !strings.Contains(tech, "connection refused") {
		t.Errorf("technical chain not logged: %q", tech)
	}
	if !strings.Contains(tech, "orders service unavailable") {
		t.Errorf("technical chain should include public text: %q", tech)
	}
	if got := rec2.fields["status"]; got != http.StatusServiceUnavailable {
		t.Errorf("logged status = %v, want 503", got)
	}
	if got := rec2.fields["kind"]; got != "unavailable" {
		t.Errorf("logged kind = %v, want unavailable", got)
	}
	if got := rec2.fields["path"]; got != "/api/v1/orders/42" {
		t.Errorf("logged path = %v, want /api/v1/orders/42", got)
	}
}

func TestWriteError_PlainErrorHidesDetails(t *testing.T) {
	tl := captureLogs(t)
	err := stderrors.New("db: password=hunter2 connection failed")

	req := httptest.NewRequest(http.MethodPost, "/api/v1/orders", nil)
	rec := httptest.NewRecorder()
	WriteError(rec, req, err)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "hunter2") || strings.Contains(raw, "db:") {
		t.Fatalf("plain error details leaked into body: %s", raw)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "internal error" {
		t.Fatalf("body = %+v, want errors=[internal error]", env)
	}

	found := false
	for _, r := range tl.recordsCopy() {
		if r.msg == "http error response" {
			found = true
			if tech, _ := r.fields["technical"].(string); tech != err.Error() {
				t.Errorf("technical = %q, want %q", tech, err.Error())
			}
		}
	}
	if !found {
		t.Fatal("expected error log record")
	}
}

func TestWriteError_BareSentinels(t *testing.T) {
	captureLogs(t)
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantText   string
	}{
		{"permission_denied", pkgerrors.ErrPermissionDenied, http.StatusForbidden, "permission denied"},
		{"deadline_exceeded", pkgerrors.ErrDeadlineExceeded, http.StatusGatewayTimeout, "context deadline exceeded"},
		{"canceled", pkgerrors.ErrCanceled, statusClientClosedRequest, "context canceled"},
		{"not_found", pkgerrors.ErrNotFound, http.StatusNotFound, "not found"},
		{"internal", pkgerrors.ErrInternal, http.StatusInternalServerError, "internal error"},
		{"unknown", pkgerrors.ErrUnknown, http.StatusInternalServerError, "internal error"},
		{"invalid_argument", pkgerrors.ErrInvalidArgument, http.StatusBadRequest, "invalid argument"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/x", nil)
			rec := httptest.NewRecorder()
			WriteError(rec, req, tt.err)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			var env ErrorResponse
			decodeJSONBody(t, rec.Body.Bytes(), &env)
			if len(env.Errors) != 1 || env.Errors[0] != tt.wantText {
				t.Fatalf("body = %+v, want errors=[%s]", env, tt.wantText)
			}
		})
	}
}

func TestWriteError_NilError(t *testing.T) {
	tl := captureLogs(t)
	req := httptest.NewRequest(http.MethodGet, "/nil", nil)
	rec := httptest.NewRecorder()

	// Не должен паниковать; отвечает 500 с JSON-конвертом и логирует факт.
	WriteError(rec, req, nil)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "internal error" {
		t.Fatalf("body = %+v, want errors=[internal error]", env)
	}
	found := false
	for _, r := range tl.recordsCopy() {
		if r.msg == "http error response" {
			found = true
			if v, _ := r.fields["nil_error"].(bool); !v {
				t.Errorf("expected nil_error=true in log fields, got %+v", r.fields)
			}
		}
	}
	if !found {
		t.Fatal("expected log record for WriteError(nil)")
	}
}

func TestWriteError_NilRequestDoesNotPanic(t *testing.T) {
	captureLogs(t)
	rec := httptest.NewRecorder()
	WriteError(rec, nil, pkgerrors.New(pkgerrors.ErrNotFound, "no order"))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestWriteErrorWithStatus(t *testing.T) {
	captureLogs(t)

	tests := []struct {
		name       string
		status     int
		err        error
		wantStatus int
	}{
		{"explicit_413", http.StatusRequestEntityTooLarge, pkgerrors.New(pkgerrors.ErrInvalidArgument, "too big"), http.StatusRequestEntityTooLarge},
		{"zero_recomputed", 0, pkgerrors.New(pkgerrors.ErrNotFound, "x"), http.StatusNotFound},
		{"200_recomputed", http.StatusOK, pkgerrors.New(pkgerrors.ErrPermissionDenied, "x"), http.StatusForbidden},
		{"invalid_recomputed", 999, pkgerrors.New(pkgerrors.ErrUnavailable, "x"), http.StatusServiceUnavailable},
		{"nil_err_keeps_valid", http.StatusRequestEntityTooLarge, nil, http.StatusRequestEntityTooLarge},
		{"nil_err_invalid", 0, nil, http.StatusInternalServerError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteErrorWithStatus(rec, httptest.NewRequest(http.MethodPost, "/", nil), tt.status, tt.err)
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			var env ErrorResponse
			decodeJSONBody(t, rec.Body.Bytes(), &env)
			if len(env.Errors) != 1 || env.Errors[0] == "" {
				t.Fatalf("body = %+v, want one non-empty error", env)
			}
		})
	}
}

func TestWriteError_InvalidJSONNotPossible(t *testing.T) {
	// Конверт ошибки всегда сериализуется; проверяем, что тело — валидный
	// JSON с массивом errors.
	captureLogs(t)
	rec := httptest.NewRecorder()
	WriteError(rec, httptest.NewRequest(http.MethodGet, "/", nil), pkgerrors.New(pkgerrors.ErrInternal, `quotes " and \ backslash`))
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != `quotes " and \ backslash` {
		t.Fatalf("body = %+v", env)
	}
}

// ── WriteJSON ─────────────────────────────────────────────────────

func TestWriteJSON(t *testing.T) {
	type payload struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, payload{ID: "o-1", Name: "order"})

	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var env struct {
		Data payload `json:"data"`
	}
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if env.Data.ID != "o-1" || env.Data.Name != "order" {
		t.Fatalf("data = %+v", env.Data)
	}
}

func TestWriteJSON_StatusZeroDefaultsTo200(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, 0, []string{"a", "b"})
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var env struct {
		Data []string `json:"data"`
	}
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Data) != 2 || env.Data[0] != "a" {
		t.Fatalf("data = %+v", env.Data)
	}
}

func TestWriteJSON_NilData(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusOK, nil)
	if rec.Body.String() != `{"data":null}` {
		t.Fatalf("body = %q, want {\"data\":null}", rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("Content-Type = %q", rec.Header().Get("Content-Type"))
	}
}

func TestWriteJSON_MarshalError(t *testing.T) {
	tl := captureLogs(t)
	rec := httptest.NewRecorder()
	// Канал не сериализуется в JSON.
	WriteJSON(rec, http.StatusOK, make(chan int))

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var env ErrorResponse
	decodeJSONBody(t, rec.Body.Bytes(), &env)
	if len(env.Errors) != 1 || env.Errors[0] != "internal error" {
		t.Fatalf("body = %+v, want errors=[internal error]", env)
	}
	if _, ok := tl.find("http json response encode failed"); !ok {
		t.Fatalf("expected encode failure log, got %+v", tl.recordsCopy())
	}
}

func TestSetErrorLogger_NilResetsToDefault(t *testing.T) {
	// Не оставляет тестовый логгер глобально; проверяем, что SetErrorLogger(nil)
	// не паникует и возвращает рабочий логгер.
	buf := &strings.Builder{}
	SetErrorLogger(nil)
	_ = buf
	if ErrorLogger() == nil {
		t.Fatal("ErrorLogger() = nil after reset")
	}
	// вернуть тихий логгер для остальных тестов
	SetErrorLogger(logger.NewLogger(logger.Test, "http"))
}

func TestWriteError_ResponseWriterIoDiscard(t *testing.T) {
	// WriteError не должен требовать io.Reader и т.п.; обычный recorder.
	captureLogs(t)
	rec := httptest.NewRecorder()
	WriteError(rec, httptest.NewRequest(http.MethodGet, "/x", nil), pkgerrors.New(pkgerrors.ErrAlreadyExists, "dup"))
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409", rec.Code)
	}
	if _, err := io.ReadAll(rec.Result().Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
}
