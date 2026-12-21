// Package events is the collections service's side of the message bus: it writes the send
// command through the outbox and applies the notification service's results.
package events

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventschema"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

// Source is the envelope source of every event this service writes.
const Source = "invoiceflow/collections"

// SubjectSend is the subject and type of the send-reminder command.
const SubjectSend = "collections.reminder.send"

// schemaSend is the schema the command payload is checked against.
const schemaSend = "send-reminder.v1"

const dateLayout = "2006-01-02"

type money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type sendPayload struct {
	CommandID     string `json:"command_id"`
	InvoiceID     string `json:"invoice_id"`
	InvoiceNumber string `json:"invoice_number"`
	CustomerID    string `json:"customer_id"`
	CustomerName  string `json:"customer_name"`
	CustomerEmail string `json:"customer_email"`
	Step          int    `json:"step"`
	AmountDue     money  `json:"amount_due"`
	DueDate       string `json:"due_date"`
	DaysOverdue   int    `json:"days_overdue"`
}

// Recorder implements ports.EventRecorder over an outbox store. Built over the unit of work's
// transaction, the command commits or rolls back with the reminder state.
type Recorder struct {
	writer *outbox.Writer
	clk    clock.Clock
}

var _ ports.EventRecorder = (*Recorder)(nil)

// NewRecorder returns a Recorder writing to store. A nil clock means the system clock.
func NewRecorder(store outbox.Store, clk clock.Clock) *Recorder {
	return &Recorder{writer: outbox.NewWriter(store), clk: clk}
}

// NewRecorderFactory returns the factory the Postgres unit of work calls for each transaction,
// so the recorder is built per call over the transaction's querier.
func NewRecorderFactory(clk clock.Clock) func(q db.Querier) ports.EventRecorder {
	return func(q db.Querier) ports.EventRecorder { return NewRecorder(outbox.NewPostgres(q), clk) }
}

// RecordSend validates the command against send-reminder.v1 and adds it to the outbox.
func (r *Recorder) RecordSend(ctx context.Context, cmd ports.SendReminderCommand) error {
	payload := sendPayload{
		CommandID: cmd.CommandID, InvoiceID: cmd.InvoiceID, InvoiceNumber: cmd.InvoiceNumber,
		CustomerID: cmd.CustomerID, CustomerName: cmd.CustomerName, CustomerEmail: cmd.CustomerEmail,
		Step:        cmd.Step,
		AmountDue:   money{Amount: cmd.AmountDue, Currency: cmd.Currency},
		DueDate:     cmd.DueDate.UTC().Format(dateLayout),
		DaysOverdue: cmd.DaysOverdue,
	}
	env, err := eventbus.NewEnvelope(ctx, r.clk, SubjectSend, Source, SubjectSend, payload)
	if err != nil {
		return err
	}
	if err := eventschema.Validate(schemaSend, env.Data); err != nil {
		return err
	}
	return r.writer.Add(ctx, SubjectSend, env)
}
