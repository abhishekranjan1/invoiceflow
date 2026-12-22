// Package fakes holds in-memory implementations of the collections ports for tests. They are
// small stand-ins for Postgres and the outbox, not fake services: the logic under test is real.
package fakes

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

// Memory implements ports.PlanRepo, ports.EventRecorder and ports.UnitOfWork over maps. Do keeps a
// snapshot and restores it when the function fails, like a rolled-back transaction. Tenants are
// not modelled: one Memory is one tenant.
type Memory struct {
	txMu sync.Mutex // one unit of work at a time
	mu   sync.Mutex // guards the maps

	plans     map[string]domain.Plan
	reminders map[string]domain.Reminder
	planOrder []string
	sent      []ports.SendReminderCommand

	// FailSave, when set, makes Save return it (to test rollback).
	FailSave error
}

// NewMemory returns an empty store.
func NewMemory() *Memory {
	return &Memory{plans: map[string]domain.Plan{}, reminders: map[string]domain.Reminder{}}
}

var (
	_ ports.PlanRepo      = (*Memory)(nil)
	_ ports.EventRecorder = (*Memory)(nil)
	_ ports.UnitOfWork    = (*Memory)(nil)
)

// Do runs fn with the store as both repositories and rolls back on error.
func (m *Memory) Do(ctx context.Context, fn func(ctx context.Context, r ports.Repos) error) error {
	m.txMu.Lock()
	defer m.txMu.Unlock()
	m.mu.Lock()
	plans, reminders := clonePlans(m.plans), cloneReminders(m.reminders)
	order, sent := append([]string(nil), m.planOrder...), append([]ports.SendReminderCommand(nil), m.sent...)
	m.mu.Unlock()
	if err := fn(ctx, ports.Repos{Plans: m, Events: m}); err != nil {
		m.mu.Lock()
		m.plans, m.reminders, m.planOrder, m.sent = plans, reminders, order, sent
		m.mu.Unlock()
		return err
	}
	return nil
}

func clonePlans(in map[string]domain.Plan) map[string]domain.Plan {
	out := make(map[string]domain.Plan, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneReminders(in map[string]domain.Reminder) map[string]domain.Reminder {
	out := make(map[string]domain.Reminder, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// UpsertPlan implements ports.PlanRepo.
func (m *Memory) UpsertPlan(_ context.Context, plan domain.Plan, reminders []domain.Reminder) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, p := range m.plans {
		if p.InvoiceID == plan.InvoiceID {
			return false, nil
		}
	}
	m.plans[plan.ID] = plan
	m.planOrder = append(m.planOrder, plan.ID)
	for _, r := range reminders {
		m.reminders[r.ID] = r
	}
	return true, nil
}

// LeaseDue implements ports.PlanRepo.
func (m *Memory) LeaseDue(_ context.Context, now time.Time, limit int, leaseFor time.Duration) ([]domain.Reminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var due []domain.Reminder
	for _, r := range m.reminders {
		if !r.LeaseUntil.IsZero() && r.LeaseUntil.After(now) {
			continue
		}
		switch {
		case r.State == domain.ReminderScheduled && !r.DueAt.After(now):
		case r.State == domain.ReminderSuppressed && !r.ResumeAt.IsZero() && !r.ResumeAt.After(now):
		default:
			continue
		}
		due = append(due, r)
	}
	sort.Slice(due, func(i, j int) bool {
		a, b := dueTime(due[i]), dueTime(due[j])
		if !a.Equal(b) {
			return a.Before(b)
		}
		return due[i].ID < due[j].ID
	})
	if limit > 0 && len(due) > limit {
		due = due[:limit]
	}
	for i := range due {
		due[i].LeaseUntil = now.Add(leaseFor)
		m.reminders[due[i].ID] = due[i]
	}
	return due, nil
}

func dueTime(r domain.Reminder) time.Time {
	if r.State == domain.ReminderSuppressed {
		return r.ResumeAt
	}
	return r.DueAt
}

// Save implements ports.PlanRepo.
func (m *Memory) Save(_ context.Context, r domain.Reminder) error {
	if m.FailSave != nil {
		return m.FailSave
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reminders[r.ID] = r
	return nil
}

// GetReminder implements ports.PlanRepo.
func (m *Memory) GetReminder(_ context.Context, id string) (domain.Reminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reminders[id]
	if !ok {
		return domain.Reminder{}, errx.NewNotFound("reminder.not_found", "reminder not found")
	}
	return r, nil
}

// GetPlan implements ports.PlanRepo.
func (m *Memory) GetPlan(_ context.Context, id string) (domain.Plan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.plans[id]
	if !ok {
		return domain.Plan{}, errx.NewNotFound("plan.not_found", "plan not found")
	}
	return p, nil
}

// SavePlan implements ports.PlanRepo.
func (m *Memory) SavePlan(_ context.Context, p domain.Plan) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.plans[p.ID] = p
	return nil
}

// ListForInvoice implements ports.PlanRepo.
func (m *Memory) ListForInvoice(_ context.Context, invoiceID string) ([]domain.Reminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Reminder
	for _, r := range m.reminders {
		if r.InvoiceID == invoiceID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Step < out[j].Step })
	return out, nil
}

// ListPlans implements ports.PlanRepo.
func (m *Memory) ListPlans(_ context.Context, status domain.PlanStatus) ([]domain.Plan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Plan
	for _, id := range m.planOrder {
		if p := m.plans[id]; status == "" || p.Status == status {
			out = append(out, p)
		}
	}
	return out, nil
}

// ListReminders implements ports.PlanRepo: latest due first, then id descending, after the keyset.
func (m *Memory) ListReminders(_ context.Context, f ports.ReminderFilter) ([]domain.Reminder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Reminder
	for _, r := range m.reminders {
		if f.State != "" && r.State != f.State {
			continue
		}
		if f.IsSet() && !(r.DueAt.Before(f.BeforeDueAt) || (r.DueAt.Equal(f.BeforeDueAt) && r.ID < f.BeforeID)) {
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].DueAt.Equal(out[j].DueAt) {
			return out[i].DueAt.After(out[j].DueAt)
		}
		return out[i].ID > out[j].ID
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

// RecordSend implements ports.EventRecorder.
func (m *Memory) RecordSend(_ context.Context, cmd ports.SendReminderCommand) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, cmd)
	return nil
}

// Sent returns the commands recorded so far, in order.
func (m *Memory) Sent() []ports.SendReminderCommand {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]ports.SendReminderCommand(nil), m.sent...)
}

// Invoices is an in-memory policy.InvoiceLookup.
type Invoices struct {
	mu      sync.Mutex
	byID    map[string]policy.InvoiceInfo
	GetErr  error // returned by Get when set
	ListErr error // returned by ListOverdue when set
}

var _ policy.InvoiceLookup = (*Invoices)(nil)

// NewInvoices returns a lookup holding the given invoices.
func NewInvoices(infos ...policy.InvoiceInfo) *Invoices {
	i := &Invoices{byID: map[string]policy.InvoiceInfo{}}
	for _, in := range infos {
		i.byID[in.ID] = in
	}
	return i
}

// Put adds or replaces an invoice.
func (i *Invoices) Put(in policy.InvoiceInfo) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.byID[in.ID] = in
}

// Get implements policy.InvoiceLookup.
func (i *Invoices) Get(_ context.Context, id string) (policy.InvoiceInfo, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.GetErr != nil {
		return policy.InvoiceInfo{}, i.GetErr
	}
	in, ok := i.byID[id]
	if !ok {
		return policy.InvoiceInfo{}, errx.NewNotFound("invoice.not_found", "invoice not found")
	}
	return in, nil
}

// ListOverdue implements policy.InvoiceLookup: invoices due before asOf whose status is open or
// partially paid, in id order. It does not look at the balance, so tests can model a lookup that
// returns a stale row.
func (i *Invoices) ListOverdue(_ context.Context, asOf time.Time) ([]policy.InvoiceInfo, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.ListErr != nil {
		return nil, i.ListErr
	}
	var out []policy.InvoiceInfo
	for _, in := range i.byID {
		if in.DueDate.Before(asOf) && (in.Status == policy.InvoiceOpen || in.Status == policy.InvoicePartiallyPaid) {
			out = append(out, in)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID < out[b].ID })
	return out, nil
}
