package logger

import "io"

// LoggerOption configures a Logger during construction.
type LoggerOption func(*slogLogger)

// AddLogCtxValueOpt registers an additional context key whose string value
// should be extracted from the context and included in every log entry.
// Registering the same key twice is a no-op.
//
// Example:
//
//	const TenantIDKey logger.ContextKey = "tenant-id"
//	log := logger.NewLogger(env, "svc", logger.AddLogCtxValueOpt(TenantIDKey))
//	ctx = context.WithValue(ctx, TenantIDKey, "acme")
func AddLogCtxValueOpt(key ContextKey) LoggerOption {
	return func(l *slogLogger) {
		for _, k := range l.ctxKeys {
			if k == key {
				return
			}
		}
		l.ctxKeys = append(l.ctxKeys, key)
	}
}

// WithOutput overrides the destination writer for log output.
// A nil writer is ignored. Useful for testing (bytes.Buffer) or
// custom sinks (files, syslog, network writers).
func WithOutput(w io.Writer) LoggerOption {
	return func(l *slogLogger) {
		if w != nil {
			l.writer = w
		}
	}
}