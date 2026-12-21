package app

import (
	"errors"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

// Stable error codes clients and tests can rely on.
const (
	CodeNotFound          = "dispute.not_found"
	CodeAlreadyOpen       = "dispute.already_open"
	CodeInvalidTransition = "dispute.invalid_transition"
	CodeAlreadyResolved   = "dispute.already_resolved"
	CodeInvalidInput      = "dispute.invalid_input"
	CodeVersionConflict   = "dispute.version_conflict"
	CodeInternal          = "dispute.internal"
)

func errNotFound() *errx.AppError { return errx.NewNotFound(CodeNotFound, "dispute not found") }

func errAlreadyOpen() *errx.AppError {
	return errx.NewConflict(CodeAlreadyOpen, "this invoice already has an active dispute")
}

// mapErr turns domain and port errors into errx values; errx values pass through unchanged.
// The original error is kept as the cause for logs.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if _, ok := errx.As(err); ok {
		return err
	}
	switch {
	case errors.Is(err, ports.ErrNotFound):
		return errNotFound().WithCause(err)
	case errors.Is(err, ports.ErrActiveExists):
		return errAlreadyOpen().WithCause(err)
	case errors.Is(err, ports.ErrVersionConflict):
		return errx.NewConflict(CodeVersionConflict, "the dispute was changed, reload and try again").WithCause(err)
	case errors.Is(err, domain.ErrInvalidTransition):
		return errx.NewConflict(CodeInvalidTransition, "that step is not allowed from the dispute's current state").WithCause(err)
	case errors.Is(err, domain.ErrAlreadyResolved):
		return errx.NewConflict(CodeAlreadyResolved, "the dispute is already resolved").WithCause(err)
	case errors.Is(err, domain.ErrIDRequired),
		errors.Is(err, domain.ErrInvoiceRequired),
		errors.Is(err, domain.ErrReasonRequired),
		errors.Is(err, domain.ErrActorRequired),
		errors.Is(err, domain.ErrAmountInvalid),
		errors.Is(err, domain.ErrNoteEmpty),
		errors.Is(err, domain.ErrOutcomeInvalid),
		errors.Is(err, domain.ErrCreditRequired),
		errors.Is(err, domain.ErrCreditNotAllowed),
		errors.Is(err, domain.ErrCreditInvalid),
		errors.Is(err, domain.ErrCurrencyMismatch),
		errors.Is(err, domain.ErrCreditExceedsAmount):
		return errx.NewInvalid(CodeInvalidInput, err.Error()).WithCause(err)
	default:
		return errx.NewInternal(CodeInternal, "internal error", err)
	}
}
