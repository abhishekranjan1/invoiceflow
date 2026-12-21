// Package events writes the dispute service's domain events to the transactional outbox.
package events

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventschema"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

// Recorder implements ports.EventRecorder over an outbox store. With the Postgres store the row
// joins the transaction carried by ctx (db.QuerierFromContext), so it commits with the change;
// build the recorder once with the pool as the fallback querier.
type Recorder struct {
	writer *outbox.Writer
	clk    clock.Clock
}

var _ ports.EventRecorder = (*Recorder)(nil)

// NewRecorder returns a Recorder writing to store. A nil clock means the system clock.
func NewRecorder(store outbox.Store, clk clock.Clock) *Recorder {
	return &Recorder{writer: outbox.NewWriter(store), clk: clk}
}

// Record maps e, checks its payload against the event schema and adds it to the outbox.
func (r *Recorder) Record(ctx context.Context, e domain.Event) error {
	m, err := toWire(e)
	if err != nil {
		return err
	}
	env, err := eventbus.NewEnvelope(ctx, r.clk, m.subject, Source, m.subject, m.payload)
	if err != nil {
		return err
	}
	if !m.occurredAt.IsZero() {
		env.Time = m.occurredAt.UTC()
	}
	if err := eventschema.Validate(m.subject, env.Data); err != nil {
		return err
	}
	return r.writer.Add(ctx, m.subject, env)
}
