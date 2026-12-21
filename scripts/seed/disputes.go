package main

import (
	"context"
	"fmt"
	"net/url"
)

const disputeReason = "Customer says the goods arrived damaged"

func init() { Register("disputes", 20, disputeStep) }

// disputeStep opens a dispute on INV-1042 for its whole amount and moves it to review.
func disputeStep(ctx context.Context, env *Env) error {
	const number = "INV-1042"
	inv, err := findInvoice(ctx, env, number)
	if err != nil {
		return fmt.Errorf("look up %s: %w", number, err)
	}
	var d struct {
		ID string `json:"id"`
	}
	open := fmt.Sprintf("%s/v1/invoices/%s/disputes", env.DisputeURL, url.PathEscape(inv.ID))
	body := map[string]any{"reason": disputeReason, "amount": inv.Total}
	if err := postKeyed(ctx, env.Dispute, open, "seed-dispute-open-"+number, body, &d); err != nil {
		if hasCode(err, "dispute.already_open") {
			env.Log.Info("dispute already open, nothing to do", "number", number)
			return nil
		}
		return fmt.Errorf("open dispute on %s: %w", number, err)
	}
	env.IDs["dispute:"+number] = d.ID
	review := fmt.Sprintf("%s/v1/disputes/%s/review", env.DisputeURL, url.PathEscape(d.ID))
	if err := postKeyed(ctx, env.Dispute, review, "seed-dispute-review-"+number, struct{}{}, nil); err != nil {
		return fmt.Errorf("start review of dispute %s: %w", d.ID, err)
	}
	env.Log.Info("seeded dispute", "number", number, "dispute", d.ID)
	return nil
}
