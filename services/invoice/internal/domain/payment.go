package domain

import "time"

// Payment is money received against one invoice.
type Payment struct {
	ID     string
	Amount Money
	PaidAt time.Time
}
