package domain

import (
	"errors"
	"fmt"
	"time"
)

// ErrPlanClosed is returned when a completed or cancelled plan is changed.
var ErrPlanClosed = errors.New("collections: plan is closed")

// PlanStatus is where a plan stands.
type PlanStatus string

const (
	PlanActive    PlanStatus = "active"
	PlanCompleted PlanStatus = "completed" // ladder exhausted: flag the invoice for a person
	PlanCancelled PlanStatus = "cancelled" // no longer owed
)

// Plan is the reminder schedule of one overdue invoice.
type Plan struct {
	ID           string
	TenantID     string
	InvoiceID    string
	OverdueSince time.Time // the invoice due date; the ladder counts from here
	NextStep     int       // the next step to send, 1-based; beyond the ladder once completed
	NextSendAt   time.Time // zero once completed
	Status       PlanStatus
}

// NewPlan creates the plan for an invoice and one scheduled Reminder per ladder step.
func NewPlan(id, tenantID, invoiceID string, overdueSince time.Time, l Ladder) (Plan, []Reminder, error) {
	if id == "" || invoiceID == "" {
		return Plan{}, nil, errors.New("collections: a plan needs an id and an invoice id")
	}
	if l.Steps() == 0 {
		return Plan{}, nil, errors.New("collections: a plan needs a ladder with at least one step")
	}
	reminders := make([]Reminder, 0, l.Steps())
	for step := 1; step <= l.Steps(); step++ {
		due, err := l.DueAt(overdueSince, step)
		if err != nil {
			return Plan{}, nil, err
		}
		reminders = append(reminders, Reminder{
			ID: ReminderID(id, step), TenantID: tenantID, PlanID: id, InvoiceID: invoiceID,
			Step: step, DueAt: due, State: ReminderScheduled,
		})
	}
	p := Plan{
		ID: id, TenantID: tenantID, InvoiceID: invoiceID, OverdueSince: overdueSince,
		NextStep: 1, NextSendAt: reminders[0].DueAt, Status: PlanActive,
	}
	return p, reminders, nil
}

// Advance moves to the next ladder step once the current one is finished. After the last step
// the plan is completed.
func (p *Plan) Advance(l Ladder) error {
	if p.Status != PlanActive {
		return fmt.Errorf("%w: %s", ErrPlanClosed, p.Status)
	}
	p.NextStep++
	if p.NextStep > l.Steps() {
		p.Status = PlanCompleted
		p.NextSendAt = time.Time{}
		return nil
	}
	due, err := l.DueAt(p.OverdueSince, p.NextStep)
	if err != nil {
		return err
	}
	p.NextSendAt = due
	return nil
}

// Cancel stops an active plan, for example when the invoice is settled.
func (p *Plan) Cancel() error {
	if p.Status != PlanActive {
		return fmt.Errorf("%w: %s", ErrPlanClosed, p.Status)
	}
	p.Status = PlanCancelled
	p.NextSendAt = time.Time{}
	return nil
}
