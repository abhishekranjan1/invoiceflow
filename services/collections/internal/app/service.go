// Package app holds the collections use cases: planning reminders for overdue invoices, running
// the due ones through the policy chain, and applying the notification result.
package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

// Metric names the use cases increase.
const (
	MetricSuppressed = "invoiceflow_reminders_suppressed_total" // label: reason
	MetricSent       = "invoiceflow_reminders_sent_total"
)

// Metrics is the one thing the use cases need from telemetry. The adapter that wires the real
// counters implements it; NoopMetrics is the default.
type Metrics interface {
	Inc(name string, labels map[string]string)
}

// NoopMetrics ignores every increment.
type NoopMetrics struct{}

// Inc implements Metrics.
func (NoopMetrics) Inc(string, map[string]string) {}

// Deps are the collaborators of the service. Metrics and Logger are optional.
type Deps struct {
	Plans    ports.PlanRepo // reads and leasing outside a unit of work
	UoW      ports.UnitOfWork
	Invoices policy.InvoiceLookup
	Policy   policy.ReminderPolicy // normally a *policy.Chain
	Clock    clock.Clock
	Metrics  Metrics
	Logger   *slog.Logger
}

// Options tune the runner. Zero values take the defaults noted.
type Options struct {
	Ladder          domain.Ladder // default domain.DefaultLadder() (1, 7, 14 days)
	BatchSize       int           // reminders leased per run; default 50
	LeaseFor        time.Duration // how long a runner holds a lease; default 5 minutes
	DeferRetryAfter time.Duration // wait before a deferred reminder is tried again; default 5 minutes
}

// Service is the collections application.
type Service struct {
	d   Deps
	opt Options
}

// New checks the dependencies and fills in defaults.
func New(d Deps, opt Options) (*Service, error) {
	if d.Plans == nil || d.UoW == nil || d.Invoices == nil || d.Policy == nil || d.Clock == nil {
		return nil, errors.New("collections: Plans, UoW, Invoices, Policy and Clock are required")
	}
	if d.Metrics == nil {
		d.Metrics = NoopMetrics{}
	}
	if d.Logger == nil {
		d.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opt.Ladder.Steps() == 0 {
		opt.Ladder = domain.DefaultLadder()
	}
	if opt.BatchSize <= 0 {
		opt.BatchSize = 50
	}
	if opt.LeaseFor <= 0 {
		opt.LeaseFor = 5 * time.Minute
	}
	if opt.DeferRetryAfter <= 0 {
		opt.DeferRetryAfter = 5 * time.Minute
	}
	return &Service{d: d, opt: opt}, nil
}

// ListForInvoice returns an invoice's reminders (the timeline).
func (s *Service) ListForInvoice(ctx context.Context, invoiceID string) ([]domain.Reminder, error) {
	return s.d.Plans.ListForInvoice(ctx, invoiceID)
}

// ListPlans returns plans, optionally only those with the given status.
func (s *Service) ListPlans(ctx context.Context, status domain.PlanStatus) ([]domain.Plan, error) {
	return s.d.Plans.ListPlans(ctx, status)
}

// Paging limits for ListReminders.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// ListRemindersInput filters and pages the reminder list; Limit 0 means DefaultLimit.
type ListRemindersInput struct {
	State domain.ReminderState // empty means any
	ports.Keyset
	Limit int
}

// ReminderPage is one page of reminders, latest due first. HasMore means a next page exists:
// build the cursor from the last item.
type ReminderPage struct {
	Items   []domain.Reminder
	HasMore bool
}

// ListReminders returns a page of reminders across invoices. The tenant comes from the context.
func (s *Service) ListReminders(ctx context.Context, in ListRemindersInput) (ReminderPage, error) {
	if _, err := requireTenant(ctx); err != nil {
		return ReminderPage{}, err
	}
	limit := in.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	rows, err := s.d.Plans.ListReminders(ctx, ports.ReminderFilter{State: in.State, Keyset: in.Keyset, Limit: limit + 1})
	if err != nil {
		return ReminderPage{}, err
	}
	more := len(rows) > limit // the extra look-ahead row says a next page exists
	if more {
		rows = rows[:limit]
	}
	return ReminderPage{Items: rows, HasMore: more}, nil
}

func requireTenant(ctx context.Context) (string, error) {
	t := reqctx.TenantID(ctx)
	if t == "" {
		return "", errx.NewInvalid("collections.tenant_required", "a tenant is required")
	}
	return t, nil
}
