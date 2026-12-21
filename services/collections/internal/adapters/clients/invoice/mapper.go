package invoice

import (
	"fmt"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

// Wire shapes of api/openapi/invoice.yaml, reduced to the fields collections reads.
type wireMoney struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type wireInvoice struct {
	ID         string    `json:"id"`
	CustomerID string    `json:"customer_id"`
	Number     string    `json:"number"`
	Status     string    `json:"status"`
	DueDate    string    `json:"due_date"`
	Balance    wireMoney `json:"balance"`
}

type wireInvoiceList struct {
	Items      []wireInvoice `json:"items"`
	NextCursor string        `json:"next_cursor"`
}

type wireCustomer struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// toInfo maps one invoice; the customer fields are filled by the client afterwards.
func toInfo(w wireInvoice) (policy.InvoiceInfo, error) {
	due, err := time.Parse(time.DateOnly, w.DueDate)
	if err != nil {
		return policy.InvoiceInfo{}, errx.NewInternal("downstream.bad_response",
			"Unreadable answer from a dependency", fmt.Errorf("invoice %q due_date %q: %w", w.ID, w.DueDate, err))
	}
	return policy.InvoiceInfo{
		ID:         w.ID,
		Number:     w.Number,
		CustomerID: w.CustomerID,
		Status:     policy.InvoiceStatus(w.Status),
		Balance:    policy.Money{Amount: w.Balance.Amount, Currency: w.Balance.Currency},
		DueDate:    due,
	}, nil
}
