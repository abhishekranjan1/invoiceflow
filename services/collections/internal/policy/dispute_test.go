package policy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

type stubDisputes struct {
	state DisputeState
	err   error
}

func (s stubDisputes) State(context.Context, string) (DisputeState, error) { return s.state, s.err }

func TestDisputePolicy(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		state    DisputeState
		suppress bool
	}{
		{DisputeNone, false},
		{DisputeOpen, true},
		{DisputeUnderReview, true},
		{DisputeResolved, false},
	}
	for _, c := range cases {
		t.Run(string(c.state), func(t *testing.T) {
			p := NewDisputePolicy(stubDisputes{state: c.state}, stubClock{now}, time.Hour)
			d, err := p.Evaluate(context.Background(), domain.Reminder{InvoiceID: "inv1"})
			if err != nil {
				t.Fatal(err)
			}
			s, isSuppress := d.(domain.Suppress)
			if isSuppress != c.suppress {
				t.Fatalf("decision %#v, suppress want %v", d, c.suppress)
			}
			if c.suppress && (s.Reason != domain.ReasonInvoiceDisputed || !s.ResumeAt.Equal(now.Add(time.Hour))) {
				t.Fatalf("suppress %#v, want reason invoice_disputed resuming in one hour", s)
			}
		})
	}
}

func TestDisputePolicyLookupFailureIsAnError(t *testing.T) {
	p := NewDisputePolicy(stubDisputes{err: errors.New("down")}, stubClock{time.Now()}, time.Hour)
	d, err := p.Evaluate(context.Background(), domain.Reminder{InvoiceID: "inv1"})
	if err == nil || d != nil {
		t.Fatalf("got (%#v, %v), want an error and no decision", d, err)
	}
}
