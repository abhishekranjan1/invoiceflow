package domain

import (
	"fmt"
	"strings"
	"time"
)

// Status is where an invoice is in its life. Overdue is not a status: see IsOverdue.
type Status string

const (
	StatusDraft         Status = "draft"
	StatusOpen          Status = "open"
	StatusPartiallyPaid Status = "partially_paid"
	StatusPaid          Status = "paid"
	StatusVoid          Status = "void"
)

// ParseStatus converts a wire or storage string to a Status.
func ParseStatus(s string) (Status, error) {
	switch st := Status(s); st {
	case StatusDraft, StatusOpen, StatusPartiallyPaid, StatusPaid, StatusVoid:
		return st, nil
	}
	return "", fmt.Errorf("%w: %q", ErrInvalidStatus, s)
}

// Line is one billed item; UnitPrice is in the invoice currency.
type Line struct {
	Description string
	Quantity    int64
	UnitPrice   Money
}

// Amount is quantity times unit price.
func (l Line) Amount() (Money, error) { return l.UnitPrice.Times(l.Quantity) }

// Invoice is the aggregate: lines, payments and the status rules.
type Invoice struct {
	ID         string
	CustomerID string
	Number     string
	Status     Status
	IssueDate  time.Time
	DueDate    time.Time
	Currency   string
	Lines      []Line
	Payments   []Payment
	Credits    []Credit
	CreatedAt  time.Time
	Version    int
}

// NewInvoiceParams are the inputs to NewInvoice.
type NewInvoiceParams struct {
	ID         string
	CustomerID string
	Number     string
	IssueDate  time.Time
	DueDate    time.Time
	Currency   string
	Lines      []Line
	CreatedAt  time.Time
}

// NewInvoice builds a draft invoice and checks every rule that does not depend on stored state.
func NewInvoice(p NewInvoiceParams) (*Invoice, error) {
	inv := &Invoice{
		ID: p.ID, CustomerID: p.CustomerID, Number: p.Number, Status: StatusDraft,
		IssueDate: day(p.IssueDate), DueDate: day(p.DueDate), Currency: p.Currency,
		Lines: append([]Line(nil), p.Lines...), Payments: []Payment{}, Credits: []Credit{}, CreatedAt: p.CreatedAt, Version: 1,
	}
	if err := inv.Validate(); err != nil {
		return nil, err
	}
	return inv, nil
}

// Validate checks currency, dates, lines and that the total is positive and does not overflow.
// Storage adapters call it after loading a row.
func (i *Invoice) Validate() error {
	if err := (Money{Currency: i.Currency}).Validate(); err != nil {
		return err
	}
	if day(i.DueDate).Before(day(i.IssueDate)) {
		return fmt.Errorf("%w: due date is before issue date", ErrInvalidDates)
	}
	if len(i.Lines) == 0 {
		return ErrNoLines
	}
	total := Money{Currency: i.Currency}
	for n, l := range i.Lines {
		if strings.TrimSpace(l.Description) == "" || l.Quantity < 1 {
			return fmt.Errorf("%w: line %d needs a description and a quantity of at least 1", ErrInvalidLine, n+1)
		}
		if err := l.UnitPrice.Validate(); err != nil {
			return fmt.Errorf("line %d: %w", n+1, err)
		}
		if l.UnitPrice.Currency != i.Currency {
			return fmt.Errorf("line %d: %w: %s on a %s invoice", n+1, ErrCurrencyMismatch, l.UnitPrice.Currency, i.Currency)
		}
		amt, err := l.Amount()
		if err != nil {
			return fmt.Errorf("line %d: %w", n+1, err)
		}
		if total, err = total.Add(amt); err != nil {
			return err
		}
	}
	if total.IsZero() {
		return fmt.Errorf("%w: invoice total is zero", ErrInvalidAmount)
	}
	return nil
}

// Total is the sum of the line amounts. It cannot fail for an invoice that passed Validate.
func (i *Invoice) Total() Money {
	total := Money{Currency: i.Currency}
	for _, l := range i.Lines {
		if amt, err := l.Amount(); err == nil {
			if t, err := total.Add(amt); err == nil {
				total = t
			}
		}
	}
	return total
}

// Paid is the sum of the recorded payments.
func (i *Invoice) Paid() Money {
	paid := Money{Currency: i.Currency}
	for _, p := range i.Payments {
		if t, err := paid.Add(p.Amount); err == nil {
			paid = t
		}
	}
	return paid
}

// Balance is the total minus the payments and the credits; never negative.
func (i *Invoice) Balance() Money {
	b, err := i.Total().Sub(i.Paid())
	if err != nil {
		return Money{Currency: i.Currency}
	}
	if b, err = b.Sub(i.Credited()); err != nil {
		return Money{Currency: i.Currency}
	}
	return b
}

// Issue moves a draft to open.
func (i *Invoice) Issue() error {
	if i.Status != StatusDraft {
		return transitionErr(i.Status, StatusOpen)
	}
	i.Status = StatusOpen
	return nil
}

// RecordPayment adds a payment with no id; see RecordPaymentWithID.
func (i *Invoice) RecordPayment(m Money, at time.Time) (Payment, error) {
	return i.RecordPaymentWithID("", m, at)
}

// RecordPaymentWithID adds a payment and moves the status to partially_paid or paid. A refused
// payment changes nothing.
func (i *Invoice) RecordPaymentWithID(id string, m Money, at time.Time) (Payment, error) {
	if i.Status != StatusOpen && i.Status != StatusPartiallyPaid {
		return Payment{}, fmt.Errorf("%w: cannot pay a %s invoice", ErrInvalidTransition, i.Status)
	}
	if err := m.Validate(); err != nil {
		return Payment{}, err
	}
	if m.Currency != i.Currency {
		return Payment{}, fmt.Errorf("%w: %s payment on a %s invoice", ErrCurrencyMismatch, m.Currency, i.Currency)
	}
	if m.IsZero() {
		return Payment{}, fmt.Errorf("%w: payment must be above zero", ErrInvalidAmount)
	}
	balance := i.Balance()
	if m.Amount > balance.Amount {
		return Payment{}, fmt.Errorf("%w: %d against a balance of %d", ErrOverpayment, m.Amount, balance.Amount)
	}
	p := Payment{ID: id, Amount: m, PaidAt: at}
	i.Payments = append(i.Payments, p)
	if m.Amount == balance.Amount {
		i.Status = StatusPaid
	} else {
		i.Status = StatusPartiallyPaid
	}
	return p, nil
}

// Void cancels a draft or open invoice. A paid, part-paid or already void one cannot be voided.
func (i *Invoice) Void() error {
	if i.Status != StatusDraft && i.Status != StatusOpen {
		return transitionErr(i.Status, StatusVoid)
	}
	i.Status = StatusVoid
	return nil
}

// IsOverdue is true when money is still owed and the due date is before today. Both dates are
// cut to the UTC calendar day, so the time of day never matters. It is derived, never stored.
func (i *Invoice) IsOverdue(today time.Time) bool {
	if i.Status != StatusOpen && i.Status != StatusPartiallyPaid {
		return false
	}
	if i.Balance().IsZero() {
		return false
	}
	due, today := day(i.DueDate), day(today)
	return due.Before(today)
}

func transitionErr(from, to Status) error {
	return fmt.Errorf("%w: %s to %s", ErrInvalidTransition, from, to)
}

// day cuts a time to midnight of its UTC calendar day.
func day(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
