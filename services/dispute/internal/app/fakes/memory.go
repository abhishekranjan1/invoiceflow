// Package fakes implements every dispute port in memory, for tests that must not touch Postgres.
package fakes

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

// Memory is one in-memory store that is also the repo, audit log, event recorder, unit of work and
// id generator. Do snapshots the state and restores it when the function fails, like a rollback.
type Memory struct {
	mu       sync.Mutex
	disputes map[string]*domain.Dispute // key: tenant + "/" + id
	order    []string                   // keys in insertion order, to find the latest dispute
	audit    []ports.AuditEntry
	events   []domain.Event
	seq      int

	// FailAuditWith, when set, makes Append fail (to test rollback).
	FailAuditWith error
	// FailEventsWith, when set, makes Record fail (to test rollback).
	FailEventsWith error
}

var (
	_ ports.DisputeRepo   = (*Memory)(nil)
	_ ports.AuditLog      = (*Memory)(nil)
	_ ports.EventRecorder = (*Memory)(nil)
	_ ports.UnitOfWork    = (*Memory)(nil)
	_ ports.IDGenerator   = (*Memory)(nil)
)

// NewMemory returns an empty store.
func NewMemory() *Memory { return &Memory{disputes: map[string]*domain.Dispute{}} }

func key(tenant, id string) string { return tenant + "/" + id }

func clone(d *domain.Dispute) *domain.Dispute {
	c := *d
	c.Notes = append([]domain.Note{}, d.Notes...)
	if d.Credit != nil {
		cr := *d.Credit
		c.Credit = &cr
	}
	if d.ResolvedAt != nil {
		t := *d.ResolvedAt
		c.ResolvedAt = &t
	}
	return &c
}

// Get implements ports.DisputeRepo.
func (m *Memory) Get(_ context.Context, tenantID, id string) (*domain.Dispute, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.disputes[key(tenantID, id)]
	if !ok {
		return nil, ports.ErrNotFound
	}
	return clone(d), nil
}

// ActiveByInvoice implements ports.DisputeRepo.
func (m *Memory) ActiveByInvoice(_ context.Context, tenantID, invoiceID string) (*domain.Dispute, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range m.order {
		d := m.disputes[k]
		if d.TenantID == tenantID && d.InvoiceID == invoiceID && d.IsActive() {
			return clone(d), nil
		}
	}
	return nil, ports.ErrNotFound
}

// LatestByInvoice implements ports.DisputeRepo.
func (m *Memory) LatestByInvoice(_ context.Context, tenantID, invoiceID string) (*domain.Dispute, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var best *domain.Dispute
	for _, k := range m.order {
		d := m.disputes[k]
		if d.TenantID == tenantID && d.InvoiceID == invoiceID && (best == nil || !d.CreatedAt.Before(best.CreatedAt)) {
			best = d
		}
	}
	if best == nil {
		return nil, ports.ErrNotFound
	}
	return clone(best), nil
}

// List implements ports.DisputeRepo: newest first by (created_at, id), after the keyset.
func (m *Memory) List(_ context.Context, tenantID string, f ports.ListFilter) ([]*domain.Dispute, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*domain.Dispute
	for _, k := range m.order {
		d := m.disputes[k]
		if d.TenantID != tenantID || (f.State != "" && d.State != f.State) {
			continue
		}
		if f.IsSet() && !(d.CreatedAt.Before(f.BeforeCreatedAt) || (d.CreatedAt.Equal(f.BeforeCreatedAt) && d.ID < f.BeforeID)) {
			continue
		}
		out = append(out, clone(d))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

// CountUnresolved implements ports.DisputeRepo: disputes of every tenant that are not resolved.
func (m *Memory) CountUnresolved(context.Context) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, d := range m.disputes {
		if d.State != domain.StateResolved {
			n++
		}
	}
	return n, nil
}

// Save implements ports.DisputeRepo. Like the database it enforces one active dispute per invoice
// and checks Version; on success d.Version is the new version.
func (m *Memory) Save(_ context.Context, d *domain.Dispute) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key(d.TenantID, d.ID)
	old, exists := m.disputes[k]
	if exists && old.Version != d.Version {
		return ports.ErrVersionConflict
	}
	if d.IsActive() {
		for _, ok := range m.order {
			o := m.disputes[ok]
			if ok != k && o.TenantID == d.TenantID && o.InvoiceID == d.InvoiceID && o.IsActive() {
				return ports.ErrActiveExists
			}
		}
	}
	if exists {
		d.Version++
	} else {
		m.order = append(m.order, k)
	}
	m.disputes[k] = clone(d)
	return nil
}

// Append implements ports.AuditLog.
func (m *Memory) Append(_ context.Context, e ports.AuditEntry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailAuditWith != nil {
		return m.FailAuditWith
	}
	m.audit = append(m.audit, e)
	return nil
}

// Record implements ports.EventRecorder.
func (m *Memory) Record(_ context.Context, e domain.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.FailEventsWith != nil {
		return m.FailEventsWith
	}
	m.events = append(m.events, e)
	return nil
}

// Do implements ports.UnitOfWork: it runs fn and undoes every write if fn fails.
func (m *Memory) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	m.mu.Lock()
	snapD := make(map[string]*domain.Dispute, len(m.disputes))
	for k, v := range m.disputes {
		snapD[k] = clone(v)
	}
	snapOrder := append([]string{}, m.order...)
	snapAudit := append([]ports.AuditEntry{}, m.audit...)
	snapEvents := append([]domain.Event{}, m.events...)
	m.mu.Unlock()

	err := fn(ctx)
	if err != nil {
		m.mu.Lock()
		m.disputes, m.order, m.audit, m.events = snapD, snapOrder, snapAudit, snapEvents
		m.mu.Unlock()
	}
	return err
}

// NewDisputeID returns dsp_0001, dsp_0002, ... so tests can predict ids.
func (m *Memory) NewDisputeID() string { return m.next("dsp_") }

// NewNoteID returns nte_0001, nte_0002, ...
func (m *Memory) NewNoteID() string { return m.next("nte_") }

func (m *Memory) next(prefix string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	return fmt.Sprintf("%s%04d", prefix, m.seq)
}

// AuditEntries returns a copy of the audit trail, oldest first.
func (m *Memory) AuditEntries() []ports.AuditEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]ports.AuditEntry{}, m.audit...)
}

// Events returns a copy of the recorded events, oldest first.
func (m *Memory) Events() []domain.Event {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.Event{}, m.events...)
}
