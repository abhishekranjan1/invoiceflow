package app

import (
	"context"
	"log/slog"

	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/ports"
)

// Dispute outcomes the invoice service understands (the values of dispute.resolved.v1).
const (
	OutcomeUpheld   = "upheld"
	OutcomeRejected = "rejected"
	OutcomeSettled  = "settled"
)

// DisputeResolution is what the invoice service needs from a dispute.resolved event. Credit is
// set for settled, Amount (the whole disputed amount) for every outcome.
type DisputeResolution struct {
	InvoiceID string
	DisputeID string
	Outcome   string
	Credit    *domain.Money
	Amount    *domain.Money
}

// CreditResult says what ApplyDisputeResolution did to the invoice.
type CreditResult struct {
	Applied bool
	Credit  domain.Credit // the recorded (possibly clamped) credit when Applied
}

// ApplyDisputeResolution credits the invoice for a resolved dispute: settled credits the agreed
// credit, upheld the whole disputed amount, rejected nothing. It is safe to call twice for the
// same dispute (the second call changes nothing) and never over-credits.
func (s *Service) ApplyDisputeResolution(ctx context.Context, in DisputeResolution) (CreditResult, error) {
	var amount *domain.Money
	switch in.Outcome {
	case OutcomeRejected:
		return CreditResult{}, nil
	case OutcomeSettled:
		amount = in.Credit
	case OutcomeUpheld:
		amount = in.Amount
	default:
		return CreditResult{}, invalidInput("unknown dispute outcome " + in.Outcome)
	}
	if amount == nil {
		return CreditResult{}, invalidInput("a " + in.Outcome + " dispute needs an amount to credit")
	}
	var res CreditResult
	err := s.d.UoW.Do(ctx, func(ctx context.Context) error {
		inv, err := s.d.Invoices.Get(ctx, in.InvoiceID)
		if err != nil {
			return mapMissing(err, invoiceNotFound)
		}
		c, applied, err := inv.ApplyCredit(s.d.IDs.New(ports.PrefixCredit), in.DisputeID, in.Outcome, *amount, s.d.Clock.Now())
		if err != nil {
			return err
		}
		if !applied {
			slog.InfoContext(ctx, "dispute credit skipped", "invoice_id", in.InvoiceID, "dispute_id", in.DisputeID,
				"outcome", in.Outcome, "status", string(inv.Status))
			return nil
		}
		if err := s.d.Invoices.Save(ctx, inv); err != nil {
			return err
		}
		res = CreditResult{Applied: true, Credit: c}
		return nil
	})
	if err != nil {
		return CreditResult{}, MapError(err)
	}
	return res, nil
}
