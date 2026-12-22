// Package events holds the invoice service's broker adapter: it applies dispute.resolved events.
package events

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventschema"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
)

// Subject, durable name and schema of the event this service consumes.
const (
	SubjectDisputeResolved = "dispute.resolved"
	DurableDisputeResolved = "invoice-dispute-resolved"
	SchemaDisputeResolved  = "dispute.resolved.v1"
	InboxConsumer          = "invoice"

	// Events carry no tenant yet, so they apply to the default one, as in the collections service.
	DefaultTenant = "default"
	DefaultUser   = "invoice-service"
)

// ResolutionHandler is the use case the consumer calls; *app.Service implements it.
type ResolutionHandler interface {
	ApplyDisputeResolution(ctx context.Context, in app.DisputeResolution) (app.CreditResult, error)
}

// Consumer credits invoices from dispute.resolved events.
type Consumer struct {
	svc   ResolutionHandler
	inbox inbox.Store
}

// NewConsumer returns a Consumer. The inbox store makes each event count once.
func NewConsumer(svc ResolutionHandler, store inbox.Store) *Consumer {
	return &Consumer{svc: svc, inbox: store}
}

// Subscribe registers the durable subscription on sub.
func (c *Consumer) Subscribe(ctx context.Context, sub eventbus.Subscriber) error {
	return sub.Subscribe(ctx, SubjectDisputeResolved, DurableDisputeResolved,
		inbox.Once(c.inbox, InboxConsumer, c.handle))
}

type money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type resolvedPayload struct {
	DisputeID string `json:"dispute_id"`
	InvoiceID string `json:"invoice_id"`
	Outcome   string `json:"outcome"`
	Credit    *money `json:"credit"`
	Amount    *money `json:"amount"`
}

func (m *money) domain() *domain.Money {
	if m == nil {
		return nil
	}
	return &domain.Money{Amount: m.Amount, Currency: m.Currency}
}

// handle applies one event. A payload that can never work (bad schema, unknown invoice, a credit
// the invoice refuses) is terminal, so it goes to the dead letters instead of retrying; a
// transient failure (database, version conflict) returns the error and the bus redelivers.
func (c *Consumer) handle(ctx context.Context, env eventbus.Envelope) error {
	if err := eventschema.Validate(SchemaDisputeResolved, env.Data); err != nil {
		return fmt.Errorf("%w: %w", eventbus.ErrTerminal, err)
	}
	var p resolvedPayload
	if err := json.Unmarshal(env.Data, &p); err != nil {
		return fmt.Errorf("%w: %w", eventbus.ErrTerminal, err)
	}
	if reqctx.TenantID(ctx) == "" {
		ctx = reqctx.WithTenantID(ctx, DefaultTenant)
	}
	if reqctx.UserID(ctx) == "" {
		ctx = reqctx.WithUserID(ctx, DefaultUser)
	}
	_, err := c.svc.ApplyDisputeResolution(ctx, app.DisputeResolution{
		InvoiceID: p.InvoiceID, DisputeID: p.DisputeID, Outcome: p.Outcome,
		Credit: p.Credit.domain(), Amount: p.Amount.domain(),
	})
	switch errx.KindOf(err) {
	case errx.KindNotFound, errx.KindInvalid:
		return fmt.Errorf("%w: %w", eventbus.ErrTerminal, err)
	}
	return err
}
