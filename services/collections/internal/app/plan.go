package app

import (
	"context"
	"fmt"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

// PlanResult says what PlanOverdue did.
type PlanResult struct {
	Planned int // invoices that got a new plan
	Skipped int // invoices that already had a plan, or are not owed
}

// PlanID is the plan id of an invoice. It is derived, so planning twice finds the same plan.
func PlanID(invoiceID string) string { return "plan_" + invoiceID }

// PlanOverdue asks the invoice service for overdue invoices and gives each one that has no plan a
// plan with one scheduled reminder per ladder step. An invoice that already has a plan is left
// alone. The first error stops the run; plans already created stay.
func (s *Service) PlanOverdue(ctx context.Context) (PlanResult, error) {
	tenant, err := requireTenant(ctx)
	if err != nil {
		return PlanResult{}, err
	}
	invoices, err := s.d.Invoices.ListOverdue(ctx, s.d.Clock.Now())
	if err != nil {
		return PlanResult{}, fmt.Errorf("plan overdue: list overdue invoices: %w", err)
	}
	var res PlanResult
	for _, inv := range invoices {
		if !owed(inv) {
			res.Skipped++
			continue
		}
		plan, reminders, err := domain.NewPlan(PlanID(inv.ID), tenant, inv.ID, inv.DueDate, s.opt.Ladder)
		if err != nil {
			return res, fmt.Errorf("plan overdue: invoice %s: %w", inv.ID, err)
		}
		var created bool
		err = s.d.UoW.Do(ctx, func(ctx context.Context, r ports.Repos) error {
			var e error
			created, e = r.Plans.UpsertPlan(ctx, plan, reminders)
			return e
		})
		if err != nil {
			return res, fmt.Errorf("plan overdue: invoice %s: %w", inv.ID, err)
		}
		if created {
			res.Planned++
		} else {
			res.Skipped++
		}
	}
	return res, nil
}

// owed is the same test the invoice-still-owed policy applies: a reminder only makes sense for an
// invoice that is neither paid nor void and has a balance.
func owed(inv policy.InvoiceInfo) bool {
	return inv.Status != policy.InvoicePaid && inv.Status != policy.InvoiceVoid && inv.Balance.Amount > 0
}
