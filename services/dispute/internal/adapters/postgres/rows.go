package postgres

import "time"

// disputeRow is one row of the disputes table. Nullable text columns are read through COALESCE
// into empty strings, so a missing outcome or resolver is "" here and NULL in the table.
type disputeRow struct {
	ID          string
	TenantID    string
	InvoiceID   string
	Reason      string
	AmountMinor int64
	Currency    string
	State       string
	Outcome     string
	CreditMinor *int64
	OpenedBy    string
	ResolvedBy  string
	ResolvedAt  *time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
	Version     int32
}

// noteRow is one row of the dispute_notes table.
type noteRow struct {
	ID        string
	TenantID  string
	DisputeID string
	Author    string
	Text      string
	CreatedAt time.Time
}
