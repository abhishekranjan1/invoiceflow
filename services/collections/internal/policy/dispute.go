package policy

import (
	"context"
	"fmt"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// DisputeState is the dispute service's state for an invoice, as the lookup reports it.
type DisputeState string

const (
	DisputeNone        DisputeState = "none"
	DisputeOpen        DisputeState = "open"
	DisputeUnderReview DisputeState = "under_review"
	DisputeResolved    DisputeState = "resolved"
)

// DisputeLookup is the port to the dispute service. The only adapter is an HTTP client; this
// service never reads the dispute database.
type DisputeLookup interface {
	// State returns the dispute state of one invoice (DisputeNone when it was never disputed).
	State(ctx context.Context, invoiceID string) (DisputeState, error)
}

// DisputePolicy holds back reminders for an invoice whose customer has an unresolved dispute.
// Nagging someone about money they are formally contesting is the thing finance asked to stop.
type DisputePolicy struct {
	lookup  DisputeLookup
	clock   Clock
	recheck time.Duration
}

// NewDisputePolicy builds the policy. recheck is how long a held-back reminder waits before it is
// judged again: that is how reminders resume once the dispute is resolved.
func NewDisputePolicy(lookup DisputeLookup, clock Clock, recheck time.Duration) *DisputePolicy {
	return &DisputePolicy{lookup: lookup, clock: clock, recheck: recheck}
}

// Evaluate suppresses with ReasonInvoiceDisputed while the dispute is open or under review, and
// allows otherwise (a resolved dispute leaves the balance owing, so the invoice is chased again).
// A failed lookup is an error, never a guess: the chain turns it into a Defer.
func (p *DisputePolicy) Evaluate(ctx context.Context, r domain.Reminder) (domain.Decision, error) {
	state, err := p.lookup.State(ctx, r.InvoiceID)
	if err != nil {
		return nil, fmt.Errorf("dispute: look up %s: %w", r.InvoiceID, err)
	}
	switch state {
	case DisputeOpen, DisputeUnderReview:
		return domain.Suppress{Reason: domain.ReasonInvoiceDisputed, ResumeAt: p.clock.Now().Add(p.recheck)}, nil
	}
	return domain.Allow{}, nil
}
