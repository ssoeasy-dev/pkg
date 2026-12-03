// Package errors — структурированные ошибки с безопасным по умолчанию
// публичным сообщением и отдельной технической цепочкой для логов.
//
// Модель:
//   - kind   — sentinel для errors.Is (ErrNotFound и т.п.)
//   - public — безопасное сообщение для клиента
//   - cause  — вложенная ошибка, чьи детали видны только в Technical()
//
// Error() возвращает ТОЛЬКО публичную цепочку — безопасно отдавать клиенту.
// Technical(err) возвращает полную цепочку — только для логов.
package errors

import (
	"context"
	"errors"
	"fmt"
)

// ── Sentinels ─────────────────────────────────────────────────────
// 13 видов, покрывающих все реальные сценарии payments-сервиса.
// Маппятся однозначно на gRPC, HTTP и GraphQL (см. usage).

var (
	// Валидация и состояние
	ErrInvalidArgument    = errors.New("invalid argument")
	ErrFailedPrecondition = errors.New("failed precondition")
	ErrAlreadyExists      = errors.New("already exists")
	ErrNotFound           = errors.New("not found")
	ErrConflict           = errors.New("conflict")

	// Auth
	ErrUnauthenticated  = errors.New("unauthenticated")
	ErrPermissionDenied = errors.New("permission denied")

	// Инфраструктура
	ErrInternal         = errors.New("internal error")
	ErrUnavailable      = errors.New("unavailable")
	ErrDeadlineExceeded = context.DeadlineExceeded
	ErrCanceled         = context.Canceled
	ErrTooManyRequests  = errors.New("too many requests")

	// Fallback
	ErrUnknown = errors.New("unknown error")
)

// knownKinds — для Kind(), чтобы узнавать sentinel в plain-цепочке.
var knownKinds = []error{
	ErrInvalidArgument, ErrFailedPrecondition, ErrAlreadyExists,
	ErrNotFound, ErrConflict, ErrUnauthenticated, ErrPermissionDenied,
	ErrInternal, ErrUnavailable, ErrDeadlineExceeded, ErrCanceled,
	ErrTooManyRequests, ErrUnknown,
}

// ── Error ─────────────────────────────────────────────────────────

// Error — структурированная ошибка пакета.
type Error struct {
	kind   error
	kindLocked bool
	public string
	cause  error
}

// Error возвращает публичную цепочку. Безопасно отдавать клиенту.
// Детали plain cause скрываются — их видит только Technical().
func (e *Error) Error() string {
	if e.cause == nil {
		if e.public != "" {
			return e.public
		}
		if e.kind != nil {
			return e.kind.Error()
		}
		return ErrUnknown.Error()
	}
	// cause — *Error или содержит *Error в цепочке: показываем его public.
	var ce *Error
	if errors.As(e.cause, &ce) {
		if e.public == "" {
			return ce.Error()
		}
		return e.public + ": " + ce.Error()
	}
	// cause — plain ошибка (может содержать PII): скрываем.
	if e.public != "" {
		return e.public
	}
	if e.kind != nil {
		return e.kind.Error()
	}
	return ErrUnknown.Error()
}

// Unwrap — для errors.Is/As/Unwrap.
func (e *Error) Unwrap() error {
	if e.kindLocked {
		return nil
	}
	return e.cause
}

// Is — сравнение по kind.
func (e *Error) Is(target error) bool {
	return e.kind != nil && e.kind == target
}

// Technical возвращает полную цепочку с деталями plain cause. ТОЛЬКО для логов.
func (e *Error) Technical() string {
	if e.cause == nil {
		if e.public != "" {
			return e.public
		}
		if e.kind != nil {
			return e.kind.Error()
		}
		return ErrUnknown.Error()
	}
	var ce *Error
	if errors.As(e.cause, &ce) {
		if e.public == "" {
			return ce.Technical()
		}
		return e.public + ": " + ce.Technical()
	}
	if e.public == "" {
		return e.cause.Error()
	}
	return e.public + ": " + e.cause.Error()
}

// ── Constructors ──────────────────────────────────────────────────

// New создаёт leaf-ошибку: kind + публичное сообщение.
// public уйдёт клиенту — не кладите туда PII и %v от внутренних ошибок.
func New(kind error, public string) error {
	return &Error{kind: kind, public: public}
}

// Newf — форматированный New.
func Newf(kind error, format string, args ...any) error {
	return New(kind, fmt.Sprintf(format, args...))
}

// NewCause создаёт leaf с kind, публичным сообщением и причиной.
// Детали cause видны только через Technical().
func NewCause(kind error, cause error, public string) error {
	return &Error{kind: kind, public: public, cause: cause}
}

// NewCausef — форматированный NewCause.
func NewCausef(kind error, cause error, format string, args ...any) error {
	return NewCause(kind, cause, fmt.Sprintf(format, args...))
}

// Wrap добавляет публичный контекст к ошибке. kind наследуется через цепочку.
func Wrap(err error, public string) error {
	if err == nil {
		return nil
	}
	return &Error{kind: Kind(err), public: public, cause: err}
}

// Wrapf — форматированный Wrap.
func Wrapf(err error, format string, args ...any) error {
	return Wrap(err, fmt.Sprintf(format, args...))
}

// WrapKind добавляет контекст и переопределяет kind.
func WrapKind(kind, err error, public string) error {
	if err == nil {
		return nil
	}
	return &Error{kind: kind, kindLocked: true, public: public, cause: err}
}

// WithKind возвращает ошибку с переопределённым kind, сохраняя cause и
// публичную цепочку. Если err == nil, возвращает nil.
func WithKind(err error, kind error) error {
	if err == nil {
		return nil
	}
	return &Error{kind: kind, kindLocked: true, cause: err}
}

// ── Extractors ────────────────────────────────────────────────────

// Kind возвращает первый установленный kind в цепочке.
// Работает для:
//   - New / NewCause / WrapKind / WithKind (явный kind)
//   - Wrap(sentinel, ...)               (находит sentinel через errors.Is)
//   - Wrap(Wrap(New(...), ...), ...)    (обходит цепочку *Error)
//   - fmt.Errorf("...: %w", *Error)     (находит *Error внутри)
func Kind(err error) error {
	for err != nil {
		var e *Error
		if errors.As(err, &e) {
			if e.kind != nil {
				return e.kind
			}
			if e.cause == err {
				break // защита от self-reference
			}
			err = e.cause
			continue
		}
		// Не *Error — возможно, plain sentinel или fmt.Errorf-обёртка.
		for _, k := range knownKinds {
			if errors.Is(err, k) {
				return k
			}
		}
		break
	}
	return ErrUnknown
}

// Public возвращает безопасное сообщение для клиента.
// Для plain-ошибок возвращает generic ErrInternal.Error().
func Public(err error) string {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Error()
	}
	return ErrInternal.Error()
}

// Technical возвращает полную техническую строку для логов.
// Для plain-ошибок возвращает err.Error() как есть.
func Technical(err error) string {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Technical()
	}
	return err.Error()
}

// ── Re-exports ────────────────────────────────────────────────────
// Удобно: errors.Is(err, errors.ErrNotFound) без импорта stdlib.

func Is(err, target error) bool     { return errors.Is(err, target) }
func As(err error, target any) bool { return errors.As(err, target) }
func Unwrap(err error) error        { return errors.Unwrap(err) }
