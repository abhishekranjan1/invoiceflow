//go:build integration

package inbox

import (
	"context"
	"os"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
)

// Needs DATABASE_URL pointing at a disposable database.
func TestPostgresStore(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := db.NewPool(ctx, db.Config{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, q := range []string{
		`DROP TABLE IF EXISTS processed_events`,
		`CREATE TABLE processed_events (
			event_id text NOT NULL, consumer text NOT NULL,
			processed_at timestamptz NOT NULL DEFAULT now(),
			PRIMARY KEY (event_id, consumer))`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DROP TABLE IF EXISTS processed_events`) })

	s := NewPostgres(pool)
	if seen, err := s.Seen(ctx, "e1", "c"); err != nil || seen {
		t.Fatalf("seen=%v err=%v", seen, err)
	}
	for i := 0; i < 2; i++ { // recording twice is fine
		if err := s.Record(ctx, "e1", "c"); err != nil {
			t.Fatal(err)
		}
	}
	if seen, _ := s.Seen(ctx, "e1", "c"); !seen {
		t.Fatal("not seen after Record")
	}
	if seen, _ := s.Seen(ctx, "e1", "other"); seen {
		t.Fatal("other consumer sees it")
	}
	// A rolled-back transaction leaves no record.
	tm := db.NewTxManager(pool)
	_ = tm.WithTx(ctx, func(ctx context.Context) error {
		if err := s.Record(ctx, "e2", "c"); err != nil {
			return err
		}
		return context.Canceled
	})
	if seen, _ := s.Seen(ctx, "e2", "c"); seen {
		t.Fatal("rolled-back record visible")
	}
}
