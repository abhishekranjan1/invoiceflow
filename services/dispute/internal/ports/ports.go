// Package ports holds the interfaces the dispute use cases depend on. Adapters implement them
// (Postgres, the outbox); app/fakes implements them in memory for tests.
package ports

import (
	"context"
	"errors"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
)

// Errors an adapter returns; the app layer maps them to errx values.
var (
	// ErrNotFound: no such dispute for this tenant.
	ErrNotFound = errors.New("dispute not found")
	// ErrActiveExists: the invoice already has an active dispute (the unique index fired on Save).
	ErrActiveExists = errors.New("invoice already has an active dispute")
	// ErrVersionConflict: the dispute changed since it was read (optimistic locking).
	ErrVersionConflict = errors.New("dispute was changed by someone else")
)

// DisputeRepo stores disputes. Every call is scoped by tenant. Get and the lookups return a copy the
// caller may change; Save writes it back and manages Version.
type DisputeRepo interface {
	// Get returns the dispute with its notes, or ErrNotFound.
	Get(ctx context.Context, tenantID, id string) (*domain.Dispute, error)
	// ActiveByInvoice returns the unresolved dispute of an invoice, or ErrNotFound when there is none.
	ActiveByInvoice(ctx context.Context, tenantID, invoiceID string) (*domain.Dispute, error)
	// LatestByInvoice returns the most recently opened dispute of an invoice (any state), or ErrNotFound.
	LatestByInvoice(ctx context.Context, tenantID, invoiceID string) (*domain.Dispute, error)
	// Save inserts a new dispute or updates an existing one with its notes. It returns
	// ErrActiveExists when a second active dispute would exist and ErrVersionConflict on a stale update.
	Save(ctx context.Context, d *domain.Dispute) error
	// List returns the tenant's disputes with their notes, newest first (created_at, then id,
	// both descending), after the keyset when one is given. Limit is the most rows; zero or less
	// means no limit.
	List(ctx context.Context, tenantID string, f ListFilter) ([]*domain.Dispute, error)
	// CountUnresolved returns how many disputes are not resolved, across all tenants. It is the
	// only call that is not tenant-scoped: it feeds the service-level invoiceflow_disputes_open gauge.
	CountUnresolved(ctx context.Context) (int64, error)
}

// Keyset is the position after which a list continues: rows strictly older than
// (BeforeCreatedAt, BeforeID) in the newest-first order. The zero value means "from the start".
type Keyset struct {
	BeforeCreatedAt time.Time
	BeforeID        string
}

// IsSet reports whether a cursor was given.
func (k Keyset) IsSet() bool { return k.BeforeID != "" }

// ListFilter selects disputes. An empty State means any.
type ListFilter struct {
	State domain.State
	Keyset
	Limit int
}

// AuditEntry is one append-only row of the audit trail (table dispute_audit).
type AuditEntry struct {
	TenantID  string
	DisputeID string
	Action    string // e.g. "dispute.opened"
	Actor     string // reqctx.UserID
	RequestID string // reqctx.RequestID
	Detail    map[string]any
	CreatedAt time.Time
}

// AuditLog appends audit entries; there is no way to change or delete one.
type AuditLog interface {
	Append(ctx context.Context, e AuditEntry) error
}

// EventRecorder records a domain event as part of the running unit of work, so the event is kept
// if and only if the change is.
type EventRecorder interface {
	Record(ctx context.Context, e domain.Event) error
}

// UnitOfWork runs fn atomically: all repo, audit and event writes made with the context passed to fn
// commit together or not at all. An error from fn rolls back and is returned.
type UnitOfWork interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}

// IDGenerator makes the ids of new records: prefixed ULIDs.
type IDGenerator interface {
	NewDisputeID() string // "dsp_" + ULID
	NewNoteID() string    // "nte_" + ULID
}

// Clock is the shared clock port, repeated here so callers see every dependency in one place.
type Clock = clock.Clock
