// Package policy is the seam of the collections service: the rules that decide, at send time,
// whether a due reminder really goes out. It does no I/O itself and imports no platform package;
// a policy that needs data asks a port (InvoiceLookup) that an adapter implements.
package policy

import (
	"context"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// ReminderPolicy decides what to do with one due reminder.
//
// Return Allow to let it go on, Suppress to park it with a reason (and, if known, a time to try
// again), or Defer to say "not now". Return an error when the policy could not decide: the chain
// turns every error into a Defer, so an error never results in a send.
type ReminderPolicy interface {
	Evaluate(ctx context.Context, r domain.Reminder) (domain.Decision, error)
}

// Clock is the only way policies learn the time, so tests can set it.
type Clock interface {
	Now() time.Time
}

// Money is whole minor units plus an ISO 4217 currency, never a float.
type Money struct {
	Amount   int64
	Currency string
}

// InvoiceStatus is the invoice service's status, as the lookup reports it.
type InvoiceStatus string

const (
	InvoiceDraft         InvoiceStatus = "draft"
	InvoiceOpen          InvoiceStatus = "open"
	InvoicePartiallyPaid InvoiceStatus = "partially_paid"
	InvoicePaid          InvoiceStatus = "paid"
	InvoiceVoid          InvoiceStatus = "void"
)

// InvoiceInfo is what collections needs to know about an invoice.
type InvoiceInfo struct {
	ID            string
	Number        string
	CustomerID    string
	CustomerName  string
	CustomerEmail string // empty when the invoice service does not return one
	Status        InvoiceStatus
	Balance       Money
	DueDate       time.Time
}

// InvoiceLookup is the port to the invoice service. The only adapter is an HTTP client; the
// collections service never reads the invoice database.
type InvoiceLookup interface {
	// Get returns one invoice.
	Get(ctx context.Context, invoiceID string) (InvoiceInfo, error)
	// ListOverdue returns every invoice that is still owed and was due before asOf.
	ListOverdue(ctx context.Context, asOf time.Time) ([]InvoiceInfo, error)
}
