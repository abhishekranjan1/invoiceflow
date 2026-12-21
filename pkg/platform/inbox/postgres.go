package inbox

import (
	"context"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
)

// Postgres stores handled ids in the table every service copies into its migrations:
//
//	processed_events(event_id text, consumer text, processed_at timestamptz, primary key (event_id, consumer))
//
// Calls use the transaction carried by ctx when there is one, otherwise the pool.
type Postgres struct{ q db.Querier }

var _ Store = (*Postgres)(nil)

// NewPostgres returns a store over q (normally the pool).
func NewPostgres(q db.Querier) *Postgres { return &Postgres{q: q} }

// Seen implements Store.
func (p *Postgres) Seen(ctx context.Context, eventID, consumer string) (bool, error) {
	var seen bool
	err := db.QuerierFromContext(ctx, p.q).QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM processed_events WHERE event_id = $1 AND consumer = $2)`,
		eventID, consumer).Scan(&seen)
	return seen, err
}

// Record implements Store; a concurrent duplicate insert is ignored.
func (p *Postgres) Record(ctx context.Context, eventID, consumer string) error {
	_, err := db.QuerierFromContext(ctx, p.q).Exec(ctx,
		`INSERT INTO processed_events (event_id, consumer) VALUES ($1, $2)
		 ON CONFLICT (event_id, consumer) DO NOTHING`, eventID, consumer)
	return err
}
