package grpc_test

import (
	"context"
	stderrors "errors"
	"net"
	"sync/atomic"
	"testing"
	"time"

	pkggrpc "github.com/ssoeasy-dev/pkg/grpc"
	"github.com/ssoeasy-dev/pkg/logger/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// testServer — локальный gRPC-сервер на bufconn (без сети) с health-сервисом
// и перехватчиками, которые записывают входящие метаданные и умеют
// искусственно задерживать unary-ответ.
type testServer struct {
	lis   *bufconn.Listener
	srv   *grpc.Server
	mdCh  chan metadata.MD
	delay atomic.Int64 // наносекунды задержки unary-хендлера
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	s := &testServer{
		lis:  bufconn.Listen(1024 * 1024),
		mdCh: make(chan metadata.MD, 16),
	}
	s.srv = grpc.NewServer(
		grpc.UnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			recordMD(ctx, s.mdCh)
			if d := time.Duration(s.delay.Load()); d > 0 {
				select {
				case <-time.After(d):
				case <-ctx.Done():
					return nil, status.FromContextError(ctx.Err()).Err()
				}
			}
			return handler(ctx, req)
		}),
		grpc.StreamInterceptor(func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
			recordMD(ss.Context(), s.mdCh)
			return handler(srv, ss)
		}),
	)
	hs := health.NewServer()
	hs.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(s.srv, hs)

	go func() { _ = s.srv.Serve(s.lis) }()
	t.Cleanup(func() {
		s.srv.Stop()
		_ = s.lis.Close()
	})
	return s
}

func recordMD(ctx context.Context, ch chan metadata.MD) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return
	}
	select {
	case ch <- md.Copy():
	default:
	}
}

func (s *testServer) dial(t *testing.T, opts ...pkggrpc.Option) *grpc.ClientConn {
	t.Helper()
	base := []pkggrpc.Option{
		pkggrpc.WithDialOptions(grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return s.lis.DialContext(ctx)
		})),
	}
	conn, err := pkggrpc.Dial(context.Background(), "passthrough:///bufnet", append(base, opts...)...)
	if err != nil {
		t.Fatalf("pkggrpc.Dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func waitMD(t *testing.T, ch <-chan metadata.MD) metadata.MD {
	t.Helper()
	select {
	case md := <-ch:
		return md
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for server metadata")
		return nil
	}
}

func assertMD(t *testing.T, md metadata.MD, key, want string) {
	t.Helper()
	got := md.Get(key)
	if len(got) != 1 || got[0] != want {
		t.Errorf("metadata %q = %v, want [%q]", key, got, want)
	}
}

func assertNoMD(t *testing.T, md metadata.MD, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if got := md.Get(key); len(got) != 0 {
			t.Errorf("metadata %q = %v, want absent", key, got)
		}
	}
}

func TestDial_UnaryMetadataPropagated(t *testing.T) {
	s := newTestServer(t)
	conn := s.dial(t, pkggrpc.WithTimeout(3*time.Second))
	client := healthpb.NewHealthClient(conn)

	ctx := context.WithValue(context.Background(), logger.TraceIDKey, "trace-abc")
	ctx = context.WithValue(ctx, logger.RequestIDKey, "req-123")
	ctx = pkggrpc.WithClientID(ctx, "client-7")
	ctx = pkggrpc.WithUserID(ctx, "user-42")
	ctx = pkggrpc.WithServiceID(ctx, "service-1")
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	resp, err := client.Check(callCtx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Status != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("status = %v, want SERVING", resp.Status)
	}

	md := waitMD(t, s.mdCh)
	assertMD(t, md, pkggrpc.HeaderTraceID, "trace-abc")
	assertMD(t, md, pkggrpc.HeaderRequestID, "req-123")
	assertMD(t, md, pkggrpc.HeaderClientID, "client-7")
	assertMD(t, md, pkggrpc.HeaderUserID, "user-42")
	assertMD(t, md, pkggrpc.HeaderServiceID, "service-1")
	assertNoMD(t, md, "x-user-role")
}

func TestDial_EmptyMetadataOmitted(t *testing.T) {
	s := newTestServer(t)
	conn := s.dial(t, pkggrpc.WithTimeout(3*time.Second))
	client := healthpb.NewHealthClient(conn)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := client.Check(ctx, &healthpb.HealthCheckRequest{}); err != nil {
		t.Fatalf("Check: %v", err)
	}

	md := waitMD(t, s.mdCh)
	assertNoMD(t, md,
		pkggrpc.HeaderTraceID,
		pkggrpc.HeaderRequestID,
		pkggrpc.HeaderClientID,
		pkggrpc.HeaderUserID,
		pkggrpc.HeaderServiceID,
		"x-user-role",
	)
}

func TestDial_StreamMetadataPropagated(t *testing.T) {
	s := newTestServer(t)
	conn := s.dial(t, pkggrpc.WithTimeout(3*time.Second))
	client := healthpb.NewHealthClient(conn)

	ctx := context.WithValue(context.Background(), logger.TraceIDKey, "stream-trace-1")
	ctx = context.WithValue(ctx, logger.RequestIDKey, "stream-req-1")
	ctx = pkggrpc.WithClientID(ctx, "stream-client")
	ctx = pkggrpc.WithUserID(ctx, "user-9")
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, err := client.Watch(streamCtx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	resp, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv: %v", err)
	}
	if resp.Status != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("status = %v, want SERVING", resp.Status)
	}

	md := waitMD(t, s.mdCh)
	assertMD(t, md, pkggrpc.HeaderTraceID, "stream-trace-1")
	assertMD(t, md, pkggrpc.HeaderRequestID, "stream-req-1")
	assertMD(t, md, pkggrpc.HeaderClientID, "stream-client")
	assertMD(t, md, pkggrpc.HeaderUserID, "user-9")
	assertNoMD(t, md, pkggrpc.HeaderServiceID, "x-user-role")
}

func TestDial_PerCallTimeout(t *testing.T) {
	s := newTestServer(t)
	s.delay.Store(int64(500 * time.Millisecond))
	conn := s.dial(t, pkggrpc.WithTimeout(50*time.Millisecond))
	client := healthpb.NewHealthClient(conn)

	// В контексте нет дедлайна — срабатывает per-call таймаут из опции.
	// (Если бы он не сработал, вызов завершился бы успехом через 500ms.)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	start := time.Now()
	_, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected deadline error")
	}
	if code := status.Code(err); code != codes.DeadlineExceeded {
		t.Fatalf("code = %v, want DeadlineExceeded (err=%v)", code, err)
	}
	if elapsed >= 300*time.Millisecond {
		t.Fatalf("per-call timeout did not trigger early: elapsed=%v", elapsed)
	}
}

func TestDial_ExistingContextDeadlineNotOverridden(t *testing.T) {
	s := newTestServer(t)
	s.delay.Store(int64(500 * time.Millisecond))
	// per-call таймаут длиннее, чем дедлайн в контексте: должен победить контекст.
	conn := s.dial(t, pkggrpc.WithTimeout(5*time.Second))
	client := healthpb.NewHealthClient(conn)

	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected deadline error")
	}
	if code := status.Code(err); code != codes.DeadlineExceeded {
		t.Fatalf("code = %v, want DeadlineExceeded (err=%v)", code, err)
	}
	if elapsed >= 300*time.Millisecond {
		t.Fatalf("context deadline did not trigger early: elapsed=%v", elapsed)
	}
}

func TestDial_CallSucceedsWithinTimeout(t *testing.T) {
	s := newTestServer(t)
	s.delay.Store(int64(10 * time.Millisecond))
	conn := s.dial(t, pkggrpc.WithTimeout(2*time.Second))
	client := healthpb.NewHealthClient(conn)

	// Контекст без дедлайна, чтобы проверить именно per-call таймаут.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if resp.Status != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("status = %v, want SERVING", resp.Status)
	}
}

func TestDial_StreamTimeout(t *testing.T) {
	s := newTestServer(t)
	conn := s.dial(t, pkggrpc.WithTimeout(300*time.Millisecond))
	client := healthpb.NewHealthClient(conn)

	// Контекст без дедлайна, чтобы проверить именно per-call таймаут потока.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	// Первое сообщение health Watch отправляет сразу.
	if _, err := stream.Recv(); err != nil {
		t.Fatalf("first Recv: %v", err)
	}

	start := time.Now()
	_, err = stream.Recv()
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected stream deadline error")
	}
	if code := status.Code(err); code != codes.DeadlineExceeded {
		t.Fatalf("code = %v, want DeadlineExceeded (err=%v)", code, err)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("stream timeout did not trigger early: elapsed=%v", elapsed)
	}
}

func TestDial_EmptyAddress(t *testing.T) {
	if _, err := pkggrpc.Dial(context.Background(), ""); err == nil {
		t.Fatal("expected error for empty address")
	}
}

func TestDial_CancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := pkggrpc.Dial(ctx, "passthrough:///bufnet")
	if !stderrors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestDial_NilContext(t *testing.T) {
	// nil-контекст не паникует; соединение создаётся лениво.
	conn, err := pkggrpc.Dial(nil, "passthrough:///bufnet") //nolint:staticcheck // проверяем защиту от nil
	if err != nil {
		t.Fatalf("Dial(nil): %v", err)
	}
	defer func() { _ = conn.Close() }()
}

func TestDial_EmptyHelperValuesOmitted(t *testing.T) {
	s := newTestServer(t)
	conn := s.dial(t, pkggrpc.WithTimeout(3*time.Second))
	client := healthpb.NewHealthClient(conn)

	ctx := pkggrpc.WithClientID(context.Background(), "")
	ctx = pkggrpc.WithUserID(ctx, "")
	ctx = pkggrpc.WithServiceID(ctx, "")
	ctx = context.WithValue(ctx, logger.TraceIDKey, "")
	ctx = context.WithValue(ctx, logger.RequestIDKey, "")
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if _, err := client.Check(callCtx, &healthpb.HealthCheckRequest{}); err != nil {
		t.Fatalf("Check: %v", err)
	}

	md := waitMD(t, s.mdCh)
	assertNoMD(t, md,
		pkggrpc.HeaderTraceID,
		pkggrpc.HeaderRequestID,
		pkggrpc.HeaderClientID,
		pkggrpc.HeaderUserID,
		pkggrpc.HeaderServiceID,
	)
}

func TestMetadataContextHelpers(t *testing.T) {
	if got := pkggrpc.ClientIDFromContext(nil); got != "" { //nolint:staticcheck // проверяем защиту от nil
		t.Fatalf("ClientIDFromContext(nil) = %q, want empty", got)
	}
	if got := pkggrpc.UserIDFromContext(nil); got != "" { //nolint:staticcheck // проверяем защиту от nil
		t.Fatalf("UserIDFromContext(nil) = %q, want empty", got)
	}
	if got := pkggrpc.ServiceIDFromContext(nil); got != "" { //nolint:staticcheck // проверяем защиту от nil
		t.Fatalf("ServiceIDFromContext(nil) = %q, want empty", got)
	}

	// nil-контекст в With* не паникует.
	ctx := pkggrpc.WithClientID(nil, "client-1") //nolint:staticcheck // проверяем защиту от nil
	if got := pkggrpc.ClientIDFromContext(ctx); got != "client-1" {
		t.Fatalf("ClientIDFromContext = %q, want client-1", got)
	}
	ctx = pkggrpc.WithUserID(ctx, "user-1")
	ctx = pkggrpc.WithServiceID(ctx, "service-1")

	if got := pkggrpc.ClientIDFromContext(ctx); got != "client-1" {
		t.Fatalf("ClientIDFromContext = %q, want client-1", got)
	}
	if got := pkggrpc.UserIDFromContext(ctx); got != "user-1" {
		t.Fatalf("UserIDFromContext = %q, want user-1", got)
	}
	if got := pkggrpc.ServiceIDFromContext(ctx); got != "service-1" {
		t.Fatalf("ServiceIDFromContext = %q, want service-1", got)
	}
	if got := pkggrpc.ClientIDFromContext(context.Background()); got != "" {
		t.Fatalf("ClientIDFromContext(background) = %q, want empty", got)
	}
}

func TestDial_TLSAndInsecureOptions(t *testing.T) {
	// Соединение создаётся лениво, поэтому достаточно проверить, что опции
	// принимаются и не конфликтуют с цепочкой интерцепторов.
	for name, opt := range map[string]pkggrpc.Option{
		"tls-nil":   pkggrpc.WithTLS(nil),
		"insecure":  pkggrpc.WithInsecure(),
		"zero-time": pkggrpc.WithTimeout(0),
	} {
		t.Run(name, func(t *testing.T) {
			conn, err := pkggrpc.Dial(context.Background(), "passthrough:///bufnet", opt)
			if err != nil {
				t.Fatalf("Dial: %v", err)
			}
			if err := conn.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}
