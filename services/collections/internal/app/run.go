package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

// RunCounts is how many reminders ended in each outcome in one RunDue.
type RunCounts struct {
	Leased     int
	Allowed    int
	Suppressed int
	Deferred   int
	Superseded int // lower steps skipped because a higher step of the same plan was due too
}

// RunDue leases the due reminders and judges each one with the policy chain, now.
//
//	Allow    -> in one unit of work: record the send command, mark the reminder sending, and move
//	            the plan on. If the invoice cannot be read for the command, it is a Defer.
//	Suppress -> mark the reminder suppressed with the reason; a ResumeAt makes it due again then.
//	            ReasonInvoiceSettled also cancels the plan. The suppressed counter is increased.
//	Defer    -> clear the lease and set the next try to now + DeferRetryAfter; attempts + 1.
//
// A policy error, a missing decision or an unknown decision is a Defer: it never sends. A reminder
// that fails to save keeps its lease and is retried after the lease expires; the others go on and
// the errors come back joined, with the counts so far.
func (s *Service) RunDue(ctx context.Context) (RunCounts, error) {
	if _, err := requireTenant(ctx); err != nil {
		return RunCounts{}, err
	}
	now := s.d.Clock.Now()
	leased, err := s.d.Plans.LeaseDue(ctx, now, s.opt.BatchSize, s.opt.LeaseFor)
	if err != nil {
		return RunCounts{}, fmt.Errorf("run due: lease: %w", err)
	}
	counts := RunCounts{Leased: len(leased)}
	var errs []error
	// Only the highest due step of a plan is judged; the lower ones are superseded, so an invoice
	// that is already far overdue gets one reminder instead of one per missed step.
	highest := map[string]int{}
	for _, r := range leased {
		if r.Step > highest[r.PlanID] {
			highest[r.PlanID] = r.Step
		}
	}
	for _, r := range leased {
		var kind domain.DecisionKind
		var err error
		if r.Step < highest[r.PlanID] {
			err = s.supersede(ctx, r)
			kind = kindSuperseded
		} else {
			kind, err = s.process(ctx, now, r)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("reminder %s: %w", r.ID, err))
			continue
		}
		switch kind {
		case domain.KindAllow:
			counts.Allowed++
		case kindSuperseded:
			counts.Superseded++
		case domain.KindSuppress:
			counts.Suppressed++
		default:
			counts.Deferred++
		}
	}
	return counts, errors.Join(errs...)
}

func (s *Service) process(ctx context.Context, now time.Time, r domain.Reminder) (domain.DecisionKind, error) {
	if r.State == domain.ReminderSuppressed { // leased because its ResumeAt has passed
		if err := r.Resume(r.ResumeAt); err != nil {
			return "", err
		}
	}
	d, err := s.d.Policy.Evaluate(ctx, r)
	if err != nil {
		s.d.Logger.WarnContext(ctx, "reminder policy failed; deferring", "reminder", r.ID, "error", err)
		d = domain.Defer{Reason: domain.ReasonPolicyError}
	}
	switch v := d.(type) {
	case domain.Allow:
		return s.allow(ctx, now, r)
	case domain.Suppress:
		if v.Reason == "" { // a policy bug; do not park it with no reason
			s.d.Logger.WarnContext(ctx, "reminder policy suppressed without a reason; deferring", "reminder", r.ID)
			return s.deferLater(ctx, now, r)
		}
		return s.suppress(ctx, r, v)
	default: // Defer, nil, or a decision type this switch does not know
		return s.deferLater(ctx, now, r)
	}
}

func (s *Service) allow(ctx context.Context, now time.Time, r domain.Reminder) (domain.DecisionKind, error) {
	inv, err := s.d.Invoices.Get(ctx, r.InvoiceID)
	if err != nil { // cannot fill the command: do not send
		s.d.Logger.WarnContext(ctx, "invoice lookup failed at send time; deferring", "reminder", r.ID, "error", err)
		return s.deferLater(ctx, now, r)
	}
	next := r
	if err := next.MarkSending(); err != nil {
		return "", err
	}
	cmd := ports.SendReminderCommand{
		CommandID: CommandID(r), InvoiceID: inv.ID, InvoiceNumber: inv.Number,
		CustomerID: inv.CustomerID, CustomerName: inv.CustomerName, CustomerEmail: inv.CustomerEmail,
		Step: r.Step, AmountDue: inv.Balance.Amount, Currency: inv.Balance.Currency,
		DueDate: inv.DueDate, DaysOverdue: daysOverdue(now, inv.DueDate),
	}
	err = s.d.UoW.Do(ctx, func(ctx context.Context, tx ports.Repos) error {
		if err := tx.Events.RecordSend(ctx, cmd); err != nil {
			return err
		}
		if err := tx.Plans.Save(ctx, next); err != nil {
			return err
		}
		plan, err := tx.Plans.GetPlan(ctx, r.PlanID)
		if err != nil {
			return err
		}
		// Move the plan past the step that went out (lower steps were superseded or are behind it).
		if plan.Status != domain.PlanActive || plan.NextStep > r.Step {
			return nil
		}
		for plan.Status == domain.PlanActive && plan.NextStep <= r.Step {
			if err := plan.Advance(s.opt.Ladder); err != nil {
				return err
			}
		}
		return tx.Plans.SavePlan(ctx, plan)
	})
	if err != nil {
		return "", err
	}
	return domain.KindAllow, nil
}

// kindSuperseded is an internal outcome kind for the counts; it is not a policy decision.
const kindSuperseded domain.DecisionKind = "superseded"

// supersede parks a lower step with ReasonSuperseded. No policy runs and no counter is increased.
func (s *Service) supersede(ctx context.Context, r domain.Reminder) error {
	next := r
	if next.State == domain.ReminderSuppressed { // leased because its ResumeAt has passed
		if err := next.Resume(next.ResumeAt); err != nil {
			return err
		}
	}
	if err := next.Suppress(domain.ReasonSuperseded, time.Time{}); err != nil {
		return err
	}
	return s.d.UoW.Do(ctx, func(ctx context.Context, tx ports.Repos) error { return tx.Plans.Save(ctx, next) })
}

func (s *Service) suppress(ctx context.Context, r domain.Reminder, v domain.Suppress) (domain.DecisionKind, error) {
	next := r
	if err := next.Suppress(v.Reason, v.ResumeAt); err != nil {
		return "", err
	}
	err := s.d.UoW.Do(ctx, func(ctx context.Context, tx ports.Repos) error {
		if err := tx.Plans.Save(ctx, next); err != nil {
			return err
		}
		if v.Reason != domain.ReasonInvoiceSettled {
			return nil
		}
		plan, err := tx.Plans.GetPlan(ctx, r.PlanID)
		if err != nil {
			return err
		}
		if plan.Status != domain.PlanActive {
			return nil
		}
		if err := plan.Cancel(); err != nil {
			return err
		}
		return tx.Plans.SavePlan(ctx, plan)
	})
	if err != nil {
		return "", err
	}
	s.d.Metrics.Inc(MetricSuppressed, map[string]string{"reason": v.Reason})
	return domain.KindSuppress, nil
}

func (s *Service) deferLater(ctx context.Context, now time.Time, r domain.Reminder) (domain.DecisionKind, error) {
	next := r
	if err := next.Defer(now.Add(s.opt.DeferRetryAfter)); err != nil {
		return "", err
	}
	err := s.d.UoW.Do(ctx, func(ctx context.Context, tx ports.Repos) error { return tx.Plans.Save(ctx, next) })
	if err != nil {
		return "", err
	}
	return domain.KindDefer, nil
}

// CommandID is the idempotency key of a reminder's send command. It depends only on the reminder
// and how many times it was deferred, so a retried run of the same attempt reuses it and the
// notification service sends once.
func CommandID(r domain.Reminder) string { return fmt.Sprintf("%s_a%d", r.ID, r.Attempts) }

func daysOverdue(now, due time.Time) int {
	if d := int(now.Sub(due) / (24 * time.Hour)); d > 0 {
		return d
	}
	return 0
}

// ReminderResult is the notification service's answer for one send.
type ReminderResult struct {
	ReminderID string
	Delivered  bool // false means the send failed
}

// HandleResult marks a sending reminder sent (Delivered) or failed. The same result delivered
// again is accepted and changes nothing; a different result for a reminder already final, or a
// result for a reminder that is not sending, is a Conflict. An unknown reminder is NotFound.
func (s *Service) HandleResult(ctx context.Context, res ReminderResult) error {
	if _, err := requireTenant(ctx); err != nil {
		return err
	}
	r, err := s.d.Plans.GetReminder(ctx, res.ReminderID)
	if err != nil {
		return err
	}
	want := domain.ReminderFailed
	if res.Delivered {
		want = domain.ReminderSent
	}
	if r.State == want {
		return nil
	}
	if res.Delivered {
		err = r.MarkSent()
	} else {
		err = r.MarkFailed()
	}
	if err != nil {
		return errx.NewConflict("reminder.invalid_state", "the reminder is not waiting for a result").WithCause(err)
	}
	if err := s.d.UoW.Do(ctx, func(ctx context.Context, tx ports.Repos) error { return tx.Plans.Save(ctx, r) }); err != nil {
		return err
	}
	if res.Delivered {
		s.d.Metrics.Inc(MetricSent, nil)
	}
	return nil
}
