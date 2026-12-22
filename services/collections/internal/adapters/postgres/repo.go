package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

const planColumns = `id, tenant_id, invoice_id, overdue_since, next_step, next_send_at, status`

const reminderColumns = `id, tenant_id, plan_id, invoice_id, step, due_at, state,
    suppression_reason, resume_at, lease_until, attempts`

// Every statement is a named constant with numbered parameters, and every one is scoped by
// tenant_id ($1).
const (
	sqlInsertPlan = `INSERT INTO reminder_plans
    (id, tenant_id, invoice_id, overdue_since, next_step, next_send_at, status)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (tenant_id, invoice_id) DO NOTHING`

	sqlInsertReminder = `INSERT INTO reminders
    (id, tenant_id, plan_id, invoice_id, step, due_at, state, suppression_reason, resume_at, lease_until, attempts)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
ON CONFLICT (id) DO NOTHING`

	// Due: scheduled and due, or suppressed with a resume time that has passed; and not leased
	// at $2. SKIP LOCKED makes a second replica pass over rows another one is leasing. The
	// ordering key matches the in-memory fake (resume time for a suppressed row, else due time).
	sqlLeaseDue = `WITH due AS (
    SELECT id FROM reminders
    WHERE tenant_id = $1
      AND (lease_until IS NULL OR lease_until <= $2)
      AND ((state = 'scheduled' AND due_at <= $2)
        OR (state = 'suppressed' AND resume_at IS NOT NULL AND resume_at <= $2))
    ORDER BY CASE WHEN state = 'suppressed' THEN resume_at ELSE due_at END, id
    LIMIT $3
    FOR UPDATE SKIP LOCKED
)
UPDATE reminders r
SET lease_until = $4, updated_at = now(), version = r.version + 1
FROM due
WHERE r.tenant_id = $1 AND r.id = due.id
RETURNING r.id, r.tenant_id, r.plan_id, r.invoice_id, r.step, r.due_at, r.state,
    r.suppression_reason, r.resume_at, r.lease_until, r.attempts`

	sqlSaveReminder = `UPDATE reminders
SET due_at = $3, state = $4, suppression_reason = $5, resume_at = $6, lease_until = $7,
    attempts = $8, updated_at = now(), version = version + 1
WHERE tenant_id = $1 AND id = $2`

	sqlGetReminder = `SELECT ` + reminderColumns + ` FROM reminders WHERE tenant_id = $1 AND id = $2`

	sqlListForInvoice = `SELECT ` + reminderColumns + ` FROM reminders
WHERE tenant_id = $1 AND invoice_id = $2 ORDER BY step`

	// $2 is '' (any state); $3 says whether a keyset was given. The row-value compare matches the
	// index reminders_list_idx. $6 is the page size, where zero or less means no limit.
	sqlListReminders = `SELECT ` + reminderColumns + ` FROM reminders
WHERE tenant_id = $1
  AND ($2::text = '' OR state = $2)
  AND (NOT $3::boolean OR (due_at, id) < ($4::timestamptz, $5::text))
ORDER BY due_at DESC, id DESC
LIMIT NULLIF(GREATEST($6::bigint, 0), 0)`

	sqlGetPlan = `SELECT ` + planColumns + ` FROM reminder_plans WHERE tenant_id = $1 AND id = $2`

	sqlSavePlan = `UPDATE reminder_plans
SET next_step = $3, next_send_at = $4, status = $5, updated_at = now(), version = version + 1
WHERE tenant_id = $1 AND id = $2`

	sqlListPlans = `SELECT ` + planColumns + ` FROM reminder_plans
WHERE tenant_id = $1 AND ($2 = '' OR status = $2) ORDER BY created_at, id`
)

// Repo implements ports.PlanRepo. Each call uses the transaction in the context when there is
// one (db.QuerierFromContext), otherwise the pool.
type Repo struct {
	q  db.Querier
	tx *db.TxManager
}

var _ ports.PlanRepo = (*Repo)(nil)

// NewRepo builds the repository over a pool (or any Querier) and the transaction manager.
func NewRepo(q db.Querier, tx *db.TxManager) *Repo { return &Repo{q: q, tx: tx} }

func (r *Repo) querier(ctx context.Context) db.Querier { return db.QuerierFromContext(ctx, r.q) }

func tenant(ctx context.Context) (string, error) {
	t := reqctx.TenantID(ctx)
	if t == "" {
		return "", errx.NewInvalid("collections.tenant_required", "a tenant is required")
	}
	return t, nil
}

// UpsertPlan inserts the plan and its reminders in one transaction, unless the invoice already
// has a plan (then it changes nothing and returns false). The rows carry the context's tenant.
func (r *Repo) UpsertPlan(ctx context.Context, plan domain.Plan, reminders []domain.Reminder) (bool, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return false, err
	}
	var created bool
	err = r.tx.WithTx(ctx, func(ctx context.Context) error {
		q := r.querier(ctx)
		p := planToRow(plan)
		tag, err := q.Exec(ctx, sqlInsertPlan, p.ID, tid, p.InvoiceID, p.OverdueSince, p.NextStep, p.NextSendAt, p.Status)
		if err != nil {
			return fmt.Errorf("collections: insert plan: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return nil
		}
		created = true
		for _, rem := range reminders {
			x := reminderToRow(rem)
			if _, err := q.Exec(ctx, sqlInsertReminder, x.ID, tid, x.PlanID, x.InvoiceID, x.Step, x.DueAt,
				x.State, x.SuppressionReason, x.ResumeAt, x.LeaseUntil, x.Attempts); err != nil {
				return fmt.Errorf("collections: insert reminder %s: %w", x.ID, err)
			}
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	return created, nil
}

// LeaseDue leases up to limit due reminders until now+leaseFor, in one statement inside a
// transaction (joining the caller's when there is one). Rows another replica holds are skipped.
func (r *Repo) LeaseDue(ctx context.Context, now time.Time, limit int, leaseFor time.Duration) ([]domain.Reminder, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, nil
	}
	var out []domain.Reminder
	err = r.tx.WithTx(ctx, func(ctx context.Context) error {
		rows, err := r.querier(ctx).Query(ctx, sqlLeaseDue, tid, now.UTC(), limit, now.Add(leaseFor).UTC())
		if err != nil {
			return fmt.Errorf("collections: lease due: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			x, err := scanReminder(rows)
			if err != nil {
				return err
			}
			out = append(out, reminderFromRow(x))
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	// RETURNING has no order; hand them back in due order.
	sort.Slice(out, func(i, j int) bool {
		a, b := dueKey(out[i]), dueKey(out[j])
		if !a.Equal(b) {
			return a.Before(b)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func dueKey(r domain.Reminder) time.Time {
	if r.State == domain.ReminderSuppressed {
		return r.ResumeAt
	}
	return r.DueAt
}

// Save writes a reminder's state.
func (r *Repo) Save(ctx context.Context, rem domain.Reminder) error {
	tid, err := tenant(ctx)
	if err != nil {
		return err
	}
	x := reminderToRow(rem)
	tag, err := r.querier(ctx).Exec(ctx, sqlSaveReminder, tid, x.ID, x.DueAt, x.State, x.SuppressionReason,
		x.ResumeAt, x.LeaseUntil, x.Attempts)
	if err != nil {
		return fmt.Errorf("collections: save reminder %s: %w", x.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return errx.NewNotFound("reminder.not_found", "reminder not found")
	}
	return nil
}

// GetReminder returns one reminder.
func (r *Repo) GetReminder(ctx context.Context, id string) (domain.Reminder, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return domain.Reminder{}, err
	}
	x, err := scanReminder(r.querier(ctx).QueryRow(ctx, sqlGetReminder, tid, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Reminder{}, errx.NewNotFound("reminder.not_found", "reminder not found")
	}
	if err != nil {
		return domain.Reminder{}, err
	}
	return reminderFromRow(x), nil
}

// GetPlan returns one plan.
func (r *Repo) GetPlan(ctx context.Context, id string) (domain.Plan, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return domain.Plan{}, err
	}
	x, err := scanPlan(r.querier(ctx).QueryRow(ctx, sqlGetPlan, tid, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Plan{}, errx.NewNotFound("plan.not_found", "plan not found")
	}
	if err != nil {
		return domain.Plan{}, err
	}
	return planFromRow(x), nil
}

// SavePlan writes a plan's progress.
func (r *Repo) SavePlan(ctx context.Context, p domain.Plan) error {
	tid, err := tenant(ctx)
	if err != nil {
		return err
	}
	x := planToRow(p)
	tag, err := r.querier(ctx).Exec(ctx, sqlSavePlan, tid, x.ID, x.NextStep, x.NextSendAt, x.Status)
	if err != nil {
		return fmt.Errorf("collections: save plan %s: %w", x.ID, err)
	}
	if tag.RowsAffected() == 0 {
		return errx.NewNotFound("plan.not_found", "plan not found")
	}
	return nil
}

// ListForInvoice returns an invoice's reminders in step order.
func (r *Repo) ListForInvoice(ctx context.Context, invoiceID string) ([]domain.Reminder, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.querier(ctx).Query(ctx, sqlListForInvoice, tid, invoiceID)
	if err != nil {
		return nil, fmt.Errorf("collections: list reminders: %w", err)
	}
	defer rows.Close()
	var out []domain.Reminder
	for rows.Next() {
		x, err := scanReminder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, reminderFromRow(x))
	}
	return out, rows.Err()
}

// ListPlans returns plans in creation order; an empty status means all.
func (r *Repo) ListPlans(ctx context.Context, status domain.PlanStatus) ([]domain.Plan, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.querier(ctx).Query(ctx, sqlListPlans, tid, string(status))
	if err != nil {
		return nil, fmt.Errorf("collections: list plans: %w", err)
	}
	defer rows.Close()
	var out []domain.Plan
	for rows.Next() {
		x, err := scanPlan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, planFromRow(x))
	}
	return out, rows.Err()
}

// ListReminders returns reminders across invoices, latest due first.
func (r *Repo) ListReminders(ctx context.Context, f ports.ReminderFilter) ([]domain.Reminder, error) {
	tid, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := r.querier(ctx).Query(ctx, sqlListReminders, tid, string(f.State), f.IsSet(), f.BeforeDueAt.UTC(), f.BeforeID, f.Limit)
	if err != nil {
		return nil, fmt.Errorf("collections: list reminders: %w", err)
	}
	defer rows.Close()
	var out []domain.Reminder
	for rows.Next() {
		x, err := scanReminder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, reminderFromRow(x))
	}
	return out, rows.Err()
}

func scanReminder(row pgx.Row) (reminderRow, error) {
	var x reminderRow
	err := row.Scan(&x.ID, &x.TenantID, &x.PlanID, &x.InvoiceID, &x.Step, &x.DueAt, &x.State,
		&x.SuppressionReason, &x.ResumeAt, &x.LeaseUntil, &x.Attempts)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return x, fmt.Errorf("collections: scan reminder: %w", err)
	}
	return x, err
}

func scanPlan(row pgx.Row) (planRow, error) {
	var x planRow
	err := row.Scan(&x.ID, &x.TenantID, &x.InvoiceID, &x.OverdueSince, &x.NextStep, &x.NextSendAt, &x.Status)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return x, fmt.Errorf("collections: scan plan: %w", err)
	}
	return x, err
}

// EventRecorderFactory builds the event recorder that writes through q, which is the unit of
// work's transaction, so the outgoing command commits with the reminder state.
type EventRecorderFactory func(q db.Querier) ports.EventRecorder

// UnitOfWork implements ports.UnitOfWork with a database transaction.
type UnitOfWork struct {
	tx     *db.TxManager
	repo   *Repo
	events EventRecorderFactory
}

var _ ports.UnitOfWork = (*UnitOfWork)(nil)

// NewUnitOfWork builds the unit of work. The factory supplies the Events recorder handed to fn.
func NewUnitOfWork(tx *db.TxManager, repo *Repo, events EventRecorderFactory) *UnitOfWork {
	return &UnitOfWork{tx: tx, repo: repo, events: events}
}

// Do runs fn in a transaction (joining one already in ctx). fn gets the repository, which reads
// the transaction from the context, and an event recorder bound to the same transaction.
func (u *UnitOfWork) Do(ctx context.Context, fn func(ctx context.Context, r ports.Repos) error) error {
	if u.events == nil {
		return errors.New("collections: unit of work has no event recorder factory")
	}
	return u.tx.WithTx(ctx, func(ctx context.Context) error {
		q := db.QuerierFromContext(ctx, u.repo.q)
		return fn(ctx, ports.Repos{Plans: u.repo, Events: u.events(q)})
	})
}
