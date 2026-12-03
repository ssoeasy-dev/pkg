// Package logger provides a slog-based structured logger with support for
// trace-ID and request-ID propagation via context.
package logger

import (
	"context"
	"io"
	"log/slog"
	"os"
	"sort"
)

// ContextKey is the type used for context keys read by the logger.
// Use ContextKey values (rather than plain strings) to avoid collisions
// with keys from other packages.
type ContextKey string

// Context keys for distributed tracing and request correlation.
const (
	TraceIDKey   ContextKey = "trace-id"
	RequestIDKey ContextKey = "request-id"
)

// Environment represents the runtime environment for the logger.
type Environment int

const (
	// Production enables JSON output on stdout at Info level and above.
	Production Environment = iota
	// Development enables human-readable text output on stdout at Debug level.
	Development
	// Test silences output (defaults to io.Discard); override with WithOutput.
	Test
)

// Logger defines the application logging interface.
// Every logging method accepts a context, a message, and an optional map of
// structured fields. A nil fields map is treated as empty.
type Logger interface {
	Debug(ctx context.Context, msg string, fields map[string]any)
	Info(ctx context.Context, msg string, fields map[string]any)
	Warn(ctx context.Context, msg string, fields map[string]any)
	Error(ctx context.Context, msg string, fields map[string]any)
}

// slogLogger is the slog-based implementation of Logger.
type slogLogger struct {
	logger  *slog.Logger
	service string
	ctxKeys []ContextKey
	writer  io.Writer
	level   slog.Level
	json    bool
}

// Compile-time assertion that *slogLogger implements Logger.
var _ Logger = (*slogLogger)(nil)

// NewLogger creates a new Logger for the given environment and service name.
//
//   - Production: JSON handler on stdout, Info level
//   - Development: text handler on stdout, Debug level
//   - Test: text handler on io.Discard, Debug level
//
// Pass options (e.g. WithOutput, AddLogCtxValueOpt) to customise behaviour.
func NewLogger(env Environment, service string, opts ...LoggerOption) Logger {
	l := &slogLogger{
		service: service,
		ctxKeys: []ContextKey{TraceIDKey, RequestIDKey},
	}

	switch env {
	case Production:
		l.level, l.json, l.writer = slog.LevelInfo, true, os.Stdout
	case Development:
		l.level, l.json, l.writer = slog.LevelDebug, false, os.Stdout
	case Test:
		l.level, l.json, l.writer = slog.LevelDebug, false, io.Discard
	default:
		l.level, l.json, l.writer = slog.LevelInfo, true, os.Stdout
	}

	for _, opt := range opts {
		opt(l)
	}

	handlerOpts := &slog.HandlerOptions{Level: l.level}
	var handler slog.Handler
	if l.json {
		handler = slog.NewJSONHandler(l.writer, handlerOpts)
	} else {
		handler = slog.NewTextHandler(l.writer, handlerOpts)
	}

	l.logger = slog.New(handler)
	return l
}

// log is the internal dispatch method. It enriches every entry with the
// service name, any context keys configured on the logger, and the
// user-provided fields (sorted alphabetically for deterministic output).
func (l *slogLogger) log(ctx context.Context, level slog.Level, msg string, fields map[string]any) {
	if ctx == nil {
		ctx = context.Background()
	}

	attrs := make([]slog.Attr, 0, len(fields)+1+len(l.ctxKeys))
	attrs = append(attrs, slog.String("service", l.service))

	for _, key := range l.ctxKeys {
		if v, ok := ctx.Value(key).(string); ok && v != "" {
			attrs = append(attrs, slog.String(string(key), v))
		}
	}

	if len(fields) > 0 {
		keys := make([]string, 0, len(fields))
		for k := range fields {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			attrs = append(attrs, slog.Any(k, fields[k]))
		}
	}

	l.logger.LogAttrs(ctx, level, msg, attrs...)
}

func (l *slogLogger) Debug(ctx context.Context, msg string, fields map[string]any) {
	l.log(ctx, slog.LevelDebug, msg, fields)
}

func (l *slogLogger) Info(ctx context.Context, msg string, fields map[string]any) {
	l.log(ctx, slog.LevelInfo, msg, fields)
}

func (l *slogLogger) Warn(ctx context.Context, msg string, fields map[string]any) {
	l.log(ctx, slog.LevelWarn, msg, fields)
}

func (l *slogLogger) Error(ctx context.Context, msg string, fields map[string]any) {
	l.log(ctx, slog.LevelError, msg, fields)
}
