package grpc

import (
	"context"

	"github.com/ssoeasy-dev/pkg/logger/v2"
)

// Header names used to propagate request identity through gRPC metadata.
// HeaderTraceID and HeaderRequestID are declared in interceptors.go.
const (
	HeaderClientID  = "x-client-id"
	HeaderUserID    = "x-user-id"
	HeaderServiceID = "x-service-id"
)

// metadataCtxKey — приватный тип для ключей контекста пакета.
type metadataCtxKey string

const (
	clientIDKey  metadataCtxKey = "client-id"
	userIDKey    metadataCtxKey = "user-id"
	serviceIDKey metadataCtxKey = "service-id"
)

// WithClientID кладёт id компании/клиента (x-client-id) в контекст.
func WithClientID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, clientIDKey, id)
}

// ClientIDFromContext возвращает id компании/клиента из контекста или "".
func ClientIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(clientIDKey).(string)
	return id
}

// WithUserID кладёт id пользователя (x-user-id) в контекст.
func WithUserID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, userIDKey, id)
}

// UserIDFromContext возвращает id пользователя из контекста или "".
func UserIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(userIDKey).(string)
	return id
}

// WithServiceID кладёт id сервиса (x-service-id) в контекст.
// Пока значение не задано, заголовок в исходящие metadata не попадает.
func WithServiceID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, serviceIDKey, id)
}

// ServiceIDFromContext возвращает id сервиса из контекста или "".
func ServiceIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(serviceIDKey).(string)
	return id
}

// metadataPairs собирает пары ключ/значение исходящих метаданных из
// контекста: x-trace-id и x-request-id — из ключей логгера
// (logger.TraceIDKey, logger.RequestIDKey), x-client-id/x-user-id/x-service-id —
// из контекстных хелперов пакета. Пустые значения не передаются.
func metadataPairs(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	var pairs []string
	if v, _ := ctx.Value(logger.TraceIDKey).(string); v != "" {
		pairs = append(pairs, HeaderTraceID, v)
	}
	if v, _ := ctx.Value(logger.RequestIDKey).(string); v != "" {
		pairs = append(pairs, HeaderRequestID, v)
	}
	if v := ClientIDFromContext(ctx); v != "" {
		pairs = append(pairs, HeaderClientID, v)
	}
	if v := UserIDFromContext(ctx); v != "" {
		pairs = append(pairs, HeaderUserID, v)
	}
	if v := ServiceIDFromContext(ctx); v != "" {
		pairs = append(pairs, HeaderServiceID, v)
	}
	return pairs
}
