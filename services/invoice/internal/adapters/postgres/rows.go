package postgres

import "time"

// Storage row structs: one per table, with the column types as pgx scans them. They never leave
// this package; mapper.go converts them to and from domain values.

type invoiceRow struct {
	ID         string
	CustomerID string
	Number     string
	Status     string
	IssueDate  time.Time
	DueDate    time.Time
	Currency   string
	CreatedAt  time.Time
	Version    int
}

// lineRow stores the unit price in AmountMinor (the table has no separate line total).
type lineRow struct {
	ID          string
	Position    int
	Description string
	Quantity    int64
	AmountMinor int64
}

type paymentRow struct {
	ID          string
	AmountMinor int64
	PaidAt      time.Time
}

type creditRow struct {
	ID          string
	DisputeID   string
	AmountMinor int64
	Outcome     string
	CreatedAt   time.Time
}

type customerRow struct {
	ID        string
	Name      string
	Email     *string // NULL when the customer has no email
	CreatedAt time.Time
	Version   int
}
