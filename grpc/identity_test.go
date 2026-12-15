package grpc_test

import (
	"context"
	"testing"

	pkggrpc "github.com/ssoeasy-dev/pkg/grpc"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	testClientUUID  = "11111111-1111-4111-8111-111111111111"
	testServiceUUID = "22222222-2222-4222-8222-222222222222"
	testUserID      = "user-42"
	testNilUUID     = "00000000-0000-0000-0000-000000000000"
)

// ctxWithIdentity builds an incoming-metadata context with the given headers.
func ctxWithIdentity(pairs ...string) context.Context {
	return metadata.NewIncomingContext(context.Background(), metadata.Pairs(pairs...))
}

func requireUnauthenticated(t *testing.T, err error, msg string) {
	t.Helper()
	require.Error(t, err)
	st, ok := status.FromError(err)
	require.True(t, ok, "expected gRPC status error, got %v", err)
	assert.Equal(t, codes.Unauthenticated, st.Code())
	assert.Contains(t, st.Message(), msg)
}

// ─── IdentityInterceptor (unary) ──────────────────────────────────────────────

func TestIdentityInterceptor_AllHeadersPresent_PutsValuesInContext(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	ctx := ctxWithIdentity(
		pkggrpc.HeaderClientID, testClientUUID,
		pkggrpc.HeaderUserID, testUserID,
		pkggrpc.HeaderServiceID, testServiceUUID,
	)
	var capturedCtx context.Context

	_, err := interceptor(ctx, nil, nil, captureCtxHandler(&capturedCtx))
	require.NoError(t, err)

	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Equal(t, testServiceUUID, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_AllHeadersPresent_VisibleInsideHandler(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{
		RequireClientID:  true,
		RequireUserID:    true,
		RequireServiceID: true,
	})
	ctx := ctxWithIdentity(
		pkggrpc.HeaderClientID, testClientUUID,
		pkggrpc.HeaderUserID, testUserID,
		pkggrpc.HeaderServiceID, testServiceUUID,
	)

	var gotClient, gotUser, gotService string
	resp, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
		gotClient = pkggrpc.ClientIDFromContext(ctx)
		gotUser = pkggrpc.UserIDFromContext(ctx)
		gotService = pkggrpc.ServiceIDFromContext(ctx)
		return "ok", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "ok", resp)
	assert.Equal(t, testClientUUID, gotClient)
	assert.Equal(t, testUserID, gotUser)
	assert.Equal(t, testServiceUUID, gotService)
}

func TestIdentityInterceptor_AbsentHeadersOptional_NoErrorEmptyValues(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	called := false
	var capturedCtx context.Context

	resp, err := interceptor(context.Background(), nil, nil, func(ctx context.Context, _ any) (any, error) {
		called = true
		capturedCtx = ctx
		return "ok", nil
	})
	require.NoError(t, err)
	assert.True(t, called, "optional missing headers must not block the handler")
	assert.Equal(t, "ok", resp)
	assert.Empty(t, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Empty(t, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Empty(t, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_InvalidClientID_ReturnsUnauthenticated(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	ctx := ctxWithIdentity(pkggrpc.HeaderClientID, "not-a-uuid")
	called := false

	_, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
		called = true
		return nil, nil
	})

	requireUnauthenticated(t, err, "invalid x-client-id")
	assert.False(t, called, "handler must not be called on invalid client-id")
}

func TestIdentityInterceptor_NilUUIDClientID_ReturnsUnauthenticated(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	ctx := ctxWithIdentity(pkggrpc.HeaderClientID, testNilUUID)
	called := false

	_, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
		called = true
		return nil, nil
	})

	requireUnauthenticated(t, err, "invalid x-client-id")
	assert.False(t, called, "handler must not be called on nil client-id")
}

func TestIdentityInterceptor_InvalidServiceID_ReturnsUnauthenticated(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	ctx := ctxWithIdentity(pkggrpc.HeaderServiceID, "not-a-uuid")
	called := false

	_, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
		called = true
		return nil, nil
	})

	requireUnauthenticated(t, err, "invalid x-service-id")
	assert.False(t, called, "handler must not be called on invalid service-id")
}

func TestIdentityInterceptor_NilUUIDServiceID_ReturnsUnauthenticated(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	ctx := ctxWithIdentity(pkggrpc.HeaderServiceID, testNilUUID)
	called := false

	_, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
		called = true
		return nil, nil
	})

	requireUnauthenticated(t, err, "invalid x-service-id")
	assert.False(t, called, "handler must not be called on nil service-id")
}

func TestIdentityInterceptor_UserIDNotUUIDValidated(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{RequireUserID: true})
	ctx := ctxWithIdentity(pkggrpc.HeaderUserID, "arbitrary-user-string")
	var capturedCtx context.Context

	_, err := interceptor(ctx, nil, nil, captureCtxHandler(&capturedCtx))
	require.NoError(t, err)
	assert.Equal(t, "arbitrary-user-string", pkggrpc.UserIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_RequiredHeadersMissing(t *testing.T) {
	tests := []struct {
		name      string
		opts      pkggrpc.IdentityOptions
		header    string
		extraCtxs []string
	}{
		{
			name:   "client-id",
			opts:   pkggrpc.IdentityOptions{RequireClientID: true},
			header: pkggrpc.HeaderClientID,
		},
		{
			name:   "user-id",
			opts:   pkggrpc.IdentityOptions{RequireUserID: true},
			header: pkggrpc.HeaderUserID,
		},
		{
			name:   "service-id",
			opts:   pkggrpc.IdentityOptions{RequireServiceID: true},
			header: pkggrpc.HeaderServiceID,
		},
		{
			name:   "client-id present as empty value",
			opts:   pkggrpc.IdentityOptions{RequireClientID: true},
			header: pkggrpc.HeaderClientID,
			extraCtxs: []string{
				pkggrpc.HeaderClientID, "",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			interceptor := pkggrpc.IdentityInterceptor(tt.opts)

			for _, ctx := range []context.Context{context.Background(), ctxWithIdentity(tt.extraCtxs...)} {
				called := false
				_, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
					called = true
					return nil, nil
				})

				requireUnauthenticated(t, err, tt.header+" is required")
				assert.False(t, called, "handler must not be called when required header is missing")
			}
		})
	}
}

func TestIdentityInterceptor_HandlerErrorPassesThrough(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{RequireClientID: true})
	ctx := ctxWithIdentity(pkggrpc.HeaderClientID, testClientUUID)
	handlerErr := status.Error(codes.NotFound, "order not found")

	_, err := interceptor(ctx, nil, nil, errHandler(handlerErr))
	assert.ErrorIs(t, err, handlerErr)
}

func TestIdentityInterceptor_MissingOptionalHeaderKeepsExistingContextValue(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	ctx := pkggrpc.WithClientID(context.Background(), testClientUUID)
	ctx = pkggrpc.WithUserID(ctx, testUserID)
	ctx = pkggrpc.WithServiceID(ctx, testServiceUUID)
	var capturedCtx context.Context

	_, err := interceptor(ctx, nil, nil, captureCtxHandler(&capturedCtx))
	require.NoError(t, err)

	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Equal(t, testServiceUUID, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_PresentHeaderOverwritesExistingContextValue(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	ctx := pkggrpc.WithUserID(context.Background(), "old-user")
	ctx = metadata.NewIncomingContext(ctx, metadata.Pairs(
		pkggrpc.HeaderClientID, testClientUUID,
		pkggrpc.HeaderUserID, testUserID,
	))
	var capturedCtx context.Context

	_, err := interceptor(ctx, nil, nil, captureCtxHandler(&capturedCtx))
	require.NoError(t, err)

	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_UsesFirstNonEmptyValue(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{})
	md := metadata.MD{}
	md.Append(pkggrpc.HeaderClientID, "", testClientUUID, "33333333-3333-4333-8333-333333333333")
	md.Append(pkggrpc.HeaderUserID, "", testUserID, "other-user")
	ctx := metadata.NewIncomingContext(context.Background(), md)
	var capturedCtx context.Context

	_, err := interceptor(ctx, nil, nil, captureCtxHandler(&capturedCtx))
	require.NoError(t, err)

	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_ValuesPropagateThroughClientMetadata(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{
		RequireClientID:  true,
		RequireUserID:    true,
		RequireServiceID: true,
	})
	ctx := ctxWithIdentity(
		pkggrpc.HeaderClientID, testClientUUID,
		pkggrpc.HeaderUserID, testUserID,
		pkggrpc.HeaderServiceID, testServiceUUID,
	)

	var outgoing metadata.MD
	_, err := interceptor(ctx, nil, nil, func(ctx context.Context, _ any) (any, error) {
		invoker := func(
			ctx context.Context,
			_ string,
			_, _ any,
			_ *grpc.ClientConn,
			_ ...grpc.CallOption,
		) error {
			outgoing, _ = metadata.FromOutgoingContext(ctx)
			return nil
		}
		return nil, pkggrpc.NewUnaryMetadataInterceptor()(ctx, "/svc/Method", nil, nil, nil, invoker)
	})
	require.NoError(t, err)

	assert.Equal(t, []string{testClientUUID}, outgoing.Get(pkggrpc.HeaderClientID))
	assert.Equal(t, []string{testUserID}, outgoing.Get(pkggrpc.HeaderUserID))
	assert.Equal(t, []string{testServiceUUID}, outgoing.Get(pkggrpc.HeaderServiceID))
}

// ─── StreamIdentityInterceptor ────────────────────────────────────────────────

func TestStreamIdentityInterceptor_AllHeadersPresent_PutsValuesInContext(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(pkggrpc.IdentityOptions{
		RequireClientID:  true,
		RequireUserID:    true,
		RequireServiceID: true,
	})
	stream := &mockStream{ctx: ctxWithIdentity(
		pkggrpc.HeaderClientID, testClientUUID,
		pkggrpc.HeaderUserID, testUserID,
		pkggrpc.HeaderServiceID, testServiceUUID,
	)}

	var capturedCtx context.Context
	err := interceptor(nil, stream, nil, func(_ any, ss grpc.ServerStream) error {
		capturedCtx = ss.Context()
		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Equal(t, testServiceUUID, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestStreamIdentityInterceptor_AbsentHeadersOptional_NoErrorEmptyValues(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(pkggrpc.IdentityOptions{})
	stream := &mockStream{ctx: context.Background()}
	called := false
	var capturedCtx context.Context

	err := interceptor(nil, stream, nil, func(_ any, ss grpc.ServerStream) error {
		called = true
		capturedCtx = ss.Context()
		return nil
	})
	require.NoError(t, err)
	assert.True(t, called)
	assert.Empty(t, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Empty(t, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Empty(t, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestStreamIdentityInterceptor_InvalidClientID_ReturnsUnauthenticated(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(pkggrpc.IdentityOptions{})
	stream := &mockStream{ctx: ctxWithIdentity(pkggrpc.HeaderClientID, "not-a-uuid")}
	called := false

	err := interceptor(nil, stream, nil, func(_ any, _ grpc.ServerStream) error {
		called = true
		return nil
	})

	requireUnauthenticated(t, err, "invalid x-client-id")
	assert.False(t, called, "stream handler must not be called on invalid client-id")
}

func TestStreamIdentityInterceptor_NilUUIDServiceID_ReturnsUnauthenticated(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(pkggrpc.IdentityOptions{})
	stream := &mockStream{ctx: ctxWithIdentity(pkggrpc.HeaderServiceID, testNilUUID)}
	called := false

	err := interceptor(nil, stream, nil, func(_ any, _ grpc.ServerStream) error {
		called = true
		return nil
	})

	requireUnauthenticated(t, err, "invalid x-service-id")
	assert.False(t, called, "stream handler must not be called on nil service-id")
}

func TestStreamIdentityInterceptor_RequiredHeadersMissing(t *testing.T) {
	tests := []struct {
		name   string
		opts   pkggrpc.IdentityOptions
		header string
	}{
		{
			name:   "client-id",
			opts:   pkggrpc.IdentityOptions{RequireClientID: true},
			header: pkggrpc.HeaderClientID,
		},
		{
			name:   "user-id",
			opts:   pkggrpc.IdentityOptions{RequireUserID: true},
			header: pkggrpc.HeaderUserID,
		},
		{
			name:   "service-id",
			opts:   pkggrpc.IdentityOptions{RequireServiceID: true},
			header: pkggrpc.HeaderServiceID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			interceptor := pkggrpc.StreamIdentityInterceptor(tt.opts)
			stream := &mockStream{ctx: context.Background()}
			called := false

			err := interceptor(nil, stream, nil, func(_ any, _ grpc.ServerStream) error {
				called = true
				return nil
			})

			requireUnauthenticated(t, err, tt.header+" is required")
			assert.False(t, called, "stream handler must not be called when required header is missing")
		})
	}
}

func TestStreamIdentityInterceptor_HandlerErrorPassesThrough(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(pkggrpc.IdentityOptions{RequireClientID: true})
	stream := &mockStream{ctx: ctxWithIdentity(pkggrpc.HeaderClientID, testClientUUID)}
	handlerErr := status.Error(codes.Unavailable, "unavailable")

	err := interceptor(nil, stream, nil, func(_ any, _ grpc.ServerStream) error {
		return handlerErr
	})
	assert.ErrorIs(t, err, handlerErr)
}

func TestStreamIdentityInterceptor_MissingOptionalHeaderKeepsExistingContextValue(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(pkggrpc.IdentityOptions{})
	ctx := pkggrpc.WithUserID(context.Background(), testUserID)
	stream := &mockStream{ctx: ctx}
	var capturedCtx context.Context

	err := interceptor(nil, stream, nil, func(_ any, ss grpc.ServerStream) error {
		capturedCtx = ss.Context()
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
}
