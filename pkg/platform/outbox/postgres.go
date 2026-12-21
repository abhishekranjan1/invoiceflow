package outbox

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

// Postgres stores rows in the table of outbox.sql. Every call uses the transaction carried by
// ctx when there is one, otherwise the pool.
type Postgres struct{ q db.Querier }

var (
	_ Store          = (*Postgres)(nil)
	_ PendingCounter = (*Postgres)(nil)
)

// NewPostgres returns a store over q (normally the pool).
func NewPostgres(q db.Querier) *Postgres { return &Postgres{q: q} }

// Insert implements Store; inside db.TxManager.WithTx the row commits with the caller's change.
func (p *Postgres) Insert(ctx context.Context, subject string, env eventbus.Envelope) error {
	body, err := json.Marshal(env)
	if err != nil {
		return fmt.Errorf("outbox: marshal envelope: %w", err)
	}
	_, err = db.QuerierFromContext(ctx, p.q).Exec(ctx,
		`INSERT INTO outbox (subject, envelope) VALUES ($1, $2)`, subject, body)
	return err
}

// LockPending implements Store. Call it inside a transaction (Relay does with WithTx): the
// locks last until commit, and SKIP LOCKED lets a second relay take other rows.
func (p *Postgres) LockPending(ctx context.Context, limit int) ([]Row, error) {
	rows, err := db.QuerierFromContext(ctx, p.q).Query(ctx,
		`SELECT id, subject, envelope, attempts, COALESCE(last_error, '')
		   FROM outbox WHERE published_at IS NULL
		  ORDER BY id LIMIT $1 FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var r Row
		var body []byte
		if err := rows.Scan(&r.ID, &r.Subject, &body, &r.Attempts, &r.LastError); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(body, &r.Envelope); err != nil {
			return nil, fmt.Errorf("outbox: row %d envelope: %w", r.ID, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkPublished implements Store.
func (p *Postgres) MarkPublished(ctx context.Context, id int64) error {
	_, err := db.QuerierFromContext(ctx, p.q).Exec(ctx,
		`UPDATE outbox SET published_at = now() WHERE id = $1`, id)
	return err
}

// RecordFailure implements Store.
func (p *Postgres) RecordFailure(ctx context.Context, id int64, cause error) error {
	msg := ""
	if cause != nil {
		msg = cause.Error()
	}
	_, err := db.QuerierFromContext(ctx, p.q).Exec(ctx,
		`UPDATE outbox SET attempts = attempts + 1, last_error = $2 WHERE id = $1`, id, msg)
	return err
}

// CountPending implements PendingCounter.
func (p *Postgres) CountPending(ctx context.Context) (int, error) {
	var n int
	err := db.QuerierFromContext(ctx, p.q).QueryRow(ctx,
		`SELECT count(*) FROM outbox WHERE published_at IS NULL`).Scan(&n)
	return n, err
}
