// Package outbox writes events in the caller's database transaction and relays them to the bus.
package outbox

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

// Row is one stored event.
type Row struct {
	ID        int64
	Subject   string
	Envelope  eventbus.Envelope
	Attempts  int
	LastError string
}

// Store keeps outbox rows. LockPending, MarkPublished and RecordFailure are called inside one
// transaction (see WithTx) so that the row locks held by LockPending last until the batch ends.
type Store interface {
	// Insert adds a row; the Postgres store joins the transaction carried by ctx.
	Insert(ctx context.Context, subject string, env eventbus.Envelope) error
	// LockPending returns up to limit unpublished rows in ascending id order.
	LockPending(ctx context.Context, limit int) ([]Row, error)
	// MarkPublished stamps the row as published.
	MarkPublished(ctx context.Context, id int64) error
	// RecordFailure counts a failed attempt and keeps the error text.
	RecordFailure(ctx context.Context, id int64, cause error) error
}

// PendingCounter is an optional Store extension that feeds the pending gauge.
type PendingCounter interface {
	CountPending(ctx context.Context) (int, error)
}

// Writer adds events to the outbox.
type Writer struct{ store Store }

// NewWriter returns a Writer over store.
func NewWriter(store Store) *Writer { return &Writer{store: store} }

// Add stores env for subject. Call it inside db.TxManager.WithTx so the event commits or rolls
// back together with the change. An empty env.Subject is filled in; a different one is rejected.
func (w *Writer) Add(ctx context.Context, subject string, env eventbus.Envelope) error {
	if subject == "" {
		return errx.NewInvalid("outbox_invalid", "outbox subject is required")
	}
	if env.Subject == "" {
		env.Subject = subject
	}
	if env.Subject != subject {
		return errx.NewInvalid("outbox_invalid", "outbox subject differs from the envelope subject")
	}
	if err := env.Validate(); err != nil {
		return err
	}
	return w.store.Insert(ctx, subject, env)
}
