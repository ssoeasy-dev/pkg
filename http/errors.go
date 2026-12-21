package http

import (
	"net/http"

	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
)

// StatusFromError возвращает HTTP-статус по виду ошибки (errors.Kind).
//
// Маппинг всех 13 sentinel-видов errors/v2:
//
//	ErrInvalidArgument     -> 400
//	ErrUnauthenticated     -> 401
//	ErrPermissionDenied    -> 403
//	ErrNotFound            -> 404
//	ErrAlreadyExists       -> 409
//	ErrConflict            -> 409
//	ErrFailedPrecondition  -> 422
//	ErrTooManyRequests     -> 429
//	ErrInternal            -> 500
//	ErrUnknown             -> 500
//	ErrUnavailable         -> 503
//	ErrDeadlineExceeded    -> 504
//	ErrCanceled            -> 499 (client closed request)
//
// nil -> 200 (success): WriteError при nil не вызывается, но если это
// произошло, WriteError сам подставляет ErrInternal и отвечает 500.
// Plain-ошибка без kind (errors.Kind -> ErrUnknown) -> 500.
func StatusFromError(err error) int {
	if err == nil {
		return http.StatusOK
	}

	switch pkgerrors.Kind(err) {
	case pkgerrors.ErrInvalidArgument:
		return http.StatusBadRequest
	case pkgerrors.ErrUnauthenticated:
		return http.StatusUnauthorized
	case pkgerrors.ErrPermissionDenied:
		return http.StatusForbidden
	case pkgerrors.ErrNotFound:
		return http.StatusNotFound
	case pkgerrors.ErrAlreadyExists, pkgerrors.ErrConflict:
		return http.StatusConflict
	case pkgerrors.ErrFailedPrecondition:
		return http.StatusUnprocessableEntity
	case pkgerrors.ErrTooManyRequests:
		return http.StatusTooManyRequests
	case pkgerrors.ErrInternal, pkgerrors.ErrUnknown:
		return http.StatusInternalServerError
	case pkgerrors.ErrUnavailable:
		return http.StatusServiceUnavailable
	case pkgerrors.ErrDeadlineExceeded:
		return http.StatusGatewayTimeout
	case pkgerrors.ErrCanceled:
		return statusClientClosedRequest
	default:
		return http.StatusInternalServerError
	}
}

// statusClientClosedRequest — нестандартный, но общепринятый код 499
// (client closed request), используемый nginx и совместимыми прокси.
const statusClientClosedRequest = 499

// MapStatusCodeToError — обратный маппинг: HTTP-статус -> errors/v2 sentinel.
// Сигнатура сохранена для совместимости с v1.
//
// В errors/v2 нет ErrGone/ErrBadGateway/ErrGatewayTimeout, поэтому выбраны
// семантически ближайшие виды:
//
//	410 Gone                  -> ErrNotFound
//	422 Unprocessable Entity  -> ErrFailedPrecondition
//	499 Client Closed Request -> ErrCanceled
//	502 Bad Gateway           -> ErrUnavailable
//	504 Gateway Timeout       -> ErrDeadlineExceeded
//
// 409 Conflict остаётся ErrConflict (как и в v1).
// Неизвестный статус -> ErrUnknown.
func MapStatusCodeToError(status int) error {
	switch status {
	case http.StatusBadRequest:
		return pkgerrors.ErrInvalidArgument
	case http.StatusUnauthorized:
		return pkgerrors.ErrUnauthenticated
	case http.StatusForbidden:
		return pkgerrors.ErrPermissionDenied
	case http.StatusNotFound:
		return pkgerrors.ErrNotFound
	case http.StatusConflict:
		return pkgerrors.ErrConflict
	case http.StatusGone:
		return pkgerrors.ErrNotFound
	case http.StatusUnprocessableEntity:
		return pkgerrors.ErrFailedPrecondition
	case http.StatusTooManyRequests:
		return pkgerrors.ErrTooManyRequests
	case statusClientClosedRequest:
		return pkgerrors.ErrCanceled
	case http.StatusInternalServerError:
		return pkgerrors.ErrInternal
	case http.StatusBadGateway:
		return pkgerrors.ErrUnavailable
	case http.StatusServiceUnavailable:
		return pkgerrors.ErrUnavailable
	case http.StatusGatewayTimeout:
		return pkgerrors.ErrDeadlineExceeded
	default:
		return pkgerrors.ErrUnknown
	}
}
