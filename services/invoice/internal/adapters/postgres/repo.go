// Package postgres implements the invoice service's repositories and unit of work over pgx.
// Every statement is a named constant with numbered parameters and is scoped by tenant_id, taken
// from the request context. Repositories use the transaction in the context when there is one.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/ports"
)

// Conn is what a Store needs: a pool (or anything that can query and begin transactions).
type Conn interface {
	db.Querier
	db.Beginner
}

// Store implements ports.InvoiceRepo and ports.CustomerRepo.
type Store struct {
	q  db.Querier
	tx *db.TxManager
}

// NewStore returns a Store over conn, normally the *pgxpool.Pool.
func NewStore(conn Conn) *Store { return &Store{q: conn, tx: db.NewTxManager(conn)} }

var (
	_ ports.InvoiceRepo  = (*Store)(nil)
	_ ports.CustomerRepo = (*Store)(nil)
	_ ports.UnitOfWork   = (*UnitOfWork)(nil)
)

// UnitOfWork implements ports.UnitOfWork with db.TxManager.WithTx.
type UnitOfWork struct{ tx *db.TxManager }

// NewUnitOfWork returns a UnitOfWork that begins transactions on b, normally the pool.
func NewUnitOfWork(b db.Beginner) *UnitOfWork { return &UnitOfWork{tx: db.NewTxManager(b)} }

// Do runs fn in one transaction; repositories called with the ctx passed to fn share it.
func (u *UnitOfWork) Do(ctx context.Context, fn func(ctx context.Context) error) error {
	return u.tx.WithTx(ctx, fn)
}

const (
	invoiceCols = `i.id, i.customer_id, i.number, i.status, i.issue_date, i.due_date, i.currency, i.created_at, i.version`

	sqlGetInvoice = `SELECT ` + invoiceCols + `
FROM invoices i
WHERE i.tenant_id = $1 AND i.id = $2`

	sqlGetInvoiceByNumber = `SELECT ` + invoiceCols + `
FROM invoices i
WHERE i.tenant_id = $1 AND i.number = $2`

	sqlLinesFor = `SELECT invoice_id, id, position, description, quantity, amount_minor
FROM invoice_lines
WHERE tenant_id = $1 AND invoice_id = ANY($2)
ORDER BY invoice_id, position`

	// Payments keep the order they were added in: created_at is the insert time, the id breaks ties.
	sqlPaymentsFor = `SELECT invoice_id, id, amount_minor, paid_at
FROM payments
WHERE tenant_id = $1 AND invoice_id = ANY($2)
ORDER BY invoice_id, created_at, id`

	// Credits keep the order they were added in.
	sqlCreditsFor = `SELECT invoice_id, id, dispute_id, amount_minor, outcome, created_at
FROM credits
WHERE tenant_id = $1 AND invoice_id = ANY($2)
ORDER BY invoice_id, created_at, id`

	// Credits are append-only. A repeat save of the same credit, or a second credit for the same
	// dispute, is ignored (unique (tenant_id, dispute_id)): that is what makes crediting idempotent.
	sqlInsertCredit = `INSERT INTO credits (id, tenant_id, invoice_id, dispute_id, amount_minor, outcome, created_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT DO NOTHING`

	sqlInvoiceVersion = `SELECT version FROM invoices WHERE tenant_id = $1 AND id = $2`

	sqlUpdateInvoice = `UPDATE invoices
SET customer_id = $3, number = $4, status = $5, issue_date = $6, due_date = $7, currency = $8,
    updated_at = now(), version = version + 1
WHERE tenant_id = $1 AND id = $2 AND version = $9
RETURNING version`

	sqlInsertInvoice = `INSERT INTO invoices
    (id, tenant_id, customer_id, number, status, issue_date, due_date, currency, created_at, version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`

	sqlDeleteLines = `DELETE FROM invoice_lines WHERE tenant_id = $1 AND invoice_id = $2`

	sqlInsertLine = `INSERT INTO invoice_lines (id, tenant_id, invoice_id, position, description, quantity, amount_minor)
VALUES ($1, $2, $3, $4, $5, $6, $7)`

	// Payments are append-only in practice; a repeat save of the same payment rewrites it in place.
	// The WHERE keeps a payment id from another tenant or invoice from being touched: no row is
	// affected then and Save reports an error.
	sqlUpsertPayment = `INSERT INTO payments (id, tenant_id, invoice_id, amount_minor, paid_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (id) DO UPDATE
SET amount_minor = EXCLUDED.amount_minor, paid_at = EXCLUDED.paid_at
WHERE payments.tenant_id = EXCLUDED.tenant_id AND payments.invoice_id = EXCLUDED.invoice_id`

	// balanceOwed is true when line totals exceed the payments and credits. Totals are summed as numeric so a
	// large quantity times price cannot overflow here; the domain already refuses such invoices.
	balanceOwed = `(COALESCE((SELECT SUM(l.quantity::numeric * l.amount_minor)
                          FROM invoice_lines l WHERE l.tenant_id = i.tenant_id AND l.invoice_id = i.id), 0)
     - COALESCE((SELECT SUM(p.amount_minor)
                 FROM payments p WHERE p.tenant_id = i.tenant_id AND p.invoice_id = i.id), 0)
     - COALESCE((SELECT SUM(c.amount_minor)
                 FROM credits c WHERE c.tenant_id = i.tenant_id AND c.invoice_id = i.id), 0)) > 0`

	// Overdue is derived: money still owed on an open or part-paid invoice past its due date.
	overdueExpr = `(i.status IN ('open', 'partially_paid') AND i.due_date < $6::date AND ` + balanceOwed + `)`

	// $5 is '' (any), 'yes' (only overdue) or 'no' (only not overdue). $7 says whether a keyset
	// was given; $10 is the page size, where zero or less means no limit.
	sqlListInvoices = `SELECT ` + invoiceCols + `
FROM invoices i
WHERE i.tenant_id = $1
  AND ($2::text = '' OR i.customer_id = $2)
  AND ($3::text = '' OR i.status = $3)
  AND ($4::text = '' OR i.number = $4)
  AND ($5::text = '' OR (($5::text = 'yes') = ` + overdueExpr + `))
  AND (NOT $7::boolean OR (i.created_at, i.id) > ($8::timestamptz, $9::text))
ORDER BY i.created_at, i.id
LIMIT NULLIF(GREATEST($10::bigint, 0), 0)`

	sqlGetCustomer = `SELECT id, name, email, created_at, version FROM customers WHERE tenant_id = $1 AND id = $2`

	sqlCustomerVersion = `SELECT version FROM customers WHERE tenant_id = $1 AND id = $2`

	sqlUpdateCustomer = `UPDATE customers
SET name = $3, email = $4, updated_at = now(), version = version + 1
WHERE tenant_id = $1 AND id = $2 AND version = $5
RETURNING version`

	sqlInsertCustomer = `INSERT INTO customers (id, tenant_id, name, email, created_at, version)
VALUES ($1, $2, $3, $4, $5, $6)`

	// $2 is a case-insensitive substring of the name ('' matches all); strpos avoids LIKE escaping.
	sqlListCustomers = `SELECT id, name, email, created_at, version
FROM customers
WHERE tenant_id = $1
  AND ($2::text = '' OR strpos(lower(name), lower($2)) > 0)
  AND (NOT $3::boolean OR (created_at, id) > ($4::timestamptz, $5::text))
ORDER BY created_at, id
LIMIT NULLIF(GREATEST($6::bigint, 0), 0)`
)

var errNoTenant = errors.New("postgres: no tenant id in the context")

func (s *Store) querier(ctx context.Context) db.Querier { return db.QuerierFromContext(ctx, s.q) }

func tenant(ctx context.Context) (string, error) {
	t := reqctx.TenantID(ctx)
	if t == "" {
		return "", errNoTenant
	}
	return t, nil
}

// Get implements ports.InvoiceRepo.
func (s *Store) Get(ctx context.Context, id string) (*domain.Invoice, error) {
	return s.getOne(ctx, sqlGetInvoice, id)
}

// GetByNumber implements ports.InvoiceRepo.
func (s *Store) GetByNumber(ctx context.Context, number string) (*domain.Invoice, error) {
	return s.getOne(ctx, sqlGetInvoiceByNumber, number)
}

func (s *Store) getOne(ctx context.Context, query, arg string) (*domain.Invoice, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	q := s.querier(ctx)
	var h invoiceRow
	err = q.QueryRow(ctx, query, tid, arg).Scan(scanInvoiceHead(&h)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ports.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: read invoice: %w", err)
	}
	out, err := loadInvoices(ctx, q, tid, []invoiceRow{h})
	if err != nil {
		return nil, err
	}
	return out[0], nil
}

func scanInvoiceHead(h *invoiceRow) []any {
	return []any{&h.ID, &h.CustomerID, &h.Number, &h.Status, &h.IssueDate, &h.DueDate, &h.Currency, &h.CreatedAt, &h.Version}
}

// loadInvoices fetches the lines, payments and credits of all heads in three queries and builds the invoices
// in the order of heads.
func loadInvoices(ctx context.Context, q db.Querier, tid string, heads []invoiceRow) ([]*domain.Invoice, error) {
	if len(heads) == 0 {
		return []*domain.Invoice{}, nil
	}
	ids := make([]string, len(heads))
	for i, h := range heads {
		ids[i] = h.ID
	}
	lines := map[string][]lineRow{}
	rows, err := q.Query(ctx, sqlLinesFor, tid, ids)
	if err != nil {
		return nil, fmt.Errorf("postgres: read lines: %w", err)
	}
	for rows.Next() {
		var inv string
		var r lineRow
		if err := rows.Scan(&inv, &r.ID, &r.Position, &r.Description, &r.Quantity, &r.AmountMinor); err != nil {
			rows.Close()
			return nil, fmt.Errorf("postgres: scan line: %w", err)
		}
		lines[inv] = append(lines[inv], r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: read lines: %w", err)
	}
	pays := map[string][]paymentRow{}
	rows, err = q.Query(ctx, sqlPaymentsFor, tid, ids)
	if err != nil {
		return nil, fmt.Errorf("postgres: read payments: %w", err)
	}
	for rows.Next() {
		var inv string
		var r paymentRow
		if err := rows.Scan(&inv, &r.ID, &r.AmountMinor, &r.PaidAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("postgres: scan payment: %w", err)
		}
		pays[inv] = append(pays[inv], r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: read payments: %w", err)
	}
	credits := map[string][]creditRow{}
	rows, err = q.Query(ctx, sqlCreditsFor, tid, ids)
	if err != nil {
		return nil, fmt.Errorf("postgres: read credits: %w", err)
	}
	for rows.Next() {
		var inv string
		var r creditRow
		if err := rows.Scan(&inv, &r.ID, &r.DisputeID, &r.AmountMinor, &r.Outcome, &r.CreatedAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("postgres: scan credit: %w", err)
		}
		credits[inv] = append(credits[inv], r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: read credits: %w", err)
	}
	out := make([]*domain.Invoice, len(heads))
	for i, h := range heads {
		if out[i], err = invoiceFromRows(h, lines[h.ID], pays[h.ID], credits[h.ID]); err != nil {
			return nil, fmt.Errorf("postgres: invoice %s: %w", h.ID, err)
		}
	}
	return out, nil
}

// Save implements ports.InvoiceRepo. It runs in one transaction (joining the caller's when there
// is one): update the header guarded by the version, or insert when the id is new, then rewrite
// the lines, upsert the payments and insert new credits. inv.Version changes only when everything succeeded.
func (s *Store) Save(ctx context.Context, inv *domain.Invoice) error {
	tid, err := tenant(ctx)
	if err != nil {
		return err
	}
	for _, p := range inv.Payments {
		if p.ID == "" {
			return errors.New("postgres: a payment needs an id before it is saved")
		}
	}
	head, lines, pays, credits := invoiceToRows(inv)
	if head.Version < 1 {
		head.Version = 1
	}
	var newVersion int
	err = s.tx.WithTx(ctx, func(ctx context.Context) error {
		q := s.querier(ctx)
		v, isNew, err := writeInvoiceHead(ctx, q, tid, head)
		if err != nil {
			return err
		}
		newVersion = v
		if !isNew {
			if _, err := q.Exec(ctx, sqlDeleteLines, tid, head.ID); err != nil {
				return fmt.Errorf("postgres: replace lines: %w", err)
			}
		}
		for _, l := range lines {
			if _, err := q.Exec(ctx, sqlInsertLine, l.ID, tid, head.ID, l.Position, l.Description, l.Quantity, l.AmountMinor); err != nil {
				return fmt.Errorf("postgres: insert line: %w", err)
			}
		}
		for _, p := range pays {
			tag, err := q.Exec(ctx, sqlUpsertPayment, p.ID, tid, head.ID, p.AmountMinor, p.PaidAt)
			if err != nil {
				return fmt.Errorf("postgres: save payment: %w", err)
			}
			if tag.RowsAffected() == 0 {
				return fmt.Errorf("postgres: payment %s belongs to another invoice", p.ID)
			}
		}
		for _, c := range credits {
			if c.ID == "" {
				return errors.New("postgres: a credit needs an id before it is saved")
			}
			if _, err := q.Exec(ctx, sqlInsertCredit, c.ID, tid, head.ID, c.DisputeID, c.AmountMinor, c.Outcome, c.CreatedAt); err != nil {
				return fmt.Errorf("postgres: save credit: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	inv.Version = newVersion
	return nil
}

// writeInvoiceHead updates the header when the stored version matches, else inserts a new row.
// It returns the version now stored and whether the row is new.
func writeInvoiceHead(ctx context.Context, q db.Querier, tid string, h invoiceRow) (int, bool, error) {
	var v int
	err := q.QueryRow(ctx, sqlUpdateInvoice, tid, h.ID, h.CustomerID, h.Number, h.Status,
		h.IssueDate, h.DueDate, h.Currency, h.Version).Scan(&v)
	switch {
	case err == nil:
		return v, false, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, false, mapWriteErr(err, "update invoice")
	}
	// Nothing updated: either the id is unknown (insert) or the version moved on (conflict).
	var cur int
	err = q.QueryRow(ctx, sqlInvoiceVersion, tid, h.ID).Scan(&cur)
	if err == nil {
		return 0, false, ports.ErrVersionConflict
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return 0, false, fmt.Errorf("postgres: check invoice: %w", err)
	}
	if _, err := q.Exec(ctx, sqlInsertInvoice, h.ID, tid, h.CustomerID, h.Number, h.Status,
		h.IssueDate, h.DueDate, h.Currency, h.CreatedAt, h.Version); err != nil {
		return 0, false, mapWriteErr(err, "insert invoice")
	}
	return h.Version, true, nil
}

// mapWriteErr turns the unique violations Save can hit into the port's sentinels: the tenant and
// number key is a duplicate number, the primary key is another writer inserting the same id first.
func mapWriteErr(err error, what string) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		switch {
		case strings.HasSuffix(pe.ConstraintName, "_number_key"):
			return ports.ErrDuplicateNumber
		case strings.HasSuffix(pe.ConstraintName, "_pkey"):
			return ports.ErrVersionConflict
		}
	}
	return fmt.Errorf("postgres: %s: %w", what, err)
}

// List implements ports.InvoiceRepo.
func (s *Store) List(ctx context.Context, f ports.Filter) ([]*domain.Invoice, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	overdue := ""
	if f.Overdue != nil {
		overdue = "no"
		if *f.Overdue {
			overdue = "yes"
		}
	}
	after := time.Unix(0, 0).UTC()
	if f.IsSet() {
		after = f.AfterCreatedAt
	}
	q := s.querier(ctx)
	rows, err := q.Query(ctx, sqlListInvoices, tid, f.CustomerID, string(f.Status), f.Number, overdue,
		utcDay(f.Today), f.IsSet(), after, f.AfterID, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("postgres: list invoices: %w", err)
	}
	var heads []invoiceRow
	for rows.Next() {
		var h invoiceRow
		if err := rows.Scan(scanInvoiceHead(&h)...); err != nil {
			rows.Close()
			return nil, fmt.Errorf("postgres: scan invoice: %w", err)
		}
		heads = append(heads, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list invoices: %w", err)
	}
	return loadInvoices(ctx, q, tid, heads)
}

// GetCustomer implements ports.CustomerRepo.
func (s *Store) GetCustomer(ctx context.Context, id string) (*domain.Customer, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	var r customerRow
	err = s.querier(ctx).QueryRow(ctx, sqlGetCustomer, tid, id).Scan(&r.ID, &r.Name, &r.Email, &r.CreatedAt, &r.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ports.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("postgres: read customer: %w", err)
	}
	return customerFromRow(r), nil
}

// SaveCustomer implements ports.CustomerRepo with the same version rule as Save.
func (s *Store) SaveCustomer(ctx context.Context, c *domain.Customer) error {
	tid, err := tenant(ctx)
	if err != nil {
		return err
	}
	r := customerToRow(c)
	if r.Version < 1 {
		r.Version = 1
	}
	q := s.querier(ctx)
	var v int
	err = q.QueryRow(ctx, sqlUpdateCustomer, tid, r.ID, r.Name, r.Email, r.Version).Scan(&v)
	switch {
	case err == nil:
		c.Version = v
		return nil
	case !errors.Is(err, pgx.ErrNoRows):
		return mapWriteErr(err, "update customer")
	}
	var cur int
	err = q.QueryRow(ctx, sqlCustomerVersion, tid, r.ID).Scan(&cur)
	if err == nil {
		return ports.ErrVersionConflict
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("postgres: check customer: %w", err)
	}
	if _, err := q.Exec(ctx, sqlInsertCustomer, r.ID, tid, r.Name, r.Email, r.CreatedAt, r.Version); err != nil {
		return mapWriteErr(err, "insert customer")
	}
	c.Version = r.Version
	return nil
}

// ListCustomers implements ports.CustomerRepo.
func (s *Store) ListCustomers(ctx context.Context, f ports.CustomerFilter) ([]*domain.Customer, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	after := time.Unix(0, 0).UTC()
	if f.IsSet() {
		after = f.AfterCreatedAt
	}
	rows, err := s.querier(ctx).Query(ctx, sqlListCustomers, tid, f.Query, f.IsSet(), after, f.AfterID, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("postgres: list customers: %w", err)
	}
	defer rows.Close()
	out := []*domain.Customer{}
	for rows.Next() {
		var r customerRow
		if err := rows.Scan(&r.ID, &r.Name, &r.Email, &r.CreatedAt, &r.Version); err != nil {
			return nil, fmt.Errorf("postgres: scan customer: %w", err)
		}
		out = append(out, customerFromRow(r))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list customers: %w", err)
	}
	return out, nil
}
