// Package inbox makes an event handler idempotent: each event id is handled once per consumer.
package inbox

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

// Store remembers which events a consumer has handled.
type Store interface {
	// Seen reports whether eventID was already handled by consumer.
	Seen(ctx context.Context, eventID, consumer string) (bool, error)
	// Record marks eventID as handled by consumer. Recording twice is not an error.
	Record(ctx context.Context, eventID, consumer string) error
}

// Once wraps h so a redelivered event is skipped. The id is recorded only after h returns nil,
// so a failed attempt is retried. For exactly-once effects, make h write its changes and call
// the Postgres store's Record in one transaction (see Postgres.Record with db.TxManager).
func Once(store Store, consumer string, h eventbus.Handler) eventbus.Handler {
	return func(ctx context.Context, env eventbus.Envelope) error {
		seen, err := store.Seen(ctx, env.ID, consumer)
		if err != nil {
			return err
		}
		if seen {
			return nil
		}
		if err := h(ctx, env); err != nil {
			return err
		}
		return store.Record(ctx, env.ID, consumer)
	}
}
