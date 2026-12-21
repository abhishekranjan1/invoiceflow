package events

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventschema"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
)

// Result event types and subjects (the same string), and their source.
const (
	DeliveredSubject = "notification.reminder.delivered"
	FailedSubject    = "notification.reminder.failed"
	Source           = "invoiceflow/notification"

	deliveredSchema = "reminder.delivered.v1"
	failedSchema    = "reminder.failed.v1"
)

// Recorder implements ports.EventRecorder by adding envelopes to the outbox. Build it over a
// store that joins the delivery transaction (outbox.NewPostgres on db.QuerierFromContext) so
// the event commits with the delivery row.
type Recorder struct {
	writer *outbox.Writer
	clock  clock.Clock
}

var _ ports.EventRecorder = (*Recorder)(nil)

// NewRecorder returns a Recorder over store; a nil clock means the system clock.
func NewRecorder(store outbox.Store, clk clock.Clock) *Recorder {
	return &Recorder{writer: outbox.NewWriter(store), clock: clk}
}

// RecordDelivered writes notification.reminder.delivered.
func (r *Recorder) RecordDelivered(ctx context.Context, e ports.ReminderDelivered) error {
	return r.add(ctx, DeliveredSubject, deliveredSchema, e)
}

// RecordFailed writes notification.reminder.failed.
func (r *Recorder) RecordFailed(ctx context.Context, e ports.ReminderFailed) error {
	return r.add(ctx, FailedSubject, failedSchema, e)
}

func (r *Recorder) add(ctx context.Context, subject, schema string, payload any) error {
	env, err := eventbus.NewEnvelope(ctx, r.clock, subject, Source, subject, payload)
	if err != nil {
		return err
	}
	// Check our own output against the contract before it can leave the service.
	if err := eventschema.Validate(schema, env.Data); err != nil {
		return err
	}
	return r.writer.Add(ctx, subject, env)
}
