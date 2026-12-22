package events

import (
	"fmt"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
)

// Source is the envelope source of every event this service writes.
const Source = "invoiceflow/dispute"

type money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type openedPayload struct {
	DisputeID string `json:"dispute_id"`
	InvoiceID string `json:"invoice_id"`
	Reason    string `json:"reason"`
	Amount    money  `json:"amount"`
	OpenedBy  string `json:"opened_by"`
}

type resolvedPayload struct {
	DisputeID string `json:"dispute_id"`
	InvoiceID string `json:"invoice_id"`
	Outcome   string `json:"outcome"`
	Credit    *money `json:"credit,omitempty"`
	Amount    *money `json:"amount,omitempty"` // the disputed amount; upheld credits all of it
}

// mapped is a domain event turned into its wire form.
type mapped struct {
	subject    string // also the envelope type
	payload    any
	occurredAt time.Time
}

// toWire maps a domain event to its subject and payload (api/events/dispute.*.v1.json).
func toWire(e domain.Event) (mapped, error) {
	switch ev := e.(type) {
	case domain.DisputeOpened:
		return mapped{"dispute.opened", openedPayload{
			DisputeID: ev.DisputeID, InvoiceID: ev.InvoiceID, Reason: ev.Reason,
			Amount: money{ev.Amount.Amount, ev.Amount.Currency}, OpenedBy: ev.OpenedBy,
		}, ev.OccurredAt}, nil
	case domain.DisputeResolved:
		p := resolvedPayload{DisputeID: ev.DisputeID, InvoiceID: ev.InvoiceID, Outcome: string(ev.Outcome)}
		if ev.Credit != nil {
			p.Credit = &money{ev.Credit.Amount, ev.Credit.Currency}
		}
		if ev.Amount.Currency != "" {
			p.Amount = &money{ev.Amount.Amount, ev.Amount.Currency}
		}
		return mapped{"dispute.resolved", p, ev.OccurredAt}, nil
	default:
		return mapped{}, fmt.Errorf("dispute events: no mapping for %T (%s)", e, e.EventType())
	}
}
