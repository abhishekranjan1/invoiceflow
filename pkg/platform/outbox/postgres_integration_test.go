//go:build integration

package outbox

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

type collect struct{ ids []string }

func (c *collect) Publish(_ context.Context, e eventbus.Envelope) error {
	c.ids = append(c.ids, e.ID)
	return nil
}

// Needs DATABASE_URL pointing at a disposable database; the table is outbox.sql.
func TestPostgresStore(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.NewPool(ctx, db.Config{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ddl, err := os.ReadFile("outbox.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DROP TABLE IF EXISTS outbox`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(ddl)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DROP TABLE IF EXISTS outbox`) })

	store := NewPostgres(pool)
	w := NewWriter(store)
	tm := db.NewTxManager(pool)

	// A rolled-back transaction leaves no row.
	boom := errors.New("boom")
	err = tm.WithTx(ctx, func(ctx context.Context) error {
		if err := w.Add(ctx, "x.y", env(t, "rolled", "x.y")); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if n, _ := store.CountPending(ctx); n != 0 {
		t.Fatalf("pending after rollback = %d", n)
	}

	// A committed one is relayed in order.
	for _, id := range []string{"a", "b", "c"} {
		if err := tm.WithTx(ctx, func(ctx context.Context) error { return w.Add(ctx, "x.y", env(t, id, "x.y")) }); err != nil {
			t.Fatal(err)
		}
	}
	pub := &collect{}
	r := NewRelay(store, pub, WithTx(tm), WithBatchSize(2))
	for i := 0; i < 2; i++ {
		if _, err := r.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(pub.ids) != 3 || pub.ids[0] != "a" || pub.ids[2] != "c" {
		t.Fatalf("published = %v", pub.ids)
	}
	if n, _ := store.CountPending(ctx); n != 0 {
		t.Fatalf("pending = %d", n)
	}
}
