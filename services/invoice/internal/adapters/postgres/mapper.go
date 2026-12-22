package postgres

import (
	"fmt"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
)

// invoiceToRows splits an invoice into its header, line and payment rows. Lines are numbered
// from 1 in order; a line's id is derived from the invoice id and its position so a rewrite of
// the lines is deterministic.
func invoiceToRows(inv *domain.Invoice) (invoiceRow, []lineRow, []paymentRow, []creditRow) {
	head := invoiceRow{
		ID: inv.ID, CustomerID: inv.CustomerID, Number: inv.Number, Status: string(inv.Status),
		IssueDate: inv.IssueDate, DueDate: inv.DueDate, Currency: inv.Currency,
		CreatedAt: inv.CreatedAt, Version: inv.Version,
	}
	lines := make([]lineRow, len(inv.Lines))
	for i, l := range inv.Lines {
		lines[i] = lineRow{
			ID: fmt.Sprintf("%s_l%d", inv.ID, i+1), Position: i + 1,
			Description: l.Description, Quantity: l.Quantity, AmountMinor: l.UnitPrice.Amount,
		}
	}
	pays := make([]paymentRow, len(inv.Payments))
	for i, p := range inv.Payments {
		pays[i] = paymentRow{ID: p.ID, AmountMinor: p.Amount.Amount, PaidAt: p.PaidAt}
	}
	credits := make([]creditRow, len(inv.Credits))
	for i, c := range inv.Credits {
		credits[i] = creditRow{ID: c.ID, DisputeID: c.DisputeID, AmountMinor: c.Amount.Amount, Outcome: c.Outcome, CreatedAt: c.CreatedAt}
	}
	return head, lines, pays, credits
}

// invoiceFromRows rebuilds an invoice. Lines, payments and credits must already be in position / created order.
// Times come back in UTC whatever the connection's zone is.
func invoiceFromRows(head invoiceRow, lines []lineRow, pays []paymentRow, credits []creditRow) (*domain.Invoice, error) {
	st, err := domain.ParseStatus(head.Status)
	if err != nil {
		return nil, err
	}
	inv := &domain.Invoice{
		ID: head.ID, CustomerID: head.CustomerID, Number: head.Number, Status: st,
		IssueDate: head.IssueDate.UTC(), DueDate: head.DueDate.UTC(), Currency: head.Currency,
		Lines: make([]domain.Line, len(lines)), Payments: make([]domain.Payment, len(pays)), Credits: make([]domain.Credit, len(credits)),
		CreatedAt: head.CreatedAt.UTC(), Version: head.Version,
	}
	for i, r := range lines {
		inv.Lines[i] = domain.Line{
			Description: r.Description, Quantity: r.Quantity,
			UnitPrice: domain.Money{Amount: r.AmountMinor, Currency: head.Currency},
		}
	}
	for i, r := range pays {
		inv.Payments[i] = domain.Payment{
			ID: r.ID, Amount: domain.Money{Amount: r.AmountMinor, Currency: head.Currency}, PaidAt: r.PaidAt.UTC(),
		}
	}
	for i, r := range credits {
		inv.Credits[i] = domain.Credit{
			ID: r.ID, DisputeID: r.DisputeID, Amount: domain.Money{Amount: r.AmountMinor, Currency: head.Currency},
			Outcome: r.Outcome, CreatedAt: r.CreatedAt.UTC(),
		}
	}
	return inv, nil
}

func customerToRow(c *domain.Customer) customerRow {
	r := customerRow{ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt, Version: c.Version}
	if c.Email != "" {
		email := c.Email
		r.Email = &email
	}
	return r
}

func customerFromRow(r customerRow) *domain.Customer {
	c := &domain.Customer{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt.UTC(), Version: r.Version}
	if r.Email != nil {
		c.Email = *r.Email
	}
	return c
}

// utcDay cuts t to its UTC calendar day, the form the overdue comparison uses.
func utcDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}
