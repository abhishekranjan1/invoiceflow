package httpapi

import (
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
)

// DateLayout is the wire form of a date.
const DateLayout = "2006-01-02"

// Mappers are pure functions. Nothing is shared between the wire, domain and storage models.

func toMoney(m domain.Money) Money { return Money{Amount: m.Amount, Currency: m.Currency} }

func fromMoney(m Money) domain.Money { return domain.Money{Amount: m.Amount, Currency: m.Currency} }

// ToCustomerResponse maps a customer.
func ToCustomerResponse(c *domain.Customer) CustomerResponse {
	return CustomerResponse{ID: c.ID, Name: c.Name, Email: c.Email, CreatedAt: c.CreatedAt.UTC()}
}

// ToCustomerList maps a page; the cursor is built from the last item when more remain.
func ToCustomerList(p app.Page[*domain.Customer]) CustomerListResponse {
	out := CustomerListResponse{Items: make([]CustomerResponse, len(p.Items))}
	for i, c := range p.Items {
		out.Items[i] = ToCustomerResponse(c)
	}
	if p.HasMore && len(p.Items) > 0 {
		last := p.Items[len(p.Items)-1]
		out.NextCursor = EncodeCursor(last.CreatedAt, last.ID)
	}
	return out
}

// ToInvoiceResponse maps an invoice. now is the app clock's time: the overdue flag is derived from
// it on every read and never stored.
func ToInvoiceResponse(inv *domain.Invoice, now time.Time) InvoiceResponse {
	out := InvoiceResponse{
		ID: inv.ID, CustomerID: inv.CustomerID, Number: inv.Number, Status: string(inv.Status),
		IssueDate: inv.IssueDate.UTC().Format(DateLayout), DueDate: inv.DueDate.UTC().Format(DateLayout),
		Currency: inv.Currency,
		Lines:    make([]InvoiceLineResponse, len(inv.Lines)),
		Payments: make([]PaymentResponse, len(inv.Payments)),
		Credits:  make([]CreditResponse, len(inv.Credits)),
		Total:    toMoney(inv.Total()), Balance: toMoney(inv.Balance()),
		Overdue: inv.IsOverdue(now), CreatedAt: inv.CreatedAt.UTC(),
	}
	for i, l := range inv.Lines {
		amt, err := l.Amount()
		if err != nil { // cannot happen for a stored invoice; keep the response well formed
			amt = domain.Money{Currency: inv.Currency}
		}
		out.Lines[i] = InvoiceLineResponse{
			Description: l.Description, Quantity: l.Quantity, UnitPrice: toMoney(l.UnitPrice), Amount: toMoney(amt),
		}
	}
	for i, p := range inv.Payments {
		out.Payments[i] = ToPaymentResponse(p)
	}
	for i, c := range inv.Credits {
		out.Credits[i] = CreditResponse{ID: c.ID, DisputeID: c.DisputeID, Amount: toMoney(c.Amount), CreatedAt: c.CreatedAt.UTC()}
	}
	return out
}

// ToPaymentResponse maps a payment.
func ToPaymentResponse(p domain.Payment) PaymentResponse {
	return PaymentResponse{ID: p.ID, Amount: toMoney(p.Amount), PaidAt: p.PaidAt.UTC()}
}

// ToInvoiceList maps a page; the cursor is built from the last item when more remain.
func ToInvoiceList(p app.Page[*domain.Invoice], now time.Time) InvoiceListResponse {
	out := InvoiceListResponse{Items: make([]InvoiceResponse, len(p.Items))}
	for i, inv := range p.Items {
		out.Items[i] = ToInvoiceResponse(inv, now)
	}
	if p.HasMore && len(p.Items) > 0 {
		last := p.Items[len(p.Items)-1]
		out.NextCursor = EncodeCursor(last.CreatedAt, last.ID)
	}
	return out
}

// ToCreateCustomerInput maps the create-customer body.
func ToCreateCustomerInput(r CreateCustomerRequest) app.CreateCustomerInput {
	return app.CreateCustomerInput{Name: r.Name, Email: r.Email}
}

// ToCreateInvoiceInput maps the create-invoice body. A date that is not YYYY-MM-DD is an errx
// Invalid error naming the field.
func ToCreateInvoiceInput(r CreateInvoiceRequest) (app.CreateInvoiceInput, error) {
	var bad []errx.FieldError
	issue, err := time.Parse(DateLayout, r.IssueDate)
	if err != nil {
		bad = append(bad, errx.FieldError{Field: "issue_date", Code: "invalid_date", Message: "must be a date as YYYY-MM-DD"})
	}
	due, err := time.Parse(DateLayout, r.DueDate)
	if err != nil {
		bad = append(bad, errx.FieldError{Field: "due_date", Code: "invalid_date", Message: "must be a date as YYYY-MM-DD"})
	}
	if len(bad) > 0 {
		return app.CreateInvoiceInput{}, errx.NewInvalid(app.CodeInvalidInput, "the request is not valid", bad...)
	}
	lines := make([]domain.Line, len(r.Lines))
	for i, l := range r.Lines {
		lines[i] = domain.Line{Description: l.Description, Quantity: l.Quantity, UnitPrice: fromMoney(l.UnitPrice)}
	}
	return app.CreateInvoiceInput{
		CustomerID: r.CustomerID, Number: r.Number, IssueDate: issue, DueDate: due,
		Currency: r.Currency, Lines: lines,
	}, nil
}

// ToRecordPaymentInput maps the record-payment body for the invoice in the path.
func ToRecordPaymentInput(invoiceID string, r RecordPaymentRequest) app.RecordPaymentInput {
	in := app.RecordPaymentInput{InvoiceID: invoiceID, Amount: fromMoney(r.Amount)}
	if r.PaidAt != nil {
		in.PaidAt = r.PaidAt.UTC()
	}
	return in
}
