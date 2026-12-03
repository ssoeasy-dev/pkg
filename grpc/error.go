package grpc

import (
	"context"

	"github.com/ssoeasy-dev/pkg/errors/v2"
	"github.com/ssoeasy-dev/pkg/logger/v2"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func errorHandler(ctx context.Context, log logger.Logger, err error) error {
	if err == nil {
		return nil
	}
	log.Error(ctx, errors.Technical(err), nil)

	if IsGRPCStatus(err) {
		return err
	}
	code := mapKindToGRPCCode(errors.Kind(err))

	return status.Error(code, err.Error())
}

// IsGRPCStatus проверяет, является ли ошибка gRPC-статусом.
func IsGRPCStatus(err error) bool {
	_, ok := status.FromError(err)
	return ok
}

// mapKindToGRPCCode отображает вид ошибки в gRPC-код.
// Если вид не распознан, возвращается codes.Internal.
func mapKindToGRPCCode(kind error) codes.Code {
	switch kind {
	case errors.ErrCanceled:
		return codes.Canceled
	case errors.ErrUnknown:
		return codes.Unknown
	case errors.ErrInvalidArgument:
		return codes.InvalidArgument
	case errors.ErrDeadlineExceeded:
		return codes.DeadlineExceeded
	case errors.ErrNotFound:
		return codes.NotFound
	case errors.ErrAlreadyExists:
		return codes.AlreadyExists
	case errors.ErrPermissionDenied:
		return codes.PermissionDenied
	case errors.ErrUnavailable:
		return codes.Unavailable
	case errors.ErrFailedPrecondition:
		return codes.FailedPrecondition
	case errors.ErrConflict:
		return codes.Aborted
	case errors.ErrInternal:
		return codes.Internal
	case errors.ErrUnauthenticated:
		return codes.Unauthenticated
	case errors.ErrTooManyRequests:
		return codes.ResourceExhausted
	default:
		return codes.Internal
	}
}
