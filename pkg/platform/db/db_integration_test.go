//go:build integration

package db

import (
	"context"
	"errors"
	"os"
	"testing"
)

func testPool(t *testing.T) Pool {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	pool, err := NewPool(context.Background(), Config{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestIntegrationCommitAndRollback(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	if err := NewPinger(pool).Check(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "create table if not exists db_it (n int)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(ctx, "drop table if exists db_it") })
	m := NewTxManager(pool)

	if err := m.WithTx(ctx, func(ctx context.Context) error {
		_, err := QuerierFromContext(ctx, pool).Exec(ctx, "insert into db_it values (1)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("boom")
	if err := m.WithTx(ctx, func(ctx context.Context) error {
		if _, err := QuerierFromContext(ctx, pool).Exec(ctx, "insert into db_it values (2)"); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
	var n int
	if err := pool.QueryRow(ctx, "select count(*) from db_it").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows=%d err=%v (only the committed insert should remain)", n, err)
	}
}
