// Package fakes holds in-memory implementations of every notification port, for unit tests.
package fakes

import (
	"context"
	"sync"

	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
)

// Sent is one message the fake mailer accepted.
type Sent struct {
	Message domain.Message
	To      string
}

// Mailer records messages; set Err to make Send fail.
type Mailer struct {
	mu   sync.Mutex
	Err  error
	sent []Sent
}

func (m *Mailer) Send(_ context.Context, msg domain.Message, to string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Err != nil {
		return m.Err
	}
	m.sent = append(m.sent, Sent{Message: msg, To: to})
	return nil
}

// Sent returns a copy of the accepted messages.
func (m *Mailer) Sent() []Sent {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]Sent(nil), m.sent...)
}

// Deliveries is an in-memory DeliveryRepo.
type Deliveries struct {
	mu   sync.Mutex
	rows []ports.Delivery
}

func (r *Deliveries) Insert(_ context.Context, d ports.Delivery) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, d)
	return nil
}

// All returns a copy of the stored rows.
func (r *Deliveries) All() []ports.Delivery {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]ports.Delivery(nil), r.rows...)
}

// Processed is an in-memory ProcessedStore.
type Processed struct {
	mu  sync.Mutex
	ids map[string]bool
}

func (p *Processed) Seen(_ context.Context, id string) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ids[id], nil
}

func (p *Processed) Mark(_ context.Context, id string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ids == nil {
		p.ids = map[string]bool{}
	}
	p.ids[id] = true
	return nil
}

// Events is an in-memory EventRecorder.
type Events struct {
	mu        sync.Mutex
	delivered []ports.ReminderDelivered
	failed    []ports.ReminderFailed
}

func (e *Events) RecordDelivered(_ context.Context, ev ports.ReminderDelivered) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.delivered = append(e.delivered, ev)
	return nil
}

func (e *Events) RecordFailed(_ context.Context, ev ports.ReminderFailed) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failed = append(e.failed, ev)
	return nil
}

// Delivered returns the recorded reminder.delivered payloads.
func (e *Events) Delivered() []ports.ReminderDelivered {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]ports.ReminderDelivered(nil), e.delivered...)
}

// Failed returns the recorded reminder.failed payloads.
func (e *Events) Failed() []ports.ReminderFailed {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]ports.ReminderFailed(nil), e.failed...)
}

// UnitOfWork just runs fn; it counts calls so tests can prove work went through it.
type UnitOfWork struct {
	mu    sync.Mutex
	calls int
}

func (u *UnitOfWork) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	u.mu.Lock()
	u.calls++
	u.mu.Unlock()
	return fn(ctx)
}

// Calls is how many times Do ran.
func (u *UnitOfWork) Calls() int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls
}
