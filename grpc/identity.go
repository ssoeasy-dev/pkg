package grpc

import (
	"context"
	"errors"
	"strings"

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

// IdentityOption настраивает дополнительные правила identity-интерцептора,
// например список публичных сервисов и методов, для которых требования
// Require* не действуют. Опции передаются вариадически в IdentityInterceptor
// и StreamIdentityInterceptor.
type IdentityOption func(*identityConfig)

// identityConfig — приватная конфигурация, собираемая из IdentityOption.
type identityConfig struct {
	publicServices map[string]struct{}
	publicMethods  map[string]struct{}
}

// WithPublicService делает весь gRPC-сервис публичным: для методов с
// FullMethod вида "/<service>/<method>" требования RequireClientID,
// RequireUserID и RequireServiceID не действуют. Ведущие и завершающие слэши
// в service отбрасываются; пустое значение (после нормализации) игнорируется.
//
// Публичность отключает только обязательность заголовков: присутствующие
// во входящих metadata x-client-id / x-user-id / x-service-id по-прежнему
// валидируются и кладутся в контекст как обычно (невалидный присутствующий
// x-client-id или x-service-id — codes.Unauthenticated).
func WithPublicService(service string) IdentityOption {
	service = strings.Trim(service, "/")
	return func(cfg *identityConfig) {
		if service == "" {
			return
		}
		if cfg.publicServices == nil {
			cfg.publicServices = make(map[string]struct{})
		}
		cfg.publicServices[service] = struct{}{}
	}
}

// WithPublicMethod делает публичным один RPC-метод: method — полный путь
// метода ("/orders.v1.PublicFormService/GetByToken" или
// "orders.v1.PublicFormService/GetByToken", можно передавать сгенерированную
// константу pb.Service_Method_FullMethodName). Ведущий слэш нормализуется
// (добавляется, если отсутствует), завершающие слэши отбрасываются; пустое
// значение (после нормализации) игнорируется. Семантика публичности та же,
// что у WithPublicService.
func WithPublicMethod(method string) IdentityOption {
	method = "/" + strings.Trim(method, "/")
	return func(cfg *identityConfig) {
		if method == "/" {
			return
		}
		if cfg.publicMethods == nil {
			cfg.publicMethods = make(map[string]struct{})
		}
		cfg.publicMethods[method] = struct{}{}
	}
}

// applyIdentityOptions собирает конфигурацию из переданных опций; nil-опции
// пропускаются.
func applyIdentityOptions(options []IdentityOption) identityConfig {
	var cfg identityConfig
	for _, opt := range options {
		if opt != nil {
			opt(&cfg)
		}
	}
	return cfg
}

// isPublic сообщает, является ли FullMethod публичным: точное совпадение с
// WithPublicMethod или принадлежность сервису из WithPublicService
// (префикс "/<service>/").
func (c identityConfig) isPublic(fullMethod string) bool {
	if fullMethod == "" {
		return false
	}
	if _, ok := c.publicMethods[fullMethod]; ok {
		return true
	}
	for service := range c.publicServices {
		if strings.HasPrefix(fullMethod, "/"+service+"/") {
			return true
		}
	}
	return false
}

// withOptionalIdentity возвращает копию opts, в которой все требования
// обязательности отключены. Используется для публичных методов: присутствующие
// заголовки продолжают валидироваться и класться в контекст.
func withOptionalIdentity(opts IdentityOptions) IdentityOptions {
	opts.RequireClientID = false
	opts.RequireUserID = false
	opts.RequireServiceID = false
	return opts
}

// IdentityInterceptor извлекает identity-заголовки x-client-id, x-user-id и
// x-service-id из входящих gRPC metadata, валидирует x-client-id и x-service-id
// как ненулевые UUID и кладёт значения в контекст через WithClientID,
// WithUserID и WithServiceID. Эти же ключи читает metadataPairs, поэтому
// исходящий клиент pkg/grpc автоматически пробрасывает значения дальше
// (order.api → order.svc → payment.svc).
//
// Дополнительные опции (WithPublicService / WithPublicMethod) исключают
// выбранные сервисы и методы из проверки обязательности Require*; для
// остальных методов поведение не меняется.
//
// Ошибки:
//   - отсутствует/пуст обязательный заголовок — codes.Unauthenticated,
//     "<header> is required";
//   - x-client-id или x-service-id не является UUID либо равен uuid.Nil —
//     codes.Unauthenticated, "invalid <header>: <причина>".
//
// При ошибке хендлер не вызывается. Trace/request-заголовки интерцептор не
// трогает — ими занимаются TraceIDInterceptor и RequestIDInterceptor.
func IdentityInterceptor(opts IdentityOptions, options ...IdentityOption) grpc.UnaryServerInterceptor {
	cfg := applyIdentityOptions(options)
	return func(
		ctx context.Context,
		req any,
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (any, error) {
		effective := opts
		if info != nil && cfg.isPublic(info.FullMethod) {
			effective = withOptionalIdentity(opts)
		}
		ctx, err := withIdentity(ctx, effective)
		if err != nil {
			return nil, err
		}
		return handler(ctx, req)
	}
}

// StreamIdentityInterceptor — stream-вариант IdentityInterceptor. Значения
// кладутся в контекст ServerStream, доступный хендлеру через ss.Context().
// При ошибке stream-хендлер не вызывается. Опции публичных сервисов и методов
// работают так же, как в IdentityInterceptor.
func StreamIdentityInterceptor(opts IdentityOptions, options ...IdentityOption) grpc.StreamServerInterceptor {
	cfg := applyIdentityOptions(options)
	return func(
		srv any,
		ss grpc.ServerStream,
		info *grpc.StreamServerInfo,
		handler grpc.StreamHandler,
	) error {
		effective := opts
		if info != nil && cfg.isPublic(info.FullMethod) {
			effective = withOptionalIdentity(opts)
		}
		ctx, err := withIdentity(ss.Context(), effective)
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
