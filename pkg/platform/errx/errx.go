// Package errx defines the one error type the services use and how it maps to clients.
package errx

import "errors"

// Kind groups errors by what went wrong, independent of transport.
type Kind int

// The kinds of failure. Adapters map them to transport codes in one place (status.go).
const (
	KindInternal Kind = iota
	KindNotFound
	KindInvalid
	KindConflict
	KindUnauthenticated
	KindForbidden
	KindUnavailable
)

// String returns the lower-case name of the kind; unknown kinds read as internal.
func (k Kind) String() string {
	switch k {
	case KindNotFound:
		return "not_found"
	case KindInvalid:
		return "invalid"
	case KindConflict:
		return "conflict"
	case KindUnauthenticated:
		return "unauthenticated"
	case KindForbidden:
		return "forbidden"
	case KindUnavailable:
		return "unavailable"
	default:
		return "internal"
	}
}

// FieldError describes one invalid input field.
type FieldError struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

// AppError is the error every layer returns. Message is safe for clients; the cause is not.
type AppError struct {
	Code      string // stable machine code, e.g. "invoice.not_found"
	Kind      Kind
	Message   string // safe for the client
	Details   []FieldError
	Retryable bool

	detail string // optional longer client-safe sentence
	status int    // optional HTTP status override (e.g. 413 for an Invalid kind)
	cause  error  // wrapped for logs, never sent to a client
}

// Error returns a log-oriented text that includes the cause; never send it to a client.
func (e *AppError) Error() string {
	s := e.Code + ": " + e.Message
	if e.cause != nil {
		s += ": " + e.cause.Error()
	}
	return s
}

// Unwrap exposes the cause to errors.Is and errors.As.
func (e *AppError) Unwrap() error { return e.cause }

// Status returns the HTTP status: the override when set, otherwise the one for the kind.
func (e *AppError) Status() int {
	if e.status != 0 {
		return e.status
	}
	return StatusFor(e.Kind)
}

// WithCause returns a copy that wraps cause.
func (e *AppError) WithCause(cause error) *AppError { c := *e; c.cause = cause; return &c }

// WithDetail returns a copy with a longer client-safe detail sentence.
func (e *AppError) WithDetail(detail string) *AppError { c := *e; c.detail = detail; return &c }

// WithRetryable returns a copy with the retryable flag set.
func (e *AppError) WithRetryable(r bool) *AppError { c := *e; c.Retryable = r; return &c }

// WithStatus returns a copy that answers with the given HTTP status instead of the kind's.
func (e *AppError) WithStatus(status int) *AppError { c := *e; c.status = status; return &c }

// WithDetails returns a copy carrying field errors.
func (e *AppError) WithDetails(d ...FieldError) *AppError { c := *e; c.Details = d; return &c }

func newErr(k Kind, code, msg string) *AppError { return &AppError{Code: code, Kind: k, Message: msg} }

// NewNotFound builds a KindNotFound error.
func NewNotFound(code, msg string) *AppError { return newErr(KindNotFound, code, msg) }

// NewInvalid builds a KindInvalid error, optionally with field errors.
func NewInvalid(code, msg string, details ...FieldError) *AppError {
	e := newErr(KindInvalid, code, msg)
	e.Details = details
	return e
}

// NewConflict builds a KindConflict error.
func NewConflict(code, msg string) *AppError { return newErr(KindConflict, code, msg) }

// NewUnauthenticated builds a KindUnauthenticated error.
func NewUnauthenticated(code, msg string) *AppError { return newErr(KindUnauthenticated, code, msg) }

// NewForbidden builds a KindForbidden error.
func NewForbidden(code, msg string) *AppError { return newErr(KindForbidden, code, msg) }

// NewUnavailable builds a retryable KindUnavailable error.
func NewUnavailable(code, msg string) *AppError {
	e := newErr(KindUnavailable, code, msg)
	e.Retryable = true
	return e
}

// NewInternal builds a KindInternal error that wraps cause (which may be nil).
func NewInternal(code, msg string, cause error) *AppError {
	e := newErr(KindInternal, code, msg)
	e.cause = cause
	return e
}

// As finds the first AppError in err's chain.
func As(err error) (*AppError, bool) {
	var ae *AppError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}

// KindOf returns the kind of the first AppError in err's chain, or KindInternal.
func KindOf(err error) Kind {
	if ae, ok := As(err); ok {
		return ae.Kind
	}
	return KindInternal
}

// IsRetryable reports whether the first AppError in err's chain is marked retryable.
func IsRetryable(err error) bool {
	ae, ok := As(err)
	return ok && ae.Retryable
}
