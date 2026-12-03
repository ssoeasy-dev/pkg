package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

// --- helpers ---------------------------------------------------------------

// jsonLogger returns a logger writing JSON to buf.
func jsonLogger(t *testing.T, opts ...LoggerOption) (*bytes.Buffer, Logger) {
	t.Helper()
	buf := &bytes.Buffer{}
	allOpts := append([]LoggerOption{WithOutput(buf)}, opts...)
	return buf, NewLogger(Production, "test.svc", allOpts...)
}

// textLogger returns a logger writing text to buf.
func textLogger(t *testing.T, env Environment, opts ...LoggerOption) (*bytes.Buffer, Logger) {
	t.Helper()
	buf := &bytes.Buffer{}
	allOpts := append([]LoggerOption{WithOutput(buf)}, opts...)
	return buf, NewLogger(env, "test.svc", allOpts...)
}

func parseJSON(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(s)), &m); err != nil {
		t.Fatalf("not valid JSON: %v\nraw: %s", err, s)
	}
	return m
}

// --- basic behaviour -------------------------------------------------------

func TestNewLogger_ReturnsNonNil(t *testing.T) {
	if NewLogger(Test, "svc") == nil {
		t.Fatal("NewLogger returned nil")
	}
}

func TestNewLogger_Production_WritesJSON(t *testing.T) {
	buf, log := jsonLogger(t)
	log.Info(context.Background(), "hello", nil)

	if buf.Len() == 0 {
		t.Fatal("expected output, got none")
	}
	m := parseJSON(t, buf.String())
	if m["msg"] != "hello" {
		t.Errorf("msg = %v, want hello", m["msg"])
	}
	if m["level"] != "INFO" {
		t.Errorf("level = %v, want INFO", m["level"])
	}
	if m["service"] != "test.svc" {
		t.Errorf("service = %v, want test.svc", m["service"])
	}
}

func TestNewLogger_DefaultEnv_FallsBackToProduction(t *testing.T) {
	buf := &bytes.Buffer{}
	log := NewLogger(Environment(999), "test.svc", WithOutput(buf))
	log.Info(context.Background(), "hi", nil)

	m := parseJSON(t, buf.String())
	if m["level"] != "INFO" {
		t.Errorf("level = %v, want INFO", m["level"])
	}
}

func TestNewLogger_TestEnv_WithOutputOverride(t *testing.T) {
	buf := &bytes.Buffer{}
	log := NewLogger(Test, "test.svc", WithOutput(buf))
	log.Info(context.Background(), "hi", nil)

	if buf.Len() == 0 {
		t.Fatal("expected output to buf, got none")
	}
	if !strings.Contains(buf.String(), "msg=hi") {
		t.Errorf("expected text output, got: %s", buf.String())
	}
}

// --- levels ----------------------------------------------------------------

func TestLogger_AllLevels(t *testing.T) {
	cases := []struct {
		name  string
		call  func(Logger)
		level string
	}{
		{"debug", func(l Logger) { l.Debug(context.Background(), "m", nil) }, "DEBUG"},
		{"info", func(l Logger) { l.Info(context.Background(), "m", nil) }, "INFO"},
		{"warn", func(l Logger) { l.Warn(context.Background(), "m", nil) }, "WARN"},
		{"error", func(l Logger) { l.Error(context.Background(), "m", nil) }, "ERROR"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			buf, log := textLogger(t, Development) // Debug-enabled
			tc.call(log)
			if !strings.Contains(buf.String(), "level="+tc.level) {
				t.Errorf("expected level %s, got: %s", tc.level, buf.String())
			}
		})
	}
}

func TestLogger_DebugFilteredInProduction(t *testing.T) {
	buf, log := jsonLogger(t)
	log.Debug(context.Background(), "debug msg", nil)
	if buf.Len() != 0 {
		t.Errorf("debug should be filtered in production, got: %s", buf.String())
	}
}

func TestLogger_DebugShownInDevelopment(t *testing.T) {
	buf, log := textLogger(t, Development)
	log.Debug(context.Background(), "debug msg", nil)
	if !strings.Contains(buf.String(), "debug msg") {
		t.Errorf("expected debug message, got: %s", buf.String())
	}
}

// --- context enrichment ----------------------------------------------------

func TestLogger_TraceAndRequestIDs(t *testing.T) {
	buf, log := jsonLogger(t)
	ctx := context.WithValue(context.Background(), TraceIDKey, "trace-123")
	ctx = context.WithValue(ctx, RequestIDKey, "req-456")
	log.Info(ctx, "hi", nil)

	m := parseJSON(t, buf.String())
	if m["trace-id"] != "trace-123" {
		t.Errorf("trace-id = %v, want trace-123", m["trace-id"])
	}
	if m["request-id"] != "req-456" {
		t.Errorf("request-id = %v, want req-456", m["request-id"])
	}
}

func TestLogger_EmptyTraceIDsOmitted(t *testing.T) {
	buf, log := jsonLogger(t)
	ctx := context.WithValue(context.Background(), TraceIDKey, "")
	ctx = context.WithValue(ctx, RequestIDKey, "")
	log.Info(ctx, "hi", nil)

	m := parseJSON(t, buf.String())
	if _, ok := m["trace-id"]; ok {
		t.Error("empty trace-id should be omitted")
	}
	if _, ok := m["request-id"]; ok {
		t.Error("empty request-id should be omitted")
	}
}

func TestLogger_NonStringTraceIDsIgnored(t *testing.T) {
	buf, log := jsonLogger(t)
	ctx := context.WithValue(context.Background(), TraceIDKey, 12345)
	log.Info(ctx, "hi", nil)

	m := parseJSON(t, buf.String())
	if _, ok := m["trace-id"]; ok {
		t.Error("non-string trace-id should be omitted")
	}
}

func TestLogger_CustomContextKey(t *testing.T) {
	const TenantIDKey ContextKey = "tenant-id"
	buf, log := jsonLogger(t, AddLogCtxValueOpt(TenantIDKey))
	ctx := context.WithValue(context.Background(), TenantIDKey, "acme")
	log.Info(ctx, "hi", nil)

	m := parseJSON(t, buf.String())
	if m["tenant-id"] != "acme" {
		t.Errorf("tenant-id = %v, want acme", m["tenant-id"])
	}
}

func TestLogger_CustomContextKey_DuplicateIgnored(t *testing.T) {
	// Re-adding TraceIDKey must not duplicate the attribute.
	buf, log := jsonLogger(t, AddLogCtxValueOpt(TraceIDKey))
	ctx := context.WithValue(context.Background(), TraceIDKey, "abc")
	log.Info(ctx, "hi", nil)

	out := buf.String()
	if strings.Count(out, `"trace-id"`) != 1 {
		t.Errorf("trace-id attribute should appear exactly once, got: %s", out)
	}
}

// --- fields ----------------------------------------------------------------

func TestLogger_FieldsSortedAlphabetically(t *testing.T) {
	buf, log := jsonLogger(t)
	log.Info(context.Background(), "hi", map[string]any{
		"zebra": 1,
		"alpha": 2,
		"mike":  3,
	})
	line := buf.String()
	iAlpha := strings.Index(line, `"alpha"`)
	iMike := strings.Index(line, `"mike"`)
	iZebra := strings.Index(line, `"zebra"`)
	if !(iAlpha < iMike && iMike < iZebra) {
		t.Errorf("fields not sorted: alpha=%d mike=%d zebra=%d\nline=%s", iAlpha, iMike, iZebra, line)
	}
}

func TestLogger_NilFields(t *testing.T) {
	buf, log := jsonLogger(t)
	log.Info(context.Background(), "hi", nil)
	m := parseJSON(t, buf.String())
	if m["msg"] != "hi" {
		t.Errorf("msg = %v, want hi", m["msg"])
	}
}

func TestLogger_FieldsAreSerialized(t *testing.T) {
	buf, log := jsonLogger(t)
	log.Info(context.Background(), "hi", map[string]any{
		"count": 42,
		"tag":   "a",
		"ok":    true,
	})
	m := parseJSON(t, buf.String())
	if m["count"] != float64(42) {
		t.Errorf("count = %v, want 42", m["count"])
	}
	if m["tag"] != "a" {
		t.Errorf("tag = %v, want a", m["tag"])
	}
	if m["ok"] != true {
		t.Errorf("ok = %v, want true", m["ok"])
	}
}

// --- robustness ------------------------------------------------------------

func TestLogger_NilContextDoesNotPanic(t *testing.T) {
	_, log := jsonLogger(t)
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("nil context panicked: %v", r)
		}
	}()
	log.Info(nil, "hi", nil) //nolint:staticcheck // nil ctx is deliberately tested
}

func TestWithOutput_NilWriterDoesNotOverride(t *testing.T) {
	buf, log := jsonLogger(t, WithOutput(nil))
	log.Info(context.Background(), "hi", nil)
	if buf.Len() == 0 {
		t.Error("expected output, got none")
	}
}

// --- text format -----------------------------------------------------------

func TestLogger_TextOutput_Development(t *testing.T) {
	buf, log := textLogger(t, Development)
	log.Info(context.Background(), "hello", map[string]any{"user_id": "u1"})
	out := buf.String()
	for _, want := range []string{
		"msg=hello",
		"user_id=u1",
		"service=test.svc",
		"level=INFO",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in output: %s", want, out)
		}
	}
}

// --- mockability -----------------------------------------------------------

type noopLogger struct{}

func (noopLogger) Debug(context.Context, string, map[string]any) {}
func (noopLogger) Info(context.Context, string, map[string]any)  {}
func (noopLogger) Warn(context.Context, string, map[string]any)  {}
func (noopLogger) Error(context.Context, string, map[string]any) {}

func TestLogger_InterfaceIsMockable(t *testing.T) {
	var l Logger = noopLogger{}
	l.Info(context.Background(), "hi", nil)
}
