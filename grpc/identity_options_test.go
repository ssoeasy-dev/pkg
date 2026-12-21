package grpc_test

import (
	"context"
	"testing"

	pkggrpc "github.com/ssoeasy-dev/pkg/grpc"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

const (
	publicFormService = "orders.v1.PublicFormService"
	publicFormMethod  = "/orders.v1.PublicFormService/GetByToken"
	ordersService     = "orders.v1.OrdersService"
	ordersListMethod  = "/orders.v1.OrdersService/List"
	healthService     = "grpc.health.v1.Health"
	healthCheckMethod = "/grpc.health.v1.Health/Check"
)

func unaryInfo(fullMethod string) *grpc.UnaryServerInfo {
	return &grpc.UnaryServerInfo{FullMethod: fullMethod}
}

func streamInfo(fullMethod string) *grpc.StreamServerInfo {
	return &grpc.StreamServerInfo{FullMethod: fullMethod}
}

func allRequired() pkggrpc.IdentityOptions {
	return pkggrpc.IdentityOptions{
		RequireClientID:  true,
		RequireUserID:    true,
		RequireServiceID: true,
	}
}

// ─── Unary: обратная совместимость и public service ──────────────────────────

func TestIdentityInterceptor_BackwardCompatible_NoOptions(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(pkggrpc.IdentityOptions{RequireClientID: true})
	called := false

	_, err := interceptor(context.Background(), nil, unaryInfo(ordersListMethod),
		func(context.Context, any) (any, error) {
			called = true
			return "ok", nil
		})

	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}

func TestIdentityInterceptor_PublicService_NoMetadata_CallsHandler(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService(publicFormService),
	)
	called := false
	var capturedCtx context.Context

	resp, err := interceptor(context.Background(), nil, unaryInfo(publicFormMethod),
		func(ctx context.Context, _ any) (any, error) {
			called = true
			capturedCtx = ctx
			return "ok", nil
		})

	require.NoError(t, err)
	assert.True(t, called, "public method must reach the handler without identity headers")
	assert.Equal(t, "ok", resp)
	assert.Empty(t, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Empty(t, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Empty(t, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_PublicService_NormalizesSlashes(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService("/"+publicFormService+"/"),
	)
	called := false

	_, err := interceptor(context.Background(), nil, unaryInfo(publicFormMethod),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})

	require.NoError(t, err)
	assert.True(t, called)
}

func TestIdentityInterceptor_PublicService_DoesNotMatchOtherService(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService(publicFormService),
	)
	called := false

	_, err := interceptor(context.Background(), nil, unaryInfo(ordersListMethod),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})

	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}

func TestIdentityInterceptor_PublicService_PrefixBoundary(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		pkggrpc.IdentityOptions{RequireClientID: true},
		pkggrpc.WithPublicService(publicFormService),
	)
	called := false
	// Сервис с общим префиксом имени не должен считаться публичным:
	// матчится именно "/<service>/".
	_, err := interceptor(context.Background(), nil,
		unaryInfo("/"+publicFormService+"Admin/List"),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})

	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}

func TestIdentityInterceptor_PublicService_ValidHeaders_PutInContext(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService(publicFormService),
	)
	ctx := ctxWithIdentity(
		pkggrpc.HeaderClientID, testClientUUID,
		pkggrpc.HeaderUserID, testUserID,
		pkggrpc.HeaderServiceID, testServiceUUID,
	)
	var capturedCtx context.Context

	_, err := interceptor(ctx, nil, unaryInfo(publicFormMethod), captureCtxHandler(&capturedCtx))
	require.NoError(t, err)

	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Equal(t, testServiceUUID, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_PublicService_InvalidPresentHeaders_Unauthenticated(t *testing.T) {
	tests := []struct {
		name   string
		pairs  []string
		errMsg string
	}{
		{
			name:   "invalid client-id",
			pairs:  []string{pkggrpc.HeaderClientID, "not-a-uuid"},
			errMsg: "invalid x-client-id",
		},
		{
			name:   "nil client-id",
			pairs:  []string{pkggrpc.HeaderClientID, testNilUUID},
			errMsg: "invalid x-client-id",
		},
		{
			name:   "invalid service-id",
			pairs:  []string{pkggrpc.HeaderServiceID, "not-a-uuid"},
			errMsg: "invalid x-service-id",
		},
		{
			name:   "nil service-id",
			pairs:  []string{pkggrpc.HeaderServiceID, testNilUUID},
			errMsg: "invalid x-service-id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			interceptor := pkggrpc.IdentityInterceptor(
				allRequired(),
				pkggrpc.WithPublicService(publicFormService),
			)
			called := false

			_, err := interceptor(ctxWithIdentity(tt.pairs...), nil, unaryInfo(publicFormMethod),
				func(context.Context, any) (any, error) {
					called = true
					return nil, nil
				})

			requireUnauthenticated(t, err, tt.errMsg)
			assert.False(t, called, "handler must not be called on invalid present header")
		})
	}
}

func TestIdentityInterceptor_PublicService_MissingOptionalKeepsExistingContextValue(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService(publicFormService),
	)
	ctx := pkggrpc.WithClientID(context.Background(), testClientUUID)
	ctx = pkggrpc.WithUserID(ctx, testUserID)
	var capturedCtx context.Context

	_, err := interceptor(ctx, nil, unaryInfo(publicFormMethod), captureCtxHandler(&capturedCtx))
	require.NoError(t, err)

	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
}

// ─── Unary: public method ─────────────────────────────────────────────────────

func TestIdentityInterceptor_PublicMethod_ExactMatch(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicMethod(publicFormMethod),
	)

	called := false
	_, err := interceptor(context.Background(), nil, unaryInfo(publicFormMethod),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})
	require.NoError(t, err)
	assert.True(t, called, "exact public method must reach the handler")

	// Другой метод того же сервиса не становится публичным.
	otherCalled := false
	_, err = interceptor(context.Background(), nil, unaryInfo("/orders.v1.PublicFormService/Save"),
		func(context.Context, any) (any, error) {
			otherCalled = true
			return nil, nil
		})
	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, otherCalled)
}

func TestIdentityInterceptor_PublicMethod_WithoutLeadingSlash(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicMethod("orders.v1.PublicFormService/GetByToken"),
	)
	called := false

	_, err := interceptor(context.Background(), nil, unaryInfo(publicFormMethod),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})
	require.NoError(t, err)
	assert.True(t, called)
}

func TestIdentityInterceptor_PublicMethod_ValidHeaders_PutInContext(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicMethod(publicFormMethod),
	)
	ctx := ctxWithIdentity(pkggrpc.HeaderClientID, testClientUUID)
	var capturedCtx context.Context

	_, err := interceptor(ctx, nil, unaryInfo(publicFormMethod), captureCtxHandler(&capturedCtx))
	require.NoError(t, err)
	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
}

func TestIdentityInterceptor_PublicMethod_InvalidPresentHeader_Unauthenticated(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicMethod(publicFormMethod),
	)
	called := false

	_, err := interceptor(ctxWithIdentity(pkggrpc.HeaderClientID, testNilUUID), nil, unaryInfo(publicFormMethod),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})
	requireUnauthenticated(t, err, "invalid x-client-id")
	assert.False(t, called)
}

// ─── Unary: health, несколько опций, пустые значения ─────────────────────────

func TestIdentityInterceptor_HealthService_WithPublicService(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		pkggrpc.IdentityOptions{RequireClientID: true, RequireServiceID: true},
		pkggrpc.WithPublicService(healthService),
	)

	for _, method := range []string{healthCheckMethod, "/grpc.health.v1.Health/Watch"} {
		called := false
		_, err := interceptor(context.Background(), nil, unaryInfo(method),
			func(context.Context, any) (any, error) {
				called = true
				return nil, nil
			})
		require.NoError(t, err, method)
		assert.True(t, called, method)
	}

	// Присутствующий невалидный заголовок всё равно отклоняется.
	called := false
	_, err := interceptor(ctxWithIdentity(pkggrpc.HeaderServiceID, "bad"), nil, unaryInfo(healthCheckMethod),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})
	requireUnauthenticated(t, err, "invalid x-service-id")
	assert.False(t, called)
}

func TestIdentityInterceptor_MultipleOptions(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService(publicFormService),
		pkggrpc.WithPublicService(healthService),
		pkggrpc.WithPublicMethod(ordersListMethod),
	)

	for _, method := range []string{
		publicFormMethod,
		"/orders.v1.PublicFormService/Save",
		healthCheckMethod,
		ordersListMethod,
	} {
		called := false
		_, err := interceptor(context.Background(), nil, unaryInfo(method),
			func(context.Context, any) (any, error) {
				called = true
				return nil, nil
			})
		require.NoError(t, err, method)
		assert.True(t, called, method)
	}

	called := false
	_, err := interceptor(context.Background(), nil, unaryInfo("/orders.v1.OrdersService/Cancel"),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})
	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}

func TestIdentityInterceptor_EmptyOptionValues_Ignored(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		pkggrpc.IdentityOptions{RequireClientID: true},
		nil,
		pkggrpc.WithPublicService(""),
		pkggrpc.WithPublicService("/"),
		pkggrpc.WithPublicMethod(""),
		pkggrpc.WithPublicMethod("/"),
	)
	called := false

	_, err := interceptor(context.Background(), nil, unaryInfo(publicFormMethod),
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})
	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}

func TestIdentityInterceptor_NilInfo_NotPublic(t *testing.T) {
	interceptor := pkggrpc.IdentityInterceptor(
		pkggrpc.IdentityOptions{RequireClientID: true},
		pkggrpc.WithPublicService(publicFormService),
	)
	called := false

	_, err := interceptor(context.Background(), nil, nil,
		func(context.Context, any) (any, error) {
			called = true
			return nil, nil
		})
	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}

// ─── Stream ───────────────────────────────────────────────────────────────────

func TestStreamIdentityInterceptor_PublicService_NoMetadata_CallsHandler(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService(publicFormService),
	)
	stream := &mockStream{ctx: context.Background()}
	called := false
	var capturedCtx context.Context

	err := interceptor(nil, stream, streamInfo(publicFormMethod), func(_ any, ss grpc.ServerStream) error {
		called = true
		capturedCtx = ss.Context()
		return nil
	})
	require.NoError(t, err)
	assert.True(t, called, "public stream method must reach the handler")
	assert.Empty(t, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Empty(t, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Empty(t, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestStreamIdentityInterceptor_PublicService_ValidHeaders_PutInContext(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService("/"+publicFormService+"/"),
	)
	stream := &mockStream{ctx: ctxWithIdentity(
		pkggrpc.HeaderClientID, testClientUUID,
		pkggrpc.HeaderUserID, testUserID,
		pkggrpc.HeaderServiceID, testServiceUUID,
	)}
	var capturedCtx context.Context

	err := interceptor(nil, stream, streamInfo(publicFormMethod), func(_ any, ss grpc.ServerStream) error {
		capturedCtx = ss.Context()
		return nil
	})
	require.NoError(t, err)

	assert.Equal(t, testClientUUID, pkggrpc.ClientIDFromContext(capturedCtx))
	assert.Equal(t, testUserID, pkggrpc.UserIDFromContext(capturedCtx))
	assert.Equal(t, testServiceUUID, pkggrpc.ServiceIDFromContext(capturedCtx))
}

func TestStreamIdentityInterceptor_PublicService_InvalidPresentHeaders_Unauthenticated(t *testing.T) {
	tests := []struct {
		name   string
		pairs  []string
		errMsg string
	}{
		{
			name:   "invalid client-id",
			pairs:  []string{pkggrpc.HeaderClientID, "not-a-uuid"},
			errMsg: "invalid x-client-id",
		},
		{
			name:   "nil service-id",
			pairs:  []string{pkggrpc.HeaderServiceID, testNilUUID},
			errMsg: "invalid x-service-id",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			interceptor := pkggrpc.StreamIdentityInterceptor(
				allRequired(),
				pkggrpc.WithPublicService(publicFormService),
			)
			stream := &mockStream{ctx: ctxWithIdentity(tt.pairs...)}
			called := false

			err := interceptor(nil, stream, streamInfo(publicFormMethod), func(_ any, _ grpc.ServerStream) error {
				called = true
				return nil
			})

			requireUnauthenticated(t, err, tt.errMsg)
			assert.False(t, called, "stream handler must not be called on invalid present header")
		})
	}
}

func TestStreamIdentityInterceptor_PublicService_DoesNotMatchOtherService(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService(publicFormService),
	)
	stream := &mockStream{ctx: context.Background()}
	called := false

	err := interceptor(nil, stream, streamInfo(ordersListMethod), func(_ any, _ grpc.ServerStream) error {
		called = true
		return nil
	})

	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}

func TestStreamIdentityInterceptor_PublicMethod_ExactMatch(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicMethod(publicFormMethod),
	)

	called := false
	err := interceptor(nil, &mockStream{ctx: context.Background()}, streamInfo(publicFormMethod),
		func(_ any, _ grpc.ServerStream) error {
			called = true
			return nil
		})
	require.NoError(t, err)
	assert.True(t, called)

	otherCalled := false
	err = interceptor(nil, &mockStream{ctx: context.Background()}, streamInfo("/orders.v1.PublicFormService/Save"),
		func(_ any, _ grpc.ServerStream) error {
			otherCalled = true
			return nil
		})
	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, otherCalled)
}

func TestStreamIdentityInterceptor_PublicMethod_NormalizationAndInvalidHeader(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicMethod("orders.v1.PublicFormService/GetByToken"),
	)

	called := false
	err := interceptor(nil, &mockStream{ctx: context.Background()}, streamInfo(publicFormMethod),
		func(_ any, _ grpc.ServerStream) error {
			called = true
			return nil
		})
	require.NoError(t, err)
	assert.True(t, called)

	// Присутствующий невалидный заголовок валидируется и в публичном stream-методе.
	hcall := false
	err = interceptor(nil, &mockStream{ctx: ctxWithIdentity(pkggrpc.HeaderServiceID, testNilUUID)},
		streamInfo(publicFormMethod),
		func(_ any, _ grpc.ServerStream) error {
			hcall = true
			return nil
		})
	requireUnauthenticated(t, err, "invalid x-service-id")
	assert.False(t, hcall)
}

func TestStreamIdentityInterceptor_HealthService_WithPublicService(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		pkggrpc.IdentityOptions{RequireClientID: true, RequireServiceID: true},
		pkggrpc.WithPublicService(healthService),
	)
	called := false

	err := interceptor(nil, &mockStream{ctx: context.Background()}, streamInfo("/grpc.health.v1.Health/Watch"),
		func(_ any, _ grpc.ServerStream) error {
			called = true
			return nil
		})
	require.NoError(t, err)
	assert.True(t, called)
}

func TestStreamIdentityInterceptor_MultipleOptions_AndNonPublicStillRequires(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		allRequired(),
		pkggrpc.WithPublicService(publicFormService),
		pkggrpc.WithPublicService(healthService),
		pkggrpc.WithPublicMethod(ordersListMethod),
	)

	for _, method := range []string{publicFormMethod, healthCheckMethod, ordersListMethod} {
		called := false
		err := interceptor(nil, &mockStream{ctx: context.Background()}, streamInfo(method),
			func(_ any, _ grpc.ServerStream) error {
				called = true
				return nil
			})
		require.NoError(t, err, method)
		assert.True(t, called, method)
	}

	called := false
	err := interceptor(nil, &mockStream{ctx: context.Background()}, streamInfo("/orders.v1.OrdersService/Cancel"),
		func(_ any, _ grpc.ServerStream) error {
			called = true
			return nil
		})
	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}

func TestStreamIdentityInterceptor_EmptyOptions_StillRequires(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		pkggrpc.IdentityOptions{RequireUserID: true},
		nil,
		pkggrpc.WithPublicService(""),
		pkggrpc.WithPublicMethod("/"),
	)
	called := false

	err := interceptor(nil, &mockStream{ctx: context.Background()}, streamInfo(publicFormMethod),
		func(_ any, _ grpc.ServerStream) error {
			called = true
			return nil
		})
	requireUnauthenticated(t, err, "x-user-id is required")
	assert.False(t, called)
}

func TestStreamIdentityInterceptor_NilInfo_NotPublic(t *testing.T) {
	interceptor := pkggrpc.StreamIdentityInterceptor(
		pkggrpc.IdentityOptions{RequireClientID: true},
		pkggrpc.WithPublicService(publicFormService),
	)
	called := false

	err := interceptor(nil, &mockStream{ctx: context.Background()}, nil,
		func(_ any, _ grpc.ServerStream) error {
			called = true
			return nil
		})
	requireUnauthenticated(t, err, "x-client-id is required")
	assert.False(t, called)
}
