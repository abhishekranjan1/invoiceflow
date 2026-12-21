package app

import (
	"errors"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/ports"
)

// Stable error codes clients can match on.
const (
	CodeInvoiceNotFound   = "invoice.not_found"
	CodeCustomerNotFound  = "customer.not_found"
	CodeInvalidTransition = "invoice.invalid_transition"
	CodeInvalidAmount     = "invoice.invalid_amount"
	CodeInvalidInput      = "invoice.invalid_input"
	CodeDuplicateNumber   = "invoice.duplicate_number"
	CodeVersionConflict   = "invoice.version_conflict"
	CodeInternal          = "invoice.internal"
	msgInvalidInput       = "the request is not valid"
	msgInvalidAmount      = "an amount is not valid"
	msgInvalidTransition  = "that change is not allowed in the invoice's current status"
	msgDuplicateNumber    = "an invoice with that number already exists"
	msgVersionConflict    = "the invoice changed while you were editing it; reload and retry"
	msgInternal           = "something went wrong"
)

// MapError turns a domain or repository error into an errx value. An error that is already an
// errx value passes through, nil stays nil, and anything unknown becomes an internal error that
// keeps the cause for logs only. Domain messages hold only what the client sent, so they are
// returned as the detail sentence.
func MapError(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errx.As(err); ok {
		return err
	}
	switch {
	case errors.Is(err, domain.ErrInvalidTransition):
		return errx.NewConflict(CodeInvalidTransition, msgInvalidTransition).WithDetail(err.Error()).WithCause(err)
	case errors.Is(err, ports.ErrDuplicateNumber):
		return errx.NewConflict(CodeDuplicateNumber, msgDuplicateNumber).WithCause(err)
	case errors.Is(err, ports.ErrVersionConflict):
		return errx.NewConflict(CodeVersionConflict, msgVersionConflict).WithCause(err)
	case errors.Is(err, domain.ErrInvalidAmount), errors.Is(err, domain.ErrOverpayment),
		errors.Is(err, domain.ErrCurrencyMismatch), errors.Is(err, domain.ErrOverflow),
		errors.Is(err, domain.ErrNegativeResult):
		return errx.NewInvalid(CodeInvalidAmount, msgInvalidAmount).WithDetail(err.Error()).WithCause(err)
	case errors.Is(err, domain.ErrInvalidCurrency), errors.Is(err, domain.ErrNoLines),
		errors.Is(err, domain.ErrInvalidLine), errors.Is(err, domain.ErrInvalidDates),
		errors.Is(err, domain.ErrInvalidStatus), errors.Is(err, domain.ErrInvalidName),
		errors.Is(err, domain.ErrInvalidEmail):
		return errx.NewInvalid(CodeInvalidInput, msgInvalidInput).WithDetail(err.Error()).WithCause(err)
	}
	return errx.NewInternal(CodeInternal, msgInternal, err)
}

func invoiceNotFound() error  { return errx.NewNotFound(CodeInvoiceNotFound, "invoice not found") }
func customerNotFound() error { return errx.NewNotFound(CodeCustomerNotFound, "customer not found") }

func invalidInput(detail string) error {
	return errx.NewInvalid(CodeInvalidInput, msgInvalidInput).WithDetail(detail)
}
