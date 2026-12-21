package http

import (
	"context"

	"github.com/ssoeasy-dev/pkg/logger/v2"
)

// HeaderRequestID — HTTP-заголовок сквозного request id.
const HeaderRequestID = "X-Request-ID"

// HeaderTraceID — HTTP-заголовок сквозного trace id (объединяет несколько
// запросов, в отличие от request id, который выдаётся на каждый запрос).
const HeaderTraceID = "X-Trace-ID"

// WithRequestID кладёт request id в контекст под ключом logger.RequestIDKey.
// Благодаря этому:
//   - logger/v2 автоматически добавляет "request-id" в каждую запись;
//   - gRPC-клиент из pkg/grpc пробрасывает его в исходящие метаданные
//     x-request-id (читает logger.RequestIDKey из контекста).
func WithRequestID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, logger.RequestIDKey, id)
}

// RequestIDFromContext возвращает request id из контекста или "".
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(logger.RequestIDKey).(string)
	return id
}

// WithTraceID кладёт trace id в контекст под ключом logger.TraceIDKey.
// Ключ общий с logger/v2 и pkg/grpc, поэтому:
//   - logger/v2 автоматически добавляет "trace-id" в каждую запись;
//   - gRPC-клиент из pkg/grpc пробрасывает его в исходящие метаданные
//     x-trace-id (читает logger.TraceIDKey из контекста).
//
// pkg/http при этом от pkg/grpc не зависит.
func WithTraceID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, logger.TraceIDKey, id)
}

// TraceIDFromContext возвращает trace id из контекста или "".
func TraceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(logger.TraceIDKey).(string)
	return id
}
