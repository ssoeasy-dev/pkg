// Client-side helpers for internal gRPC calls: lazy dial with safe defaults
// (insecure/plaintext for the internal network, TLS via WithTLS), propagation
// of request metadata (x-trace-id, x-request-id, x-client-id, x-user-id,
// x-service-id) and a per-call timeout.
//
// Usage:
//
//	conn, err := pkggrpc.Dial(ctx, "orders:50051",
//		pkggrpc.WithTimeout(3*time.Second),
//	)
//	// Metadata is read from the context, usually built by the HTTP layer:
//	ctx = pkggrpc.WithClientID(ctx, clientID)
//	ctx = pkggrpc.WithUserID(ctx, userID)
//	resp, err := ordersClient.GetOrder(ctx, req)
package grpc

import (
	"context"
	"crypto/tls"
	"errors"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// DefaultTimeout — per-call таймаут по умолчанию, если он не задан опцией
// и в контексте вызова нет дедлайна.
const DefaultTimeout = 5 * time.Second

type options struct {
	timeout     time.Duration
	tlsConfig   *tls.Config
	dialOptions []grpc.DialOption
}

// Option настраивает Dial.
type Option func(*options)

// WithTimeout задаёт per-call таймаут для unary и stream вызовов, у которых
// в контексте нет дедлайна. d <= 0 отключает per-call таймаут (действует
// только дедлайн из контекста вызывающего). По умолчанию DefaultTimeout.
func WithTimeout(d time.Duration) Option {
	return func(o *options) {
		o.timeout = d
	}
}

// WithTLS включает TLS с переданной конфигурацией. По умолчанию соединение
// небезопасное (plaintext) — сервисы общаются по внутренней сети.
// Если cfg == nil, используется tls.Config{MinVersion: tls.VersionTLS12}.
func WithTLS(cfg *tls.Config) Option {
	return func(o *options) {
		if cfg == nil {
			cfg = &tls.Config{MinVersion: tls.VersionTLS12}
		}
		o.tlsConfig = cfg
	}
}

// WithInsecure явно выбирает plaintext-соединение без TLS (дефолт).
func WithInsecure() Option {
	return func(o *options) {
		o.tlsConfig = nil
	}
}

// WithDialOptions добавляет произвольные grpc.DialOption (например,
// WithContextDialer в тестах или перехватчики). Наши перехватчики
// (metadata, timeout) добавляются раньше и остаются в цепочке.
func WithDialOptions(opts ...grpc.DialOption) Option {
	return func(o *options) {
		o.dialOptions = append(o.dialOptions, opts...)
	}
}

// Dial создаёт gRPC-соединение с addr.
//
// Поведение:
//   - по умолчанию — plaintext (insecure), для внутренней сети; TLS
//     включается опцией WithTLS;
//   - в каждый unary и stream вызов добавляются исходящие метаданные из
//     контекста: x-trace-id и x-request-id из ключей логгера
//     (logger.TraceIDKey, logger.RequestIDKey), x-client-id, x-user-id и
//     x-service-id из контекстных хелперов пакета (пустые значения не
//     отправляются);
//   - если в контексте вызова нет дедлайна, применяется per-call таймаут
//     (DefaultTimeout или WithTimeout); таймаут не переопределяет
//     существующий дедлайн контекста;
//   - соединение создаётся лениво (grpc.NewClient): Dial не блокируется до
//     установки соединения. ctx проверяется только на уже отменённый.
func Dial(ctx context.Context, addr string, opts ...Option) (*grpc.ClientConn, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if addr == "" {
		return nil, errEmptyAddress
	}

	o := options{timeout: DefaultTimeout}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}

	dialOpts := make([]grpc.DialOption, 0, 5)
	if o.tlsConfig != nil {
		dialOpts = append(dialOpts, grpc.WithTransportCredentials(credentials.NewTLS(o.tlsConfig)))
	} else {
		dialOpts = append(dialOpts, grpc.WithTransportCredentials(insecure.NewCredentials()))
	}

	unaryChain := []grpc.UnaryClientInterceptor{
		NewUnaryMetadataInterceptor(),
	}
	streamChain := []grpc.StreamClientInterceptor{
		NewStreamMetadataInterceptor(),
	}
	if o.timeout > 0 {
		unaryChain = append(unaryChain, NewUnaryTimeoutInterceptor(o.timeout))
		streamChain = append(streamChain, NewStreamTimeoutInterceptor(o.timeout))
	}
	dialOpts = append(dialOpts,
		grpc.WithChainUnaryInterceptor(unaryChain...),
		grpc.WithChainStreamInterceptor(streamChain...),
	)
	dialOpts = append(dialOpts, o.dialOptions...)

	return grpc.NewClient(addr, dialOpts...)
}

// errEmptyAddress возвращается Dial при пустом addr.
var errEmptyAddress = errors.New("grpc: empty address")

// NewUnaryMetadataInterceptor возвращает unary-перехватчик, добавляющий
// исходящие метаданные из контекста.
func NewUnaryMetadataInterceptor() grpc.UnaryClientInterceptor {
	return func(
		ctx context.Context,
		method string,
		req, reply any,
		cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker,
		opts ...grpc.CallOption,
	) error {
		if pairs := metadataPairs(ctx); len(pairs) > 0 {
			ctx = metadata.AppendToOutgoingContext(ctx, pairs...)
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// NewStreamMetadataInterceptor возвращает stream-перехватчик, добавляющий
// исходящие метаданные из контекста.
func NewStreamMetadataInterceptor() grpc.StreamClientInterceptor {
	return func(
		ctx context.Context,
		desc *grpc.StreamDesc,
		cc *grpc.ClientConn,
		method string,
		streamer grpc.Streamer,
		opts ...grpc.CallOption,
	) (grpc.ClientStream, error) {
		if pairs := metadataPairs(ctx); len(pairs) > 0 {
			ctx = metadata.AppendToOutgoingContext(ctx, pairs...)
		}
		return streamer(ctx, desc, cc, method, opts...)
	}
}

// NewUnaryTimeoutInterceptor возвращает unary-перехватчик, который
// применяет context.WithTimeout(timeout), только если в контексте ещё нет
// дедлайна. timeout <= 0 — перехватчик ничего не делает.
func NewUnaryTimeoutInterceptor(timeout time.Duration) grpc.UnaryClientInterceptor {
	return func(
		ctx context.Context,
		method string,
		req, reply any,
		cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker,
		opts ...grpc.CallOption,
	) error {
		if timeout > 0 {
			if _, hasDeadline := ctx.Deadline(); !hasDeadline {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				defer cancel()
			}
		}
		return invoker(ctx, method, req, reply, cc, opts...)
	}
}

// NewStreamTimeoutInterceptor возвращает stream-перехватчик, который
// применяет context.WithTimeout(timeout), только если в контексте ещё нет
// дедлайна. Cancel вызывается при завершении потока (ошибка RecvMsg или
// CloseSend) либо автоматически по истечении таймаута.
func NewStreamTimeoutInterceptor(timeout time.Duration) grpc.StreamClientInterceptor {
	return func(
		ctx context.Context,
		desc *grpc.StreamDesc,
		cc *grpc.ClientConn,
		method string,
		streamer grpc.Streamer,
		opts ...grpc.CallOption,
	) (grpc.ClientStream, error) {
		if timeout > 0 {
			if _, hasDeadline := ctx.Deadline(); !hasDeadline {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, timeout)
				stream, err := streamer(ctx, desc, cc, method, opts...)
				if err != nil {
					cancel()
					return nil, err
				}
				return &timedClientStream{ClientStream: stream, cancel: cancel}, nil
			}
		}
		return streamer(ctx, desc, cc, method, opts...)
	}
}

// timedClientStream освобождает таймер контекста при завершении stream.
type timedClientStream struct {
	grpc.ClientStream
	cancel context.CancelFunc
}

func (s *timedClientStream) RecvMsg(m any) error {
	err := s.ClientStream.RecvMsg(m)
	if err != nil {
		s.cancel()
	}
	return err
}

func (s *timedClientStream) CloseSend() error {
	err := s.ClientStream.CloseSend()
	if err != nil {
		s.cancel()
	}
	return err
}
