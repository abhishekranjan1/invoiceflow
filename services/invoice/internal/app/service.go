// Package app holds the invoice use cases. They depend on ports only and return errx values.
package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/ports"
)

// Paging limits for the list use cases.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// ULIDs is the production IDGenerator: prefix plus a ULID.
type ULIDs struct{}

// New returns prefix followed by a new ULID.
func (ULIDs) New(prefix string) string { return prefix + ulid.Make().String() }

// Deps are the collaborators a Service needs.
type Deps struct {
	Invoices  ports.InvoiceRepo
	Customers ports.CustomerRepo
	UoW       ports.UnitOfWork
	Clock     clock.Clock
	IDs       ports.IDGenerator
}

// Service is the set of invoice use cases.
type Service struct{ d Deps }

// New builds a Service.
func New(d Deps) *Service { return &Service{d: d} }

// Page is one page of a list. HasMore means a next page exists: build the cursor from the last item.
type Page[T any] struct {
	Items   []T
	HasMore bool
}

// CreateCustomerInput is the request to add a customer.
type CreateCustomerInput struct{ Name, Email string }

// CreateCustomer validates and stores a customer.
func (s *Service) CreateCustomer(ctx context.Context, in CreateCustomerInput) (*domain.Customer, error) {
	c, err := domain.NewCustomer(s.d.IDs.New(ports.PrefixCustomer), in.Name, in.Email, s.d.Clock.Now())
	if err != nil {
		return nil, MapError(err)
	}
	if err := s.d.Customers.SaveCustomer(ctx, c); err != nil {
		return nil, MapError(err)
	}
	return c, nil
}

// GetCustomer returns one customer or customer.not_found.
func (s *Service) GetCustomer(ctx context.Context, id string) (*domain.Customer, error) {
	c, err := s.d.Customers.GetCustomer(ctx, id)
	if err != nil {
		return nil, mapMissing(err, customerNotFound)
	}
	return c, nil
}

// ListCustomersInput filters customers; the keyset comes from the decoded cursor.
type ListCustomersInput struct {
	Query string
	ports.Keyset
	Limit int // 0 means DefaultLimit
}

// ListCustomers returns a page of customers in (created_at, id) order.
func (s *Service) ListCustomers(ctx context.Context, in ListCustomersInput) (Page[*domain.Customer], error) {
	limit, err := pageLimit(in.Limit)
	if err != nil {
		return Page[*domain.Customer]{}, err
	}
	rows, err := s.d.Customers.ListCustomers(ctx, ports.CustomerFilter{
		Query: strings.TrimSpace(in.Query), Keyset: in.Keyset, Limit: limit + 1,
	})
	if err != nil {
		return Page[*domain.Customer]{}, MapError(err)
	}
	items, more := trim(rows, limit)
	return Page[*domain.Customer]{Items: items, HasMore: more}, nil
}

// CreateInvoiceInput is the request to create an invoice. It is issued (status open) at once
// unless Draft is set. A zero IssueDate means today.
type CreateInvoiceInput struct {
	CustomerID string
	Number     string
	IssueDate  time.Time
	DueDate    time.Time
	Currency   string
	Lines      []domain.Line
	Draft      bool
}

// CreateInvoice checks the customer and the number, builds the invoice and stores it.
func (s *Service) CreateInvoice(ctx context.Context, in CreateInvoiceInput) (*domain.Invoice, error) {
	number := strings.TrimSpace(in.Number)
	if number == "" || len(number) > 64 {
		return nil, invalidInput("number must be 1 to 64 characters")
	}
	if in.CustomerID == "" {
		return nil, invalidInput("customer_id is required")
	}
	now := s.d.Clock.Now()
	issue := in.IssueDate
	if issue.IsZero() {
		issue = now
	}
	inv, err := domain.NewInvoice(domain.NewInvoiceParams{
		ID: s.d.IDs.New(ports.PrefixInvoice), CustomerID: in.CustomerID, Number: number,
		IssueDate: issue, DueDate: in.DueDate, Currency: in.Currency, Lines: in.Lines, CreatedAt: now,
	})
	if err != nil {
		return nil, MapError(err)
	}
	if !in.Draft {
		if err := inv.Issue(); err != nil {
			return nil, MapError(err)
		}
	}
	err = s.d.UoW.Do(ctx, func(ctx context.Context) error {
		if _, err := s.d.Customers.GetCustomer(ctx, in.CustomerID); err != nil {
			return mapMissing(err, customerNotFound)
		}
		if _, err := s.d.Invoices.GetByNumber(ctx, number); err == nil {
			return ports.ErrDuplicateNumber
		} else if !errors.Is(err, ports.ErrNotFound) {
			return err
		}
		return s.d.Invoices.Save(ctx, inv)
	})
	if err != nil {
		return nil, MapError(err)
	}
	return inv, nil
}

// GetInvoice returns one invoice or invoice.not_found.
func (s *Service) GetInvoice(ctx context.Context, id string) (*domain.Invoice, error) {
	inv, err := s.d.Invoices.Get(ctx, id)
	if err != nil {
		return nil, mapMissing(err, invoiceNotFound)
	}
	return inv, nil
}

// ListInvoicesInput filters invoices. Status is the wire string and is checked here.
type ListInvoicesInput struct {
	CustomerID string
	Status     string
	Overdue    *bool
	Number     string
	ports.Keyset
	Limit int // 0 means DefaultLimit
}

// ListInvoices returns a page of invoices in (created_at, id) order.
func (s *Service) ListInvoices(ctx context.Context, in ListInvoicesInput) (Page[*domain.Invoice], error) {
	limit, err := pageLimit(in.Limit)
	if err != nil {
		return Page[*domain.Invoice]{}, err
	}
	var st domain.Status
	if in.Status != "" {
		if st, err = domain.ParseStatus(in.Status); err != nil {
			return Page[*domain.Invoice]{}, MapError(err)
		}
	}
	rows, err := s.d.Invoices.List(ctx, ports.Filter{
		CustomerID: in.CustomerID, Status: st, Overdue: in.Overdue, Today: s.d.Clock.Now(),
		Number: in.Number, Keyset: in.Keyset, Limit: limit + 1,
	})
	if err != nil {
		return Page[*domain.Invoice]{}, MapError(err)
	}
	items, more := trim(rows, limit)
	return Page[*domain.Invoice]{Items: items, HasMore: more}, nil
}

// RecordPaymentInput is a payment against one invoice. A zero PaidAt means now.
type RecordPaymentInput struct {
	InvoiceID string
	Amount    domain.Money
	PaidAt    time.Time
}

// RecordPayment adds a payment and returns the updated invoice and the new payment.
func (s *Service) RecordPayment(ctx context.Context, in RecordPaymentInput) (*domain.Invoice, domain.Payment, error) {
	var inv *domain.Invoice
	var pay domain.Payment
	err := s.d.UoW.Do(ctx, func(ctx context.Context) error {
		var err error
		if inv, err = s.d.Invoices.Get(ctx, in.InvoiceID); err != nil {
			return mapMissing(err, invoiceNotFound)
		}
		at := in.PaidAt
		if at.IsZero() {
			at = s.d.Clock.Now()
		}
		if pay, err = inv.RecordPaymentWithID(s.d.IDs.New(ports.PrefixPayment), in.Amount, at); err != nil {
			return err
		}
		return s.d.Invoices.Save(ctx, inv)
	})
	if err != nil {
		return nil, domain.Payment{}, MapError(err)
	}
	return inv, pay, nil
}

// VoidInvoice cancels a draft or open invoice.
func (s *Service) VoidInvoice(ctx context.Context, id string) (*domain.Invoice, error) {
	var inv *domain.Invoice
	err := s.d.UoW.Do(ctx, func(ctx context.Context) error {
		var err error
		if inv, err = s.d.Invoices.Get(ctx, id); err != nil {
			return mapMissing(err, invoiceNotFound)
		}
		if err := inv.Void(); err != nil {
			return err
		}
		return s.d.Invoices.Save(ctx, inv)
	})
	if err != nil {
		return nil, MapError(err)
	}
	return inv, nil
}

// mapMissing turns ports.ErrNotFound into the given not-found error and maps anything else.
func mapMissing(err error, notFound func() error) error {
	if errors.Is(err, ports.ErrNotFound) {
		return notFound()
	}
	return MapError(err)
}

func pageLimit(n int) (int, error) {
	switch {
	case n < 0 || n > MaxLimit:
		return 0, invalidInput("limit must be between 1 and 200")
	case n == 0:
		return DefaultLimit, nil
	}
	return n, nil
}

// trim cuts the extra row fetched to learn whether another page exists.
func trim[T any](rows []T, limit int) ([]T, bool) {
	if len(rows) > limit {
		return rows[:limit], true
	}
	return rows, false
}
