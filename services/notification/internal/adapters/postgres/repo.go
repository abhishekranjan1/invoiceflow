package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
)

const (
	sqlInsertDelivery = `INSERT INTO deliveries
 (id, tenant_id, command_id, invoice_id, step, recipient_masked, status, error, sent_at, created_at, updated_at, version)
 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`

	sqlProcessedSeen = `SELECT EXISTS (SELECT 1 FROM processed_commands WHERE command_id = $1)`

	sqlProcessedMark = `INSERT INTO processed_commands (command_id) VALUES ($1) ON CONFLICT (command_id) DO NOTHING`

	// sqlSelectDeliveriesByInvoice lists what was sent for an invoice, tenant scoped (used by tests).
	sqlSelectDeliveriesByInvoice = `SELECT id, tenant_id, command_id, invoice_id, step, recipient_masked, status, error, sent_at, created_at, updated_at, version
 FROM deliveries WHERE tenant_id = $1 AND invoice_id = $2 ORDER BY created_at, id`
)

// uniqueViolation is the Postgres SQLSTATE for a unique constraint failure.
const uniqueViolation = "23505"

// CodeDuplicateCommand is the errx code returned when a delivery for the command already exists.
const CodeDuplicateCommand = "notification.duplicate_command"

// tenantFor picks the row's tenant: the delivery's own, else the context's, else DefaultTenant.
func tenantFor(own, fromCtx string) string {
	switch {
	case own != "":
		return own
	case fromCtx != "":
		return fromCtx
	}
	return DefaultTenant
}

// Repo implements ports.DeliveryRepo and ports.ProcessedStore. Every statement runs on the
// transaction in the context (db.QuerierFromContext) and falls back to the pool.
type Repo struct{ q db.Querier }

// NewRepo returns a Repo over q (normally the pool).
func NewRepo(q db.Querier) *Repo { return &Repo{q: q} }

var (
	_ ports.DeliveryRepo   = (*Repo)(nil)
	_ ports.ProcessedStore = (*Repo)(nil)
)

// Insert stores a delivery. A second delivery for the same command_id fails with an errx
// conflict (CodeDuplicateCommand) rather than being skipped: the use case checks Seen first,
// so a hit here means a concurrent handler won the race, and failing rolls back this
// transaction's event too, so the result is reported once.
func (r *Repo) Insert(ctx context.Context, d ports.Delivery) error {
	row := ToRow(d, tenantFor(d.TenantID, reqctx.TenantID(ctx)))
	_, err := db.QuerierFromContext(ctx, r.q).Exec(ctx, sqlInsertDelivery,
		row.ID, row.TenantID, row.CommandID, row.InvoiceID, row.Step, row.RecipientMasked,
		row.Status, row.Error, row.SentAt, row.CreatedAt, row.UpdatedAt, row.Version)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName != "deliveries_pkey" {
			return errx.NewConflict(CodeDuplicateCommand, "a delivery for this command already exists").WithCause(err)
		}
		return fmt.Errorf("insert delivery: %w", err)
	}
	return nil
}

// ListByInvoice returns the deliveries of one invoice for the context's tenant, oldest first.
func (r *Repo) ListByInvoice(ctx context.Context, invoiceID string) ([]ports.Delivery, error) {
	rows, err := db.QuerierFromContext(ctx, r.q).Query(ctx, sqlSelectDeliveriesByInvoice,
		tenantFor("", reqctx.TenantID(ctx)), invoiceID)
	if err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	defer rows.Close()
	var out []ports.Delivery
	for rows.Next() {
		var x DeliveryRow
		if err := rows.Scan(&x.ID, &x.TenantID, &x.CommandID, &x.InvoiceID, &x.Step, &x.RecipientMasked,
			&x.Status, &x.Error, &x.SentAt, &x.CreatedAt, &x.UpdatedAt, &x.Version); err != nil {
			return nil, fmt.Errorf("scan delivery: %w", err)
		}
		out = append(out, FromRow(x))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list deliveries: %w", err)
	}
	return out, nil
}

// Seen reports whether the command was already handled. Command ids are global, so this is
// not tenant scoped (processed_commands has no tenant column).
func (r *Repo) Seen(ctx context.Context, commandID string) (bool, error) {
	var seen bool
	err := db.QuerierFromContext(ctx, r.q).QueryRow(ctx, sqlProcessedSeen, commandID).Scan(&seen)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, fmt.Errorf("check processed command: %w", err)
	}
	return seen, nil
}

// Mark records the command as handled; marking twice is a no-op.
func (r *Repo) Mark(ctx context.Context, commandID string) error {
	if _, err := db.QuerierFromContext(ctx, r.q).Exec(ctx, sqlProcessedMark, commandID); err != nil {
		return fmt.Errorf("mark processed command: %w", err)
	}
	return nil
}

// UnitOfWork implements ports.UnitOfWork over db.TxManager.
type UnitOfWork struct {
	tx *db.TxManager
}

// NewUnitOfWork returns a UnitOfWork that runs fn in one transaction on tx.
func NewUnitOfWork(tx *db.TxManager) *UnitOfWork { return &UnitOfWork{tx: tx} }

var _ ports.UnitOfWork = (*UnitOfWork)(nil)

// Do runs fn in a transaction; the context passed to fn carries it.
func (u *UnitOfWork) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	return u.tx.WithTx(ctx, fn)
}

// RecorderFactory builds an EventRecorder that writes through q.
type RecorderFactory func(q db.Querier) ports.EventRecorder

// ContextRecorder is an EventRecorder that builds the real recorder from the transaction in
// the context at call time, so one instance can be given to app.Deps.Events.
type ContextRecorder struct {
	pool    db.Querier
	factory RecorderFactory
}

// NewContextRecorder returns a recorder that calls factory(db.QuerierFromContext(ctx, pool))
// on every call.
func NewContextRecorder(pool db.Querier, factory RecorderFactory) *ContextRecorder {
	return &ContextRecorder{pool: pool, factory: factory}
}

var _ ports.EventRecorder = (*ContextRecorder)(nil)

func (c *ContextRecorder) RecordDelivered(ctx context.Context, e ports.ReminderDelivered) error {
	return c.factory(db.QuerierFromContext(ctx, c.pool)).RecordDelivered(ctx, e)
}

func (c *ContextRecorder) RecordFailed(ctx context.Context, e ports.ReminderFailed) error {
	return c.factory(db.QuerierFromContext(ctx, c.pool)).RecordFailed(ctx, e)
}
