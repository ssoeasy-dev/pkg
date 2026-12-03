package errors

import (
	stderrors "errors"
	"fmt"
	"testing"
)

// ── Sentinels ────────────────────────────────────────────────────

func TestSentinels_AllDistinct(t *testing.T) {
	all := []error{
		ErrInvalidArgument, ErrFailedPrecondition, ErrAlreadyExists,
		ErrNotFound, ErrConflict, ErrUnauthenticated, ErrPermissionDenied,
		ErrInternal, ErrUnavailable, ErrDeadlineExceeded, ErrCanceled,
		ErrTooManyRequests, ErrUnknown,
	}
	if len(all) != 13 {
		t.Fatalf("expected 13 sentinels, got %d", len(all))
	}
	for i, a := range all {
		for j, b := range all {
			if i != j && stderrors.Is(a, b) {
				t.Errorf("sentinels %d and %d should be distinct", i, j)
			}
		}
	}
}

// ── Kind ─────────────────────────────────────────────────────────

func TestKind(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"leaf with public", New(ErrNotFound, "x"), ErrNotFound},
		{"leaf without public", New(ErrInternal, ""), ErrInternal},
		{"leaf with nil kind", New(nil, "x"), ErrUnknown},
		{"newcause", NewCause(ErrAlreadyExists, stderrors.New("db"), "x"), ErrAlreadyExists},
		{"newcause nil cause", NewCause(ErrAlreadyExists, nil, "x"), ErrAlreadyExists},

		{"wrap of leaf", Wrap(New(ErrUnavailable, "x"), "ctx"), ErrUnavailable},
		{"double wrap", Wrap(Wrap(New(ErrConflict, "x"), "a"), "b"), ErrConflict},
		{"wrapkind", WrapKind(ErrPermissionDenied, New(ErrInternal, "x"), "ctx"), ErrPermissionDenied},
		{"wrapkind overrides kind", WrapKind(ErrPermissionDenied, New(ErrInternal, "x"), "ctx"), ErrPermissionDenied},

		{"wrap sentinel", Wrap(ErrInvalidArgument, "x"), ErrInvalidArgument},
		{"double wrap sentinel", Wrap(Wrap(ErrNotFound, "a"), "b"), ErrNotFound},
		{"wrapkind of sentinel", WrapKind(ErrConflict, ErrNotFound, "x"), ErrConflict},

		{"withkind", WithKind(New(ErrInternal, "x"), ErrInvalidArgument), ErrInvalidArgument},
		{"withkind of sentinel", WithKind(ErrNotFound, ErrConflict), ErrConflict},

		{"fmt wrap of *Error", fmt.Errorf("x: %w", New(ErrCanceled, "y")), ErrCanceled},
		{"fmt wrap of sentinel", fmt.Errorf("x: %w", ErrUnauthenticated), ErrUnauthenticated},
		{"double fmt wrap", fmt.Errorf("a: %w", fmt.Errorf("b: %w", ErrDeadlineExceeded)), ErrDeadlineExceeded},
		{"wrap of fmt-wrapped *Error", Wrap(fmt.Errorf("ctx: %w", New(ErrTooManyRequests, "y")), "z"), ErrTooManyRequests},

		{"plain stdlib", stderrors.New("x"), ErrUnknown},
		{"nil", nil, ErrUnknown},
		{"empty *Error", &Error{}, ErrUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Kind(c.err); got != c.want {
				t.Errorf("Kind() = %v, want %v", got, c.want)
			}
		})
	}
}

// ── Error() — public chain ───────────────────────────────────────

func TestError_PublicChain(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"leaf with public", New(ErrNotFound, "user not found"), "user not found"},
		{"leaf empty public falls back to kind", New(ErrInternal, ""), "internal error"},
		{"leaf nil kind empty public", New(nil, ""), "unknown error"},
		{"wrap adds context", Wrap(New(ErrNotFound, "not found"), "get user"), "get user: not found"},
		{"wrap with empty public passes through", Wrap(New(ErrNotFound, "not found"), ""), "not found"},
		{"wrapkind adds public", WrapKind(ErrConflict, New(ErrNotFound, "nf"), "conflict!"), "conflict!: nf"},
		{"nested wrap", Wrap(Wrap(New(ErrCanceled, "c"), "a"), "b"), "b: a: c"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.err.Error(); got != c.want {
				t.Errorf("Error() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestErrorHidesPlainCause(t *testing.T) {
	err := NewCause(ErrInternal, stderrors.New("db: connection refused user=admin"),
		"failed to persist credential")
	if got, want := err.Error(), "failed to persist credential"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestErrorShowsStructuredCause(t *testing.T) {
	inner := New(ErrNotFound, "credential not found")
	outer := Wrap(inner, "create credential")
	if got, want := outer.Error(), "create credential: credential not found"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

// ── Technical() — full chain ─────────────────────────────────────

func TestTechnical(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"leaf", New(ErrNotFound, "x"), "x"},
		{"leaf empty public", New(ErrInternal, ""), "internal error"},
		{"nil", nil, ""},
		{"plain", stderrors.New("plain"), "plain"},
		{"cause", NewCause(ErrInternal, stderrors.New("db"), "x"), "x: db"},
		{"wrap", Wrap(New(ErrNotFound, "inner"), "outer"), "outer: inner"},
		{"nested", Wrap(NewCause(ErrInternal, stderrors.New("db"), "x"), "handler"), "handler: x: db"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Technical(c.err); got != c.want {
				t.Errorf("Technical() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestTechnicalIncludesPlainCause(t *testing.T) {
	err := NewCause(ErrInternal, stderrors.New("db: connection refused"),
		"failed to persist credential")
	if got, want := Technical(err), "failed to persist credential: db: connection refused"; got != want {
		t.Errorf("Technical() = %q, want %q", got, want)
	}
}

// ── Public() ────────────────────────────────────────────────────

func TestPublic(t *testing.T) {
	if got := Public(nil); got != "" {
		t.Errorf("Public(nil) = %q, want empty", got)
	}
	if got := Public(stderrors.New("db: secret")); got != ErrInternal.Error() {
		t.Errorf("Public(plain) = %q, want %q", got, ErrInternal.Error())
	}
	if got := Public(New(ErrNotFound, "user not found")); got != "user not found" {
		t.Errorf("Public(*Error) = %q, want %q", got, "user not found")
	}
	if got := Public(NewCause(ErrInternal, stderrors.New("secret"), "safe")); got != "safe" {
		t.Errorf("Public() = %q, want %q", got, "safe")
	}
}

// ── Is / Unwrap / As ────────────────────────────────────────────

func TestIs(t *testing.T) {
	err := Wrap(Wrap(New(ErrNotFound, "x"), "a"), "b")
	if !Is(err, ErrNotFound) {
		t.Error("Is should find ErrNotFound through chain")
	}
	if Is(err, ErrInternal) {
		t.Error("Is should not find ErrInternal")
	}
	if Is(nil, ErrNotFound) {
		t.Error("Is(nil, ...) must be false")
	}
	if Is(err, nil) {
		t.Error("Is(err, nil) must be false for non-nil err")
	}
}

func TestIs_Sentinel(t *testing.T) {
	if !Is(ErrNotFound, ErrNotFound) {
		t.Error("sentinel should be Is itself")
	}
	if Is(ErrNotFound, ErrInternal) {
		t.Error("different sentinels must not match")
	}
}

func TestIs_WithKind(t *testing.T) {
	err := WithKind(New(ErrInternal, "x"), ErrInvalidArgument)
	if !Is(err, ErrInvalidArgument) {
		t.Error("Is should find WithKind override")
	}
	if Is(err, ErrInternal) {
		t.Error("Is should not find overridden kind")
	}
}

func TestUnwrap(t *testing.T) {
	inner := New(ErrNotFound, "x")
	outer := Wrap(inner, "y")
	if Unwrap(outer) != inner {
		t.Error("Unwrap should return direct cause")
	}
	if Unwrap(inner) != nil {
		t.Error("Unwrap of leaf should be nil")
	}
	if Unwrap(nil) != nil {
		t.Error("Unwrap(nil) should be nil")
	}
}

func TestAs(t *testing.T) {
	inner := NewCause(ErrInternal, stderrors.New("db"), "x")
	outer := Wrap(fmt.Errorf("ctx: %w", inner), "handler")

	var target *Error
	if !As(outer, &target) {
		t.Fatal("As should find *Error in chain")
	}
	if target.kind != ErrInternal {
		t.Errorf("found kind = %v, want %v", target.kind, ErrInternal)
	}
}

// ── Constructors ────────────────────────────────────────────────

func TestNewf(t *testing.T) {
	err := Newf(ErrNotFound, "user %d not found", 42)
	if err.Error() != "user 42 not found" {
		t.Errorf("Error() = %q", err.Error())
	}
	if Kind(err) != ErrNotFound {
		t.Errorf("Kind() = %v", Kind(err))
	}
}

func TestNewCausef(t *testing.T) {
	cause := stderrors.New("db")
	err := NewCausef(ErrInternal, cause, "failed: %s", "save")
	if got, want := err.Error(), "failed: save"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got, want := Technical(err), "failed: save: db"; got != want {
		t.Errorf("Technical() = %q, want %q", got, want)
	}
}

func TestWrapf(t *testing.T) {
	err := Wrapf(New(ErrNotFound, "x"), "ctx %d", 1)
	if got, want := err.Error(), "ctx 1: x"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestWrapNil(t *testing.T) {
	if Wrap(nil, "x") != nil {
		t.Error("Wrap(nil, ...) should be nil")
	}
	if Wrapf(nil, "x %d", 1) != nil {
		t.Error("Wrapf(nil, ...) should be nil")
	}
	if WrapKind(ErrNotFound, nil, "x") != nil {
		t.Error("WrapKind(_, nil, ...) should be nil")
	}
	if WithKind(nil, ErrNotFound) != nil {
		t.Error("WithKind(nil, _) should be nil")
	}
}

// ── WithKind ────────────────────────────────────────────────────

func TestWithKind_PreservesPublic(t *testing.T) {
	err := WithKind(New(ErrInternal, "safe message"), ErrInvalidArgument)
	if got, want := err.Error(), "safe message"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	if got := Kind(err); got != ErrInvalidArgument {
		t.Errorf("Kind() = %v, want %v", got, ErrInvalidArgument)
	}
}

func TestWithKind_OnPlainError(t *testing.T) {
	err := WithKind(stderrors.New("secret"), ErrNotFound)
	if got := Kind(err); got != ErrNotFound {
		t.Errorf("Kind() = %v, want %v", got, ErrNotFound)
	}
	if got, want := Public(err), ErrNotFound.Error(); got != want {
		t.Errorf("Public() = %q, want %q", got, want)
	}
}
