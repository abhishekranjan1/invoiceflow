//go:build integration

package idempotency

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
)

// Needs DATABASE_URL pointing at a disposable database; the table is the one services copy.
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
		`DROP TABLE IF EXISTS idempotency_keys`,
		`CREATE TABLE idempotency_keys (
			tenant_id TEXT NOT NULL, key TEXT NOT NULL, request_hash TEXT NOT NULL,
			status INTEGER NOT NULL DEFAULT 0, content_type TEXT NOT NULL DEFAULT '',
			body BYTEA NOT NULL DEFAULT ''::bytea, created_at TIMESTAMPTZ NOT NULL,
			PRIMARY KEY (tenant_id, key))`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DROP TABLE IF EXISTS idempotency_keys`) })

	clk := clock.NewFake(time.Now().UTC())
	s := NewPostgres(pool, clk)

	if _, started, err := s.Begin(ctx, "t", "k", "h1", time.Hour); err != nil || !started {
		t.Fatalf("first Begin: started=%v err=%v", started, err)
	}
	if rec, started, err := s.Begin(ctx, "t", "k", "h1", time.Hour); err != nil || started || rec.Done || rec.RequestHash != "h1" {
		t.Fatalf("running: %+v started=%v err=%v", rec, started, err)
	}
	want := Response{Status: 201, ContentType: "application/json", Body: []byte(`{"id":"x"}`)}
	if err := s.Complete(ctx, "t", "k", want); err != nil {
		t.Fatal(err)
	}
	rec, started, err := s.Begin(ctx, "t", "k", "h1", time.Hour)
	if err != nil || started || !rec.Done || rec.Response.Status != 201 || string(rec.Response.Body) != `{"id":"x"}` {
		t.Fatalf("done: %+v started=%v err=%v", rec, started, err)
	}
	if _, started, _ := s.Begin(ctx, "other", "k", "h1", time.Hour); !started {
		t.Fatal("tenants must not share keys")
	}
	clk.Advance(2 * time.Hour)
	if _, started, err := s.Begin(ctx, "t", "k", "h2", time.Hour); err != nil || !started {
		t.Fatalf("expired key should start again: started=%v err=%v", started, err)
	}
	if err := s.Complete(ctx, "t", "never", want); err == nil {
		t.Fatal("Complete on unknown key should fail")
	}
}
