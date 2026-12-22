// Package postgres stores disputes, notes and the audit trail in Postgres with pgx.
// Every statement is scoped by tenant_id and runs on the transaction in the context when there is one.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

// Parameters are numbered; $1 is always the tenant.
const disputeColumns = `id, tenant_id, invoice_id, reason, amount_minor, currency, state,
    COALESCE(outcome, ''), credit_minor, opened_by, COALESCE(resolved_by, ''), resolved_at,
    created_at, updated_at, version`

const (
	sqlGetDispute = `SELECT ` + disputeColumns + ` FROM disputes
WHERE tenant_id = $1 AND id = $2`

	sqlActiveByInvoice = `SELECT ` + disputeColumns + ` FROM disputes
WHERE tenant_id = $1 AND invoice_id = $2 AND state <> 'resolved'`

	sqlLatestByInvoice = `SELECT ` + disputeColumns + ` FROM disputes
WHERE tenant_id = $1 AND invoice_id = $2
ORDER BY created_at DESC, id DESC
LIMIT 1`

	sqlListNotes = `SELECT id, tenant_id, dispute_id, author, text, created_at FROM dispute_notes
WHERE tenant_id = $1 AND dispute_id = $2
ORDER BY created_at, id`

	// $2 is '' (any state) or a state; $3 says whether a keyset was given. The row-value compare
	// matches the index disputes_by_created. $6 is the page size, where zero or less means no limit.
	sqlListDisputes = `SELECT ` + disputeColumns + ` FROM disputes
WHERE tenant_id = $1
  AND ($2::text = '' OR state = $2)
  AND (NOT $3::boolean OR (created_at, id) < ($4::timestamptz, $5::text))
ORDER BY created_at DESC, id DESC
LIMIT NULLIF(GREATEST($6::bigint, 0), 0)`

	sqlListNotesFor = `SELECT id, tenant_id, dispute_id, author, text, created_at FROM dispute_notes
WHERE tenant_id = $1 AND dispute_id = ANY($2::text[])
ORDER BY created_at, id`

	sqlInsertDispute = `INSERT INTO disputes
    (tenant_id, id, invoice_id, reason, amount_minor, currency, state, outcome, credit_minor,
     opened_by, resolved_by, resolved_at, created_at, updated_at, version)
VALUES ($1, $2, $3, $4, $5, $6, $7, NULLIF($8::text, ''), $9, $10, NULLIF($11::text, ''), $12, $13, $14, $15)`

	// The version check is the optimistic lock; a stale writer updates zero rows.
	sqlUpdateDispute = `UPDATE disputes SET
    state = $3, outcome = NULLIF($4::text, ''), credit_minor = $5, resolved_by = NULLIF($6::text, ''),
    resolved_at = $7, updated_at = $8, version = version + 1
WHERE tenant_id = $1 AND id = $2 AND version = $9`

	// Across all tenants on purpose: the gauge is a service-level figure.
	sqlCountUnresolved = `SELECT count(*) FROM disputes WHERE state <> 'resolved'`

	sqlDisputeExists = `SELECT EXISTS (SELECT 1 FROM disputes WHERE tenant_id = $1 AND id = $2)`

	// Notes never change once written, so a repeated save skips the ones already stored.
	sqlInsertNote = `INSERT INTO dispute_notes (tenant_id, id, dispute_id, author, text, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (tenant_id, id) DO NOTHING`

	sqlInsertAudit = `INSERT INTO dispute_audit (tenant_id, dispute_id, action, actor, request_id, detail, created_at)
VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7)`
)

// Store implements ports.DisputeRepo, ports.AuditLog and ports.UnitOfWork over one pool.
type Store struct {
	pool db.Pool
	tx   *db.TxManager
}

var (
	_ ports.DisputeRepo = (*Store)(nil)
	_ ports.AuditLog    = (*Store)(nil)
	_ ports.UnitOfWork  = (*Store)(nil)
)

// New returns a store on pool.
func New(pool db.Pool) *Store { return &Store{pool: pool, tx: db.NewTxManager(pool)} }

func (s *Store) q(ctx context.Context) db.Querier { return db.QuerierFromContext(ctx, s.pool) }

// Do implements ports.UnitOfWork: fn and every store write made with its context share one transaction.
func (s *Store) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	return s.tx.WithTx(ctx, fn)
}

// Get implements ports.DisputeRepo.
func (s *Store) Get(ctx context.Context, tenantID, id string) (*domain.Dispute, error) {
	return s.loadOne(ctx, sqlGetDispute, tenantID, id)
}

// ActiveByInvoice implements ports.DisputeRepo.
func (s *Store) ActiveByInvoice(ctx context.Context, tenantID, invoiceID string) (*domain.Dispute, error) {
	return s.loadOne(ctx, sqlActiveByInvoice, tenantID, invoiceID)
}

// LatestByInvoice implements ports.DisputeRepo.
func (s *Store) LatestByInvoice(ctx context.Context, tenantID, invoiceID string) (*domain.Dispute, error) {
	return s.loadOne(ctx, sqlLatestByInvoice, tenantID, invoiceID)
}

func (s *Store) loadOne(ctx context.Context, query, tenantID, arg string) (*domain.Dispute, error) {
	q := s.q(ctx)
	var r disputeRow
	err := q.QueryRow(ctx, query, tenantID, arg).Scan(
		&r.ID, &r.TenantID, &r.InvoiceID, &r.Reason, &r.AmountMinor, &r.Currency, &r.State,
		&r.Outcome, &r.CreditMinor, &r.OpenedBy, &r.ResolvedBy, &r.ResolvedAt,
		&r.CreatedAt, &r.UpdatedAt, &r.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ports.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: load dispute: %w", err)
	}
	rows, err := q.Query(ctx, sqlListNotes, r.TenantID, r.ID)
	if err != nil {
		return nil, fmt.Errorf("postgres: load notes: %w", err)
	}
	defer rows.Close()
	var notes []noteRow
	for rows.Next() {
		var n noteRow
		if err := rows.Scan(&n.ID, &n.TenantID, &n.DisputeID, &n.Author, &n.Text, &n.CreatedAt); err != nil {
			return nil, fmt.Errorf("postgres: scan note: %w", err)
		}
		notes = append(notes, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: read notes: %w", err)
	}
	return toDispute(r, notes), nil
}

// List implements ports.DisputeRepo: one query for the page, one for all its notes.
func (s *Store) List(ctx context.Context, tenantID string, f ports.ListFilter) ([]*domain.Dispute, error) {
	q := s.q(ctx)
	rows, err := q.Query(ctx, sqlListDisputes, tenantID, string(f.State), f.IsSet(), f.BeforeCreatedAt.UTC(), f.BeforeID, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("postgres: list disputes: %w", err)
	}
	var heads []disputeRow
	for rows.Next() {
		var r disputeRow
		if err := rows.Scan(&r.ID, &r.TenantID, &r.InvoiceID, &r.Reason, &r.AmountMinor, &r.Currency, &r.State,
			&r.Outcome, &r.CreditMinor, &r.OpenedBy, &r.ResolvedBy, &r.ResolvedAt,
			&r.CreatedAt, &r.UpdatedAt, &r.Version); err != nil {
			rows.Close()
			return nil, fmt.Errorf("postgres: scan dispute: %w", err)
		}
		heads = append(heads, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list disputes: %w", err)
	}
	if len(heads) == 0 {
		return nil, nil
	}
	ids := make([]string, len(heads))
	for i, h := range heads {
		ids[i] = h.ID
	}
	nrows, err := q.Query(ctx, sqlListNotesFor, tenantID, ids)
	if err != nil {
		return nil, fmt.Errorf("postgres: list notes: %w", err)
	}
	defer nrows.Close()
	notes := map[string][]noteRow{}
	for nrows.Next() {
		var n noteRow
		if err := nrows.Scan(&n.ID, &n.TenantID, &n.DisputeID, &n.Author, &n.Text, &n.CreatedAt); err != nil {
			return nil, fmt.Errorf("postgres: scan note: %w", err)
		}
		notes[n.DisputeID] = append(notes[n.DisputeID], n)
	}
	if err := nrows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: read notes: %w", err)
	}
	out := make([]*domain.Dispute, len(heads))
	for i, h := range heads {
		out[i] = toDispute(h, notes[h.ID])
	}
	return out, nil
}

// CountUnresolved implements ports.DisputeRepo.
func (s *Store) CountUnresolved(ctx context.Context) (int64, error) {
	var n int64
	if err := s.q(ctx).QueryRow(ctx, sqlCountUnresolved).Scan(&n); err != nil {
		return 0, fmt.Errorf("postgres: count unresolved disputes: %w", err)
	}
	return n, nil
}

// Save implements ports.DisputeRepo. The dispute and its notes are written in one transaction
// (it joins the caller's when there is one). A stale Version gives ErrVersionConflict; a second
// active dispute on an invoice gives ErrActiveExists. On success d.Version is the stored version.
func (s *Store) Save(ctx context.Context, d *domain.Dispute) error {
	row, err := toDisputeRow(d)
	if err != nil {
		return err
	}
	if row.Version < 1 {
		row.Version = 1
	}
	newVersion := d.Version
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		q := s.q(ctx)
		tag, err := q.Exec(ctx, sqlUpdateDispute, row.TenantID, row.ID, row.State, row.Outcome,
			row.CreditMinor, row.ResolvedBy, row.ResolvedAt, row.UpdatedAt, row.Version)
		if err != nil {
			return mapWriteError(fmt.Errorf("postgres: update dispute: %w", err))
		}
		if tag.RowsAffected() == 1 {
			newVersion = int(row.Version) + 1
		} else {
			var exists bool
			if err := q.QueryRow(ctx, sqlDisputeExists, row.TenantID, row.ID).Scan(&exists); err != nil {
				return fmt.Errorf("postgres: check dispute: %w", err)
			}
			if exists {
				return ports.ErrVersionConflict
			}
			if _, err := q.Exec(ctx, sqlInsertDispute, row.TenantID, row.ID, row.InvoiceID, row.Reason,
				row.AmountMinor, row.Currency, row.State, row.Outcome, row.CreditMinor, row.OpenedBy,
				row.ResolvedBy, row.ResolvedAt, row.CreatedAt, row.UpdatedAt, row.Version); err != nil {
				return mapWriteError(fmt.Errorf("postgres: insert dispute: %w", err))
			}
			newVersion = int(row.Version)
		}
		for _, n := range d.Notes {
			nr := toNoteRow(d.TenantID, d.ID, n)
			if _, err := q.Exec(ctx, sqlInsertNote, nr.TenantID, nr.ID, nr.DisputeID, nr.Author, nr.Text, nr.CreatedAt); err != nil {
				return fmt.Errorf("postgres: insert note: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	d.Version = newVersion
	return nil
}

// Append implements ports.AuditLog.
func (s *Store) Append(ctx context.Context, e ports.AuditEntry) error {
	detail, err := detailJSON(e.Detail)
	if err != nil {
		return err
	}
	if _, err := s.q(ctx).Exec(ctx, sqlInsertAudit, e.TenantID, e.DisputeID, e.Action, e.Actor,
		e.RequestID, detail, e.CreatedAt.UTC()); err != nil {
		return fmt.Errorf("postgres: append audit: %w", err)
	}
	return nil
}
