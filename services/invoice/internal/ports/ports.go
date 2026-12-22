// Package ports holds the interfaces the use cases depend on. Adapters (Postgres, test fakes)
// implement them; the app package never imports an adapter.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
)

// Sentinels every repository returns, so the app can map them without knowing the adapter.
var (
	ErrNotFound        = errors.New("not found")
	ErrDuplicateNumber = errors.New("duplicate invoice number")
	// ErrVersionConflict means Save saw a stored version different from the one loaded.
	ErrVersionConflict = errors.New("version conflict")
)

// Id prefixes: ids are the prefix plus a ULID.
const (
	PrefixCustomer = "cus_"
	PrefixInvoice  = "inv_"
	PrefixPayment  = "pay_"
	PrefixCredit   = "crd_"
)

// IDGenerator makes new ids so tests can be deterministic.
type IDGenerator interface {
	// New returns prefix followed by a unique, time-sortable suffix.
	New(prefix string) string
}

// Keyset is the position after which a list continues, ordered by (created_at, id) ascending.
// The HTTP layer decodes the opaque cursor into it. The zero value means "from the start".
type Keyset struct {
	AfterCreatedAt time.Time
	AfterID        string
}

// IsSet reports whether a cursor was given.
func (k Keyset) IsSet() bool { return k.AfterID != "" }

// Filter selects invoices. Every field is optional; Limit is the most rows to return.
// Repositories are scoped to the tenant in the context and return rows in (created_at, id) order.
type Filter struct {
	CustomerID string
	Status     domain.Status // "" means any
	// Overdue: true keeps only overdue invoices, false only those not overdue, nil both.
	// Overdue is derived, so the repository compares due_date with Today.
	Overdue *bool
	Today   time.Time
	Number  string // exact match
	Keyset
	Limit int
}

// CustomerFilter selects customers; Query is a case-insensitive substring of the name.
type CustomerFilter struct {
	Query string
	Keyset
	Limit int
}

// InvoiceRepo stores invoices with their lines and payments.
type InvoiceRepo interface {
	// Get returns ErrNotFound when the id is unknown to the tenant.
	Get(ctx context.Context, id string) (*domain.Invoice, error)
	// GetByNumber returns ErrNotFound when the number is unused.
	GetByNumber(ctx context.Context, number string) (*domain.Invoice, error)
	// Save inserts a new invoice or updates an existing one. An update must find the stored version
	// equal to inv.Version (else ErrVersionConflict); on success inv.Version is the new version.
	// A number used by another invoice gives ErrDuplicateNumber.
	Save(ctx context.Context, inv *domain.Invoice) error
	List(ctx context.Context, f Filter) ([]*domain.Invoice, error)
}

// CustomerRepo stores customers.
type CustomerRepo interface {
	GetCustomer(ctx context.Context, id string) (*domain.Customer, error)
	SaveCustomer(ctx context.Context, c *domain.Customer) error
	ListCustomers(ctx context.Context, f CustomerFilter) ([]*domain.Customer, error)
}

// UnitOfWork runs fn in one transaction: the repositories called with the ctx passed to fn share it.
// A returned error rolls everything back and is returned unchanged.
type UnitOfWork interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}
