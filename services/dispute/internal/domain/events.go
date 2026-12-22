package domain

import "time"

// Event is a fact the app records for other services; EventType is the stable name on the wire.
type Event interface {
	EventType() string
}

const (
	TypeDisputeOpened   = "dispute.opened"
	TypeDisputeResolved = "dispute.resolved"
)

// DisputeOpened is announced when a dispute is opened.
type DisputeOpened struct {
	DisputeID  string
	InvoiceID  string
	Reason     string
	Amount     Money
	OpenedBy   string
	OccurredAt time.Time
}

func (DisputeOpened) EventType() string { return TypeDisputeOpened }

// DisputeResolved is announced when a dispute is resolved; Credit is set only for settled. Amount is
// always the disputed amount, so the invoice service can credit all of it on upheld.
type DisputeResolved struct {
	DisputeID  string
	InvoiceID  string
	Outcome    Outcome
	Credit     *Money
	Amount     Money
	ResolvedBy string
	OccurredAt time.Time
}

func (DisputeResolved) EventType() string { return TypeDisputeResolved }

// NewDisputeOpened builds the event for a freshly opened dispute.
func NewDisputeOpened(d *Dispute) DisputeOpened {
	return DisputeOpened{
		DisputeID: d.ID, InvoiceID: d.InvoiceID, Reason: d.Reason, Amount: d.Amount,
		OpenedBy: d.OpenedBy, OccurredAt: d.CreatedAt,
	}
}

// NewDisputeResolved builds the event for a resolved dispute; ErrNotResolved otherwise.
func NewDisputeResolved(d *Dispute) (DisputeResolved, error) {
	if d.State != StateResolved || d.ResolvedAt == nil {
		return DisputeResolved{}, ErrNotResolved
	}
	ev := DisputeResolved{
		DisputeID: d.ID, InvoiceID: d.InvoiceID, Outcome: d.Outcome, Amount: d.Amount,
		ResolvedBy: d.ResolvedBy, OccurredAt: *d.ResolvedAt,
	}
	if d.Credit != nil {
		c := *d.Credit
		ev.Credit = &c
	}
	return ev, nil
}
