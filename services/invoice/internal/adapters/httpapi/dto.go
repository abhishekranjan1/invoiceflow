package httpapi

import "time"

// Wire models. Field names are the snake_case names in api/openapi/invoice.yaml; the mapper
// test checks every marshalled response against that file. Dates are "YYYY-MM-DD" strings and
// timestamps are RFC 3339 UTC.

// Money is whole minor units plus an ISO 4217 code.
type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// CustomerResponse is the Customer schema.
type CustomerResponse struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Email     string    `json:"email,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// CustomerListResponse is the CustomerList schema; Items is never null.
type CustomerListResponse struct {
	Items      []CustomerResponse `json:"items"`
	NextCursor string             `json:"next_cursor,omitempty"`
}

// InvoiceLineResponse is the InvoiceLine schema.
type InvoiceLineResponse struct {
	Description string `json:"description"`
	Quantity    int64  `json:"quantity"`
	UnitPrice   Money  `json:"unit_price"`
	Amount      Money  `json:"amount"`
}

// PaymentResponse is the Payment schema.
type PaymentResponse struct {
	ID     string    `json:"id"`
	Amount Money     `json:"amount"`
	PaidAt time.Time `json:"paid_at"`
}

// CreditResponse is the Credit schema.
type CreditResponse struct {
	ID        string    `json:"id"`
	DisputeID string    `json:"dispute_id"`
	Amount    Money     `json:"amount"`
	CreatedAt time.Time `json:"created_at"`
}

// InvoiceResponse is the Invoice schema; Lines, Payments and Credits are never null.
type InvoiceResponse struct {
	ID         string                `json:"id"`
	CustomerID string                `json:"customer_id"`
	Number     string                `json:"number"`
	Status     string                `json:"status"`
	IssueDate  string                `json:"issue_date"`
	DueDate    string                `json:"due_date"`
	Currency   string                `json:"currency"`
	Lines      []InvoiceLineResponse `json:"lines"`
	Payments   []PaymentResponse     `json:"payments"`
	Credits    []CreditResponse      `json:"credits"`
	Total      Money                 `json:"total"`
	Balance    Money                 `json:"balance"`
	Overdue    bool                  `json:"overdue"`
	CreatedAt  time.Time             `json:"created_at"`
}

// InvoiceListResponse is the InvoiceList schema; Items is never null.
type InvoiceListResponse struct {
	Items      []InvoiceResponse `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

// CreateCustomerRequest is the CreateCustomerRequest schema.
type CreateCustomerRequest struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

// CreateLineRequest is one line of CreateInvoiceRequest.
type CreateLineRequest struct {
	Description string `json:"description"`
	Quantity    int64  `json:"quantity"`
	UnitPrice   Money  `json:"unit_price"`
}

// CreateInvoiceRequest is the CreateInvoiceRequest schema.
type CreateInvoiceRequest struct {
	CustomerID string              `json:"customer_id"`
	Number     string              `json:"number"`
	IssueDate  string              `json:"issue_date"`
	DueDate    string              `json:"due_date"`
	Currency   string              `json:"currency"`
	Lines      []CreateLineRequest `json:"lines"`
}

// RecordPaymentRequest is the RecordPaymentRequest schema; a nil PaidAt means now.
type RecordPaymentRequest struct {
	Amount Money      `json:"amount"`
	PaidAt *time.Time `json:"paid_at,omitempty"`
}
