package http

import (
	stderrors "errors"
	"fmt"
	"net/http"
	"testing"

	pkgerrors "github.com/ssoeasy-dev/pkg/errors/v2"
)

func TestStatusFromError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		// nil -> 200 (success); WriteError при nil не вызывается.
		{"nil", nil, http.StatusOK},

		// Все 13 sentinel-видов errors/v2 в структурированной ошибке.
		{"invalid_argument", pkgerrors.New(pkgerrors.ErrInvalidArgument, "bad field"), http.StatusBadRequest},
		{"failed_precondition", pkgerrors.New(pkgerrors.ErrFailedPrecondition, "not ready"), http.StatusUnprocessableEntity},
		{"already_exists", pkgerrors.New(pkgerrors.ErrAlreadyExists, "dup"), http.StatusConflict},
		{"not_found", pkgerrors.New(pkgerrors.ErrNotFound, "no order"), http.StatusNotFound},
		{"conflict", pkgerrors.New(pkgerrors.ErrConflict, "version"), http.StatusConflict},
		{"unauthenticated", pkgerrors.New(pkgerrors.ErrUnauthenticated, "login"), http.StatusUnauthorized},
		{"permission_denied", pkgerrors.New(pkgerrors.ErrPermissionDenied, "forbidden"), http.StatusForbidden},
		{"internal", pkgerrors.New(pkgerrors.ErrInternal, "boom"), http.StatusInternalServerError},
		{"unavailable", pkgerrors.New(pkgerrors.ErrUnavailable, "down"), http.StatusServiceUnavailable},
		{"deadline_exceeded", pkgerrors.New(pkgerrors.ErrDeadlineExceeded, "slow"), http.StatusGatewayTimeout},
		{"canceled", pkgerrors.New(pkgerrors.ErrCanceled, "cancelled"), statusClientClosedRequest},
		{"too_many_requests", pkgerrors.New(pkgerrors.ErrTooManyRequests, "slow down"), http.StatusTooManyRequests},
		{"unknown", pkgerrors.New(pkgerrors.ErrUnknown, "???"), http.StatusInternalServerError},

		// «Голые» sentinel-ошибки (plain) тоже распознаются по Kind.
		{"bare_not_found", pkgerrors.ErrNotFound, http.StatusNotFound},
		{"bare_permission_denied", pkgerrors.ErrPermissionDenied, http.StatusForbidden},
		{"bare_deadline", pkgerrors.ErrDeadlineExceeded, http.StatusGatewayTimeout},
		{"bare_canceled", pkgerrors.ErrCanceled, statusClientClosedRequest},
		{"bare_unknown", pkgerrors.ErrUnknown, http.StatusInternalServerError},

		// Оборачивание через fmt.Errorf и pkgerrors.Wrap сохраняет Kind.
		{"fmt_wrap", fmt.Errorf("repo: %w", pkgerrors.New(pkgerrors.ErrNotFound, "x")), http.StatusNotFound},
		{"pkg_wrap", pkgerrors.Wrap(pkgerrors.New(pkgerrors.ErrUnavailable, "x"), "outer"), http.StatusServiceUnavailable},
		{"pkg_wrap_plain_sentinel", fmt.Errorf("repo: %w", pkgerrors.ErrConflict), http.StatusConflict},

		// Plain-ошибка без Kind -> 500.
		{"plain", stderrors.New("db exploded"), http.StatusInternalServerError},
		{"plain_wrapped", fmt.Errorf("outer: %w", stderrors.New("inner")), http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StatusFromError(tt.err); got != tt.want {
				t.Fatalf("StatusFromError(%v) = %d, want %d", tt.err, got, tt.want)
			}
		})
	}
}

func TestStatusFromError_AllKindsCovered(t *testing.T) {
	// Защита от расхождения с errors/v2: каждый из 13 sentinel-видов
	// должен маппиться в конкретный статус и не попадать в default.
	all := []struct {
		kind error
		want int
	}{
		{pkgerrors.ErrInvalidArgument, http.StatusBadRequest},
		{pkgerrors.ErrFailedPrecondition, http.StatusUnprocessableEntity},
		{pkgerrors.ErrAlreadyExists, http.StatusConflict},
		{pkgerrors.ErrNotFound, http.StatusNotFound},
		{pkgerrors.ErrConflict, http.StatusConflict},
		{pkgerrors.ErrUnauthenticated, http.StatusUnauthorized},
		{pkgerrors.ErrPermissionDenied, http.StatusForbidden},
		{pkgerrors.ErrInternal, http.StatusInternalServerError},
		{pkgerrors.ErrUnavailable, http.StatusServiceUnavailable},
		{pkgerrors.ErrDeadlineExceeded, http.StatusGatewayTimeout},
		{pkgerrors.ErrCanceled, statusClientClosedRequest},
		{pkgerrors.ErrTooManyRequests, http.StatusTooManyRequests},
		{pkgerrors.ErrUnknown, http.StatusInternalServerError},
	}
	if len(all) != 13 {
		t.Fatalf("expected 13 kinds, got %d", len(all))
	}
	for _, k := range all {
		if got := StatusFromError(kindErr(k.kind)); got != k.want {
			t.Errorf("kind %v: got %d, want %d", k.kind, got, k.want)
		}
	}
}

// kindErr оборачивает sentinel в структурированную ошибку, чтобы Kind
// определялся явно (для ErrDeadlineExceeded/ErrCanceled — plain-ошибки).
func kindErr(kind error) error {
	return pkgerrors.New(kind, "test")
}

func TestMapStatusCodeToError(t *testing.T) {
	tests := []struct {
		status int
		want   error
	}{
		{http.StatusBadRequest, pkgerrors.ErrInvalidArgument},
		{http.StatusUnauthorized, pkgerrors.ErrUnauthenticated},
		{http.StatusForbidden, pkgerrors.ErrPermissionDenied},
		{http.StatusNotFound, pkgerrors.ErrNotFound},
		{http.StatusConflict, pkgerrors.ErrConflict},
		{http.StatusGone, pkgerrors.ErrNotFound},
		{http.StatusUnprocessableEntity, pkgerrors.ErrFailedPrecondition},
		{http.StatusTooManyRequests, pkgerrors.ErrTooManyRequests},
		{statusClientClosedRequest, pkgerrors.ErrCanceled},
		{http.StatusInternalServerError, pkgerrors.ErrInternal},
		{http.StatusBadGateway, pkgerrors.ErrUnavailable},
		{http.StatusServiceUnavailable, pkgerrors.ErrUnavailable},
		{http.StatusGatewayTimeout, pkgerrors.ErrDeadlineExceeded},
		{http.StatusOK, pkgerrors.ErrUnknown},
		{http.StatusCreated, pkgerrors.ErrUnknown},
		{418, pkgerrors.ErrUnknown},
		{http.StatusTeapot, pkgerrors.ErrUnknown},
		{0, pkgerrors.ErrUnknown},
		{-1, pkgerrors.ErrUnknown},
		{999, pkgerrors.ErrUnknown},
	}

	for _, tt := range tests {
		got := MapStatusCodeToError(tt.status)
		if got == nil {
			t.Errorf("MapStatusCodeToError(%d) = nil, want %v", tt.status, tt.want)
			continue
		}
		if !stderrors.Is(got, tt.want) {
			t.Errorf("MapStatusCodeToError(%d) = %v, want errors.Is(_, %v)", tt.status, got, tt.want)
		}
	}
}

func TestMapStatusCodeToError_NoV1Sentinels(t *testing.T) {
	// В errors/v2 нет ErrGone/ErrBadGateway/ErrGatewayTimeout; убеждаемся,
	// что выбранные семантические замены соответствуют задокументированным.
	if got := MapStatusCodeToError(http.StatusGone); !stderrors.Is(got, pkgerrors.ErrNotFound) {
		t.Errorf("410: got %v, want ErrNotFound", got)
	}
	if got := MapStatusCodeToError(http.StatusBadGateway); !stderrors.Is(got, pkgerrors.ErrUnavailable) {
		t.Errorf("502: got %v, want ErrUnavailable", got)
	}
	if got := MapStatusCodeToError(http.StatusGatewayTimeout); !stderrors.Is(got, pkgerrors.ErrDeadlineExceeded) {
		t.Errorf("504: got %v, want ErrDeadlineExceeded", got)
	}
}
