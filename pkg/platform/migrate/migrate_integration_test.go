//go:build integration

package migrate

import (
	"context"
	"os"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
)

// Needs a real Postgres: DATABASE_URL must point at an empty, disposable database.
func TestRunAppliesTwiceSafely(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	fsys := fstest.MapFS{
		"m/0001_t.up.sql":   {Data: []byte("create table if not exists migrate_it (id int);")},
		"m/0001_t.down.sql": {Data: []byte("drop table if exists migrate_it;")},
	}
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := Run(ctx, dsn, fsys, "m"); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var n int
	if err := conn.QueryRow(ctx, "select count(*) from migrate_it").Scan(&n); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(ctx, "drop table if exists migrate_it; drop table if exists schema_migrations;")
	})
}
