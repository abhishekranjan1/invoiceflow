package main

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

type money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type line struct {
	Description string `json:"description"`
	Quantity    int    `json:"quantity"`
	UnitPrice   money  `json:"unit_price"`
}

type invoiceSeed struct {
	number  string
	dueDays int // due this many days before today
	paid    bool
	lines   []line
}

const (
	seedCurrency  = "USD"
	customerName  = "Atlas Supply"
	customerEmail = "billing@atlas-supply.example"
	dateLayout    = "2006-01-02"
)

var atlasInvoices = []invoiceSeed{
	{"INV-1039", 40, true, []line{{"Industrial fasteners, box of 500", 4, usd(10000)}, {"Freight", 1, usd(24000)}}},
	{"INV-1041", 20, false, []line{{"Pallet racking bays", 5, usd(25000)}}},
	{"INV-1042", 10, false, []line{{"Packing crates", 10, usd(7500)}, {"Handling fee", 1, usd(12550)}}},
}

func usd(cents int64) money { return money{Amount: cents, Currency: seedCurrency} }

type customerDoc struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type invoiceDoc struct {
	ID     string `json:"id"`
	Number string `json:"number"`
	Status string `json:"status"`
	Total  money  `json:"total"`
}

func init() { Register("invoices", 10, invoicesStep) }

func invoicesStep(ctx context.Context, env *Env) error {
	custID, err := ensureCustomer(ctx, env)
	if err != nil {
		return fmt.Errorf("customer %s: %w", customerName, err)
	}
	env.IDs["customer"] = custID
	today := env.Now().UTC().Truncate(24 * time.Hour)
	for _, s := range atlasInvoices {
		inv, err := ensureInvoice(ctx, env, custID, s, today)
		if err != nil {
			return fmt.Errorf("invoice %s: %w", s.number, err)
		}
		if s.paid && inv.Status != "paid" {
			due := today.AddDate(0, 0, -s.dueDays)
			body := map[string]any{"amount": inv.Total, "paid_at": due.AddDate(0, 0, -3).Add(12 * time.Hour).Format(time.RFC3339)}
			p := env.InvoiceURL + "/v1/invoices/" + url.PathEscape(inv.ID) + "/payments"
			if err := postKeyed(ctx, env.Invoice, p, "seed-payment-"+s.number, body, nil); err != nil {
				return fmt.Errorf("pay invoice %s: %w", s.number, err)
			}
		}
		env.IDs["invoice:"+s.number] = inv.ID
		env.Log.Info("seeded invoice", "number", s.number, "id", inv.ID)
	}
	return nil
}

func ensureCustomer(ctx context.Context, env *Env) (string, error) {
	var c customerDoc
	body := map[string]string{"name": customerName, "email": customerEmail}
	err := postKeyed(ctx, env.Invoice, env.InvoiceURL+"/v1/customers", "seed-customer-atlas", body, &c)
	if err == nil {
		return c.ID, nil
	}
	if !hasCode(err, "customer.duplicate") && !isConflict(err) {
		return "", err
	}
	// Already there under another key: find it by name.
	var list struct {
		Items []customerDoc `json:"items"`
	}
	if gerr := env.Invoice.GetJSON(ctx, env.InvoiceURL+"/v1/customers?query="+url.QueryEscape(customerName), &list); gerr != nil {
		return "", gerr
	}
	for _, it := range list.Items {
		if it.Name == customerName {
			return it.ID, nil
		}
	}
	return "", err
}

func ensureInvoice(ctx context.Context, env *Env, custID string, s invoiceSeed, today time.Time) (invoiceDoc, error) {
	due := today.AddDate(0, 0, -s.dueDays)
	body := map[string]any{
		"customer_id": custID,
		"number":      s.number,
		"issue_date":  due.AddDate(0, 0, -30).Format(dateLayout),
		"due_date":    due.Format(dateLayout),
		"currency":    seedCurrency,
		"lines":       s.lines,
	}
	var inv invoiceDoc
	err := postKeyed(ctx, env.Invoice, env.InvoiceURL+"/v1/invoices", "seed-invoice-"+s.number, body, &inv)
	if err == nil {
		return inv, nil
	}
	if !hasCode(err, "invoice.duplicate_number") {
		return invoiceDoc{}, err
	}
	return findInvoice(ctx, env, s.number)
}

// findInvoice looks an invoice up by its number.
func findInvoice(ctx context.Context, env *Env, number string) (invoiceDoc, error) {
	var list struct {
		Items []invoiceDoc `json:"items"`
	}
	if err := env.Invoice.GetJSON(ctx, env.InvoiceURL+"/v1/invoices?number="+url.QueryEscape(number), &list); err != nil {
		return invoiceDoc{}, err
	}
	for _, it := range list.Items {
		if it.Number == number {
			return it, nil
		}
	}
	return invoiceDoc{}, fmt.Errorf("invoice %s not found", number)
}
