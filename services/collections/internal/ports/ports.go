// Package ports holds the interfaces the collections use cases need from the outside world. The
// adapters (Postgres, the event bus) implement them; the fakes in app/fakes implement them in
// memory for tests.
package ports

import (
	"context"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// PlanRepo stores plans and reminders. Every method is scoped to the tenant in the context.
type PlanRepo interface {
	// UpsertPlan stores a new plan and its reminders. When the invoice already has a plan it
	// changes nothing and returns created=false, so planning twice never duplicates.
	UpsertPlan(ctx context.Context, plan domain.Plan, reminders []domain.Reminder) (created bool, err error)
	// LeaseDue takes up to limit due reminders in due order and marks each leased until
	// now+leaseFor, so another replica skips them. Due means: scheduled with DueAt <= now, or
	// suppressed with a ResumeAt that is not zero and <= now; in both cases not leased at now.
	LeaseDue(ctx context.Context, now time.Time, limit int, leaseFor time.Duration) ([]domain.Reminder, error)
	// Save writes a reminder's state.
	Save(ctx context.Context, r domain.Reminder) error
	// GetReminder returns one reminder; errx NotFound "reminder.not_found" when absent.
	GetReminder(ctx context.Context, reminderID string) (domain.Reminder, error)
	// GetPlan returns one plan; errx NotFound "plan.not_found" when absent.
	GetPlan(ctx context.Context, planID string) (domain.Plan, error)
	// SavePlan writes a plan's progress.
	SavePlan(ctx context.Context, p domain.Plan) error
	// ListForInvoice returns an invoice's reminders in step order.
	ListForInvoice(ctx context.Context, invoiceID string) ([]domain.Reminder, error)
	// ListPlans returns plans, in creation order; an empty status means all.
	ListPlans(ctx context.Context, status domain.PlanStatus) ([]domain.Plan, error)
}

// SendReminderCommand is what the notification service is asked to send. CommandID is the
// notification service's idempotency key.
type SendReminderCommand struct {
	CommandID     string
	InvoiceID     string
	InvoiceNumber string
	CustomerID    string
	CustomerName  string
	CustomerEmail string // empty when the invoice service gave none
	Step          int
	AmountDue     int64  // whole minor units
	Currency      string // ISO 4217; travels with AmountDue
	DueDate       time.Time
	DaysOverdue   int
}

// EventRecorder records outgoing messages. It is only used inside UnitOfWork.Do, so the command
// commits or rolls back together with the reminder's state.
type EventRecorder interface {
	RecordSend(ctx context.Context, cmd SendReminderCommand) error
}

// Repos is what a unit of work hands to its function.
type Repos struct {
	Plans  PlanRepo
	Events EventRecorder
}

// UnitOfWork runs fn in one transaction: all its writes commit, or none do when fn errors.
type UnitOfWork interface {
	Do(ctx context.Context, fn func(ctx context.Context, r Repos) error) error
}
