package grpc

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// IdentityOptions управляет обязательностью identity-заголовков.
//
// Если соответствующий заголовок отсутствует или пуст, а Require* == true,
// интерцептор возвращает codes.Unauthenticated с текстом
// "<header> is required" и не вызывает хендлер.
//
// Если заголовок необязателен и отсутствует, значение в контексте не
// изменяется (уже имеющееся значение, например выставленное вызывающим кодом,
// сохраняется). Присутствующий заголовок всегда перезаписывает значение в
// контексте значением из входящих metadata.
type IdentityOptions struct {
	// RequireClientID требует непустой x-client-id (UUID компании/клиента).
	RequireClientID bool
	// RequireUserID требует непустой x-user-id (формат не проверяется).
	RequireUserID bool
	// RequireServiceID требует непустой x-service-id (UUID фото-центра).
	RequireServiceID bool
}

// IdentityInterceptor извлекает identity-заголовки x-client-id, x-user-id и
// x-service-id из входящих gRPC metadata, валидирует x-client-id и x-service-id
// как ненулевые UUID и кладёт значения в контекст через WithClientID,
// WithUserID и WithServiceID. Эти же ключи читает metadataPairs, поэтому
// исходящий клиент pkg/grpc автоматически пробрасывает значения дальше
// (order.api → order.svc → payment.svc).
//
// Ошибки:
//   - отсутствует/пуст обязательный заголовок — codes.Unauthenticated,
//     "<header> is required";
//   - x-client-id или x-service-id не является UUID либо равен uuid.Nil —
//     codes.Unauthenticated, "invalid <header>: <причина>".
//
// При ошибке хендлер не вызывается. Trace/request-заголовки интерцептор не
// трогает — ими занимаются TraceIDInterceptor и RequestIDInterceptor.
func IdentityInterceptor(opts IdentityOptions) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req any,
		_ *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (any, error) {
		ctx, err := withIdentity(ctx, opts)
		if err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

// StreamIdentityInterceptor — stream-вариант IdentityInterceptor. Значения
// кладутся в контекст ServerStream, доступный хендлеру через ss.Context().
// При ошибке stream-хендлер не вызывается.
func StreamIdentityInterceptor(opts IdentityOptions) grpc.StreamServerInterceptor {
	return func(
		srv any,
		ss grpc.ServerStream,
		_ *grpc.StreamServerInfo,
		handler grpc.StreamHandler,
	) error {
		ctx, err := withIdentity(ss.Context(), opts)
		if err != nil {
			return err
		}
		return handler(srv, &streamWithContext{ServerStream: ss, ctx: ctx})
	}
}

// withIdentity проверяет и раскладывает identity-заголовки по контекстным
// ключам пакета.
func withIdentity(ctx context.Context, opts IdentityOptions) (context.Context, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	headers := []struct {
		header   string
		required bool
		uuid     bool
		with     func(context.Context, string) context.Context
	}{
		{HeaderClientID, opts.RequireClientID, true, WithClientID},
		{HeaderUserID, opts.RequireUserID, false, WithUserID},
		{HeaderServiceID, opts.RequireServiceID, true, WithServiceID},
	}

	for _, h := range headers {
		value, ok := metadataHeader(ctx, h.header)
		if !ok {
			if h.required {
				return nil, status.Error(codes.Unauthenticated, h.header+" is required")
			}
			// Отсутствующий необязательный заголовок не затирает значение,
			// уже имеющееся в контексте.
			continue
		}
		if h.uuid {
			if err := validateUUID(value); err != nil {
				return nil, status.Errorf(codes.Unauthenticated, "invalid %s: %v", h.header, err)
			}
		}
		ctx = h.with(ctx, value)
	}

	return ctx, nil
}

// validateUUID проверяет, что value — валидный UUID и не uuid.Nil.
func validateUUID(value string) error {
	id, err := uuid.Parse(value)
	if err != nil {
		return err
	}
	if id == uuid.Nil {
		return errors.New("uuid is nil")
	}
	return nil
}
