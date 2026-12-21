package policy

import (
	"context"
	"fmt"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// InvoiceStillOwedPolicy stops a reminder for an invoice that no longer owes money. It reads the
// invoice's own status and balance only.
type InvoiceStillOwedPolicy struct {
	lookup InvoiceLookup
}

// NewInvoiceStillOwedPolicy builds the policy over the invoice lookup port.
func NewInvoiceStillOwedPolicy(lookup InvoiceLookup) *InvoiceStillOwedPolicy {
	return &InvoiceStillOwedPolicy{lookup: lookup}
}

// Evaluate suppresses with ReasonInvoiceSettled when the invoice is paid or void or has nothing
// left to pay. A failed lookup is an error, never a guess.
func (p *InvoiceStillOwedPolicy) Evaluate(ctx context.Context, r domain.Reminder) (domain.Decision, error) {
	inv, err := p.lookup.Get(ctx, r.InvoiceID)
	if err != nil {
		return nil, fmt.Errorf("invoice still owed: look up %s: %w", r.InvoiceID, err)
	}
	balance := inv.Balance
	if inv.Status == InvoicePaid || inv.Status == InvoiceVoid || balance.Amount <= 0 {
		return domain.Suppress{Reason: domain.ReasonInvoiceSettled}, nil
	}
	return domain.Allow{}, nil
}
