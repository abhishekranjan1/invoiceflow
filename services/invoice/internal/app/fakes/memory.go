// Package fakes holds in-memory implementations of every port, for tests. Data is scoped by the
// tenant id in the context, like the real repositories.
package fakes

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/ports"
)

// SequentialIDs makes ids like cus_000001, counting across all prefixes.
type SequentialIDs struct {
	mu sync.Mutex
	n  int
}

// NewSequentialIDs returns a generator starting at 1.
func NewSequentialIDs() *SequentialIDs { return &SequentialIDs{} }

// New returns prefix and the next number, zero padded.
func (s *SequentialIDs) New(prefix string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	return fmt.Sprintf("%s%06d", prefix, s.n)
}

type state struct {
	invoices  map[string]*domain.Invoice // key: tenant|id
	customers map[string]*domain.Customer
}

func (s state) clone() state {
	c := state{invoices: map[string]*domain.Invoice{}, customers: map[string]*domain.Customer{}}
	for k, v := range s.invoices {
		c.invoices[k] = cloneInvoice(v)
	}
	for k, v := range s.customers {
		cp := *v
		c.customers[k] = &cp
	}
	return c
}

// Memory implements InvoiceRepo, CustomerRepo and UnitOfWork over maps.
type Memory struct {
	txMu sync.Mutex // one transaction at a time
	mu   sync.Mutex // guards st
	st   state
}

var (
	_ ports.InvoiceRepo  = (*Memory)(nil)
	_ ports.CustomerRepo = (*Memory)(nil)
	_ ports.UnitOfWork   = (*Memory)(nil)
)

// NewMemory returns an empty store.
func NewMemory() *Memory {
	return &Memory{st: state{invoices: map[string]*domain.Invoice{}, customers: map[string]*domain.Customer{}}}
}

func key(ctx context.Context, id string) string { return reqctx.TenantID(ctx) + "|" + id }

func cloneInvoice(i *domain.Invoice) *domain.Invoice {
	c := *i
	c.Lines = append([]domain.Line(nil), i.Lines...)
	c.Payments = append([]domain.Payment{}, i.Payments...)
	c.Credits = append([]domain.Credit{}, i.Credits...)
	return &c
}

// Do runs fn and restores the previous data if it returns an error.
func (m *Memory) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	m.txMu.Lock()
	defer m.txMu.Unlock()
	m.mu.Lock()
	backup := m.st.clone()
	m.mu.Unlock()
	if err := fn(ctx); err != nil {
		m.mu.Lock()
		m.st = backup
		m.mu.Unlock()
		return err
	}
	return nil
}

// Get implements InvoiceRepo.
func (m *Memory) Get(ctx context.Context, id string) (*domain.Invoice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i, ok := m.st.invoices[key(ctx, id)]; ok {
		return cloneInvoice(i), nil
	}
	return nil, ports.ErrNotFound
}

// GetByNumber implements InvoiceRepo.
func (m *Memory) GetByNumber(ctx context.Context, number string) (*domain.Invoice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, i := range m.tenantInvoices(ctx) {
		if i.Number == number {
			return cloneInvoice(i), nil
		}
	}
	return nil, ports.ErrNotFound
}

func (m *Memory) tenantInvoices(ctx context.Context) []*domain.Invoice {
	prefix := reqctx.TenantID(ctx) + "|"
	var out []*domain.Invoice
	for k, i := range m.st.invoices {
		if strings.HasPrefix(k, prefix) {
			out = append(out, i)
		}
	}
	return out
}

// Save implements InvoiceRepo: insert when new, else a version-checked update.
func (m *Memory) Save(ctx context.Context, inv *domain.Invoice) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, o := range m.tenantInvoices(ctx) {
		if o.Number == inv.Number && o.ID != inv.ID {
			return ports.ErrDuplicateNumber
		}
	}
	k := key(ctx, inv.ID)
	if old, ok := m.st.invoices[k]; ok {
		if old.Version != inv.Version {
			return ports.ErrVersionConflict
		}
		inv.Version++
	}
	m.st.invoices[k] = cloneInvoice(inv)
	return nil
}

// List implements InvoiceRepo.
func (m *Memory) List(ctx context.Context, f ports.Filter) ([]*domain.Invoice, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*domain.Invoice
	for _, i := range m.tenantInvoices(ctx) {
		switch {
		case f.CustomerID != "" && i.CustomerID != f.CustomerID,
			f.Status != "" && i.Status != f.Status,
			f.Number != "" && i.Number != f.Number,
			f.Overdue != nil && i.IsOverdue(f.Today) != *f.Overdue,
			f.IsSet() && !after(i.CreatedAt.UnixNano(), i.ID, f.Keyset):
			continue
		}
		out = append(out, cloneInvoice(i))
	}
	sort.Slice(out, func(a, b int) bool {
		return less(out[a].CreatedAt.UnixNano(), out[a].ID, out[b].CreatedAt.UnixNano(), out[b].ID)
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

// GetCustomer implements CustomerRepo.
func (m *Memory) GetCustomer(ctx context.Context, id string) (*domain.Customer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.st.customers[key(ctx, id)]; ok {
		cp := *c
		return &cp, nil
	}
	return nil, ports.ErrNotFound
}

// SaveCustomer implements CustomerRepo.
func (m *Memory) SaveCustomer(ctx context.Context, c *domain.Customer) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := key(ctx, c.ID)
	if old, ok := m.st.customers[k]; ok {
		if old.Version != c.Version {
			return ports.ErrVersionConflict
		}
		c.Version++
	}
	cp := *c
	m.st.customers[k] = &cp
	return nil
}

// ListCustomers implements CustomerRepo.
func (m *Memory) ListCustomers(ctx context.Context, f ports.CustomerFilter) ([]*domain.Customer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prefix := reqctx.TenantID(ctx) + "|"
	q := strings.ToLower(f.Query)
	var out []*domain.Customer
	for k, c := range m.st.customers {
		if !strings.HasPrefix(k, prefix) ||
			q != "" && !strings.Contains(strings.ToLower(c.Name), q) ||
			f.IsSet() && !after(c.CreatedAt.UnixNano(), c.ID, f.Keyset) {
			continue
		}
		cp := *c
		out = append(out, &cp)
	}
	sort.Slice(out, func(a, b int) bool {
		return less(out[a].CreatedAt.UnixNano(), out[a].ID, out[b].CreatedAt.UnixNano(), out[b].ID)
	})
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, nil
}

func less(t1 int64, id1 string, t2 int64, id2 string) bool {
	return t1 < t2 || t1 == t2 && id1 < id2
}

func after(t int64, id string, k ports.Keyset) bool {
	return less(k.AfterCreatedAt.UnixNano(), k.AfterID, t, id)
}
