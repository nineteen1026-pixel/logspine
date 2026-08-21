// Package errs carries the error vocabulary shared by the storage engine.
//
// Callers rarely compare against concrete error values. They ask what kind
// of failure happened: a corrupt record has to be handled differently from
// a closed journal or a missing offset. Kind makes that decision explicit
// while the wrapped cause stays available through errors.Unwrap.
package errs

import (
	"errors"
	"fmt"
)

// Kind classifies a failure.
type Kind int

// The recognised failure classes.
const (
	KindUnknown Kind = iota
	KindCorrupt
	KindNotFound
	KindClosed
	KindInvalid
	KindExhausted
	KindConflict
)

// String renders the kind for log and error output.
func (k Kind) String() string {
	switch k {
	case KindCorrupt:
		return "corrupt"
	case KindNotFound:
		return "not_found"
	case KindClosed:
		return "closed"
	case KindInvalid:
		return "invalid"
	case KindExhausted:
		return "exhausted"
	case KindConflict:
		return "conflict"
	default:
		return "unknown"
	}
}

// Error is the concrete error type produced by this package.
type Error struct {
	Kind   Kind
	Op     string
	Detail string
	Err    error
}

// Error implements the error interface.
func (e *Error) Error() string {
	var msg string
	switch {
	case e.Detail != "" && e.Err != nil:
		msg = fmt.Sprintf("%s: %s: %v", e.Detail, e.Kind, e.Err)
	case e.Detail != "":
		msg = fmt.Sprintf("%s: %s", e.Detail, e.Kind)
	case e.Err != nil:
		msg = fmt.Sprintf("%s: %v", e.Kind, e.Err)
	default:
		msg = e.Kind.String()
	}
	if e.Op == "" {
		return msg
	}
	return e.Op + ": " + msg
}

// Unwrap exposes the wrapped cause.
func (e *Error) Unwrap() error { return e.Err }

// Is lets errors.Is compare two Errors by kind, so that a sentinel built
// with New can match a richer error produced deeper in the stack.
func (e *Error) Is(target error) bool {
	var other *Error
	if !errors.As(target, &other) {
		return false
	}
	return other.Kind == e.Kind && other.Op == "" && other.Detail == ""
}

// New builds an Error without a wrapped cause.
func New(kind Kind, op, detail string) error {
	return &Error{Kind: kind, Op: op, Detail: detail}
}

// Wrap attaches a kind and an operation name to an existing error. Wrapping
// a nil error yields nil so that callers can wrap unconditionally.
func Wrap(kind Kind, op string, err error) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: kind, Op: op, Err: err}
}

// Wrapf behaves like Wrap and additionally records a formatted detail.
func Wrapf(kind Kind, op string, err error, format string, args ...any) error {
	if err == nil {
		return nil
	}
	return &Error{Kind: kind, Op: op, Detail: fmt.Sprintf(format, args...), Err: err}
}

// KindOf reports the kind carried by err, walking the unwrap chain. Errors
// produced elsewhere report KindUnknown.
func KindOf(err error) Kind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindUnknown
}

// Sentinels used by callers that only need a kind comparison.
var (
	ErrCorrupt   = New(KindCorrupt, "", "")
	ErrNotFound  = New(KindNotFound, "", "")
	ErrClosed    = New(KindClosed, "", "")
	ErrInvalid   = New(KindInvalid, "", "")
	ErrExhausted = New(KindExhausted, "", "")
	ErrConflict  = New(KindConflict, "", "")
)

// IsCorrupt reports whether err describes damaged on-disk data.
func IsCorrupt(err error) bool { return KindOf(err) == KindCorrupt }

// IsNotFound reports whether err describes a missing offset, stream or file.
func IsNotFound(err error) bool { return KindOf(err) == KindNotFound }

// IsClosed reports whether err describes use of a closed component.
func IsClosed(err error) bool { return KindOf(err) == KindClosed }

// IsInvalid reports whether err describes a rejected argument.
func IsInvalid(err error) bool { return KindOf(err) == KindInvalid }
