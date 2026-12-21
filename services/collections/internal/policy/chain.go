package policy

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// Chain runs its policies in order and stops at the first decision that is not Allow. It is a
// ReminderPolicy itself, so chains nest. An empty chain allows.
type Chain struct {
	policies []ReminderPolicy
	observe  func(ctx context.Context, p ReminderPolicy, err error)
}

// NewChain builds a chain that runs the policies in the order given.
func NewChain(policies ...ReminderPolicy) *Chain {
	return &Chain{policies: append([]ReminderPolicy(nil), policies...)}
}

// ObserveErrors sets a callback for policy errors, so the caller can log and count them. The
// chain's answer does not depend on it. It returns the chain for chaining at construction.
func (c *Chain) ObserveErrors(fn func(ctx context.Context, p ReminderPolicy, err error)) *Chain {
	c.observe = fn
	return c
}

// Evaluate returns the first non-Allow decision, or Allow when every policy allows. When a policy
// fails (or returns no decision) the chain returns Defer and stops, so a failure is never a send.
// The error result is always nil: the failure is carried by the Defer decision.
func (c *Chain) Evaluate(ctx context.Context, r domain.Reminder) (domain.Decision, error) {
	for _, p := range c.policies {
		d, err := p.Evaluate(ctx, r)
		if err != nil || d == nil {
			if err != nil && c.observe != nil {
				c.observe(ctx, p, err)
			}
			return domain.Defer{Reason: domain.ReasonPolicyError}, nil
		}
		if !domain.IsAllow(d) {
			return d, nil
		}
	}
	return domain.Allow{}, nil
}
