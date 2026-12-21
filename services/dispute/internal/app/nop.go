package app

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
)

// NopEventRecorder discards events. It exists only until the outbox recorder replaces it in the
// events story; with it, nothing is announced to other services.
type NopEventRecorder struct{}

// Record discards the event.
func (NopEventRecorder) Record(context.Context, domain.Event) error { return nil }
