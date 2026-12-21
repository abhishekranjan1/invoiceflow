package idempotency

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// Postgres stores keys in the table every service copies into its own migration:
//
//	idempotency_keys(tenant_id, key, request_hash, status, content_type, body, created_at)
//
// with primary key (tenant_id, key). status is 0 while the first request runs.
type Postgres struct {
	q   db.Querier
	clk clock.Clock
}

// NewPostgres returns a store over q (a pool; the keys must commit apart from the request's own transaction).
func NewPostgres(q db.Querier, clk clock.Clock) *Postgres { return &Postgres{q: q, clk: clk} }

// Begin implements Store. An expired row is deleted first, then the claim is an INSERT that
// loses cleanly to a concurrent one (ON CONFLICT DO NOTHING).
func (p *Postgres) Begin(ctx context.Context, tenant, key, requestHash string, ttl time.Duration) (Record, bool, error) {
	now := p.clk.Now()
	if _, err := p.q.Exec(ctx,
		`DELETE FROM idempotency_keys WHERE tenant_id = $1 AND key = $2 AND created_at <= $3`,
		tenant, key, now.Add(-ttl)); err != nil {
		return Record{}, false, err
	}
	tag, err := p.q.Exec(ctx,
		`INSERT INTO idempotency_keys (tenant_id, key, request_hash, status, content_type, body, created_at)
		 VALUES ($1, $2, $3, 0, '', ''::bytea, $4)
		 ON CONFLICT (tenant_id, key) DO NOTHING`,
		tenant, key, requestHash, now)
	if err != nil {
		return Record{}, false, err
	}
	if tag.RowsAffected() == 1 {
		return Record{}, true, nil
	}
	rec, ok, err := p.Get(ctx, tenant, key)
	if err != nil {
		return Record{}, false, err
	}
	if !ok { // deleted between the insert and the read (expired and swept): ask the caller to retry
		return Record{}, false, errx.NewUnavailable("idempotency.retry", "idempotency key changed, retry")
	}
	return rec, false, nil
}

// Complete implements Store.
func (p *Postgres) Complete(ctx context.Context, tenant, key string, resp Response) error {
	tag, err := p.q.Exec(ctx,
		`UPDATE idempotency_keys SET status = $3, content_type = $4, body = $5
		 WHERE tenant_id = $1 AND key = $2`,
		tenant, key, resp.Status, resp.ContentType, resp.Body)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errx.NewNotFound("idempotency.not_found", "idempotency key was not started")
	}
	return nil
}

// Get implements Store.
func (p *Postgres) Get(ctx context.Context, tenant, key string) (Record, bool, error) {
	var rec Record
	err := p.q.QueryRow(ctx,
		`SELECT request_hash, status, content_type, body FROM idempotency_keys
		 WHERE tenant_id = $1 AND key = $2`, tenant, key).
		Scan(&rec.RequestHash, &rec.Response.Status, &rec.Response.ContentType, &rec.Response.Body)
	if errors.Is(err, pgx.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	rec.Done = rec.Response.Status != 0
	return rec, true, nil
}
