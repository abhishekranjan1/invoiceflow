//go:build integration

package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/migrate"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
	"github.com/abhishekranjan1/invoiceflow/services/notification/migrations"
)

// testPool connects to DATABASE_URL (the notification migrations are applied to it first) and
// skips when it is unset.
func testPool(t *testing.T) db.Pool {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	if err := migrate.Run(context.Background(), url, migrations.Files, "."); err != nil {
		t.Fatal(err)
	}
	pool, err := db.NewPool(context.Background(), db.Config{URL: url, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newDelivery(id, cmd, invoice string) ports.Delivery {
	now := time.Now().UTC().Truncate(time.Microsecond)
	return ports.Delivery{
		ID: id, CommandID: cmd, InvoiceID: invoice, Step: 1, RecipientMasked: "a***@example.com",
		Status: ports.StatusSent, SentAt: &now, CreatedAt: now, UpdatedAt: now, Version: 1,
	}
}

func cleanup(t *testing.T, pool db.Pool, cmds ...string) {
	t.Helper()
	t.Cleanup(func() {
		for _, c := range cmds {
			_, _ = pool.Exec(context.Background(), "DELETE FROM deliveries WHERE command_id = $1", c)
			_, _ = pool.Exec(context.Background(), "DELETE FROM processed_commands WHERE command_id = $1", c)
		}
	})
}

func TestIntegrationInsertAndList(t *testing.T) {
	ctx := reqctx.WithTenantID(context.Background(), "it-tenant")
	pool := testPool(t)
	repo := NewRepo(pool)
	cleanup(t, pool, "it-cmd-1")

	d := newDelivery("it-dlv-1", "it-cmd-1", "it-inv-1")
	if err := repo.Insert(ctx, d); err != nil {
		t.Fatal(err)
	}
	got, err := repo.ListByInvoice(ctx, "it-inv-1")
	if err != nil || len(got) != 1 {
		t.Fatalf("rows=%d err=%v", len(got), err)
	}
	if got[0].Status != ports.StatusSent || got[0].TenantID != "it-tenant" || got[0].Error != "" {
		t.Fatalf("unexpected row %+v", got[0])
	}
	other, err := repo.ListByInvoice(reqctx.WithTenantID(ctx, "someone-else"), "it-inv-1")
	if err != nil || len(other) != 0 {
		t.Fatalf("another tenant must see nothing, got %d err=%v", len(other), err)
	}
}

func TestIntegrationDuplicateCommandIsConflict(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	repo := NewRepo(pool)
	cleanup(t, pool, "it-cmd-2")

	if err := repo.Insert(ctx, newDelivery("it-dlv-2", "it-cmd-2", "it-inv-2")); err != nil {
		t.Fatal(err)
	}
	err := repo.Insert(ctx, newDelivery("it-dlv-3", "it-cmd-2", "it-inv-2"))
	if errx.KindOf(err) != errx.KindConflict {
		t.Fatalf("want conflict, got %v", err)
	}
}

func TestIntegrationProcessedStore(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	repo := NewRepo(pool)
	cleanup(t, pool, "it-cmd-3")

	if seen, err := repo.Seen(ctx, "it-cmd-3"); err != nil || seen {
		t.Fatalf("seen=%v err=%v", seen, err)
	}
	for i := 0; i < 2; i++ { // marking twice is a no-op
		if err := repo.Mark(ctx, "it-cmd-3"); err != nil {
			t.Fatal(err)
		}
	}
	if seen, err := repo.Seen(ctx, "it-cmd-3"); err != nil || !seen {
		t.Fatalf("seen=%v err=%v", seen, err)
	}
}

func TestIntegrationUnitOfWorkRollsBack(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	repo := NewRepo(pool)
	uow := NewUnitOfWork(db.NewTxManager(pool))
	cleanup(t, pool, "it-cmd-4")

	boom := errors.New("boom")
	err := uow.Do(ctx, func(ctx context.Context) error {
		if err := repo.Insert(ctx, newDelivery("it-dlv-4", "it-cmd-4", "it-inv-4")); err != nil {
			return err
		}
		if err := repo.Mark(ctx, "it-cmd-4"); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
	if seen, err := repo.Seen(ctx, "it-cmd-4"); err != nil || seen {
		t.Fatalf("rolled-back mark must not persist: seen=%v err=%v", seen, err)
	}
	if rows, err := repo.ListByInvoice(ctx, "it-inv-4"); err != nil || len(rows) != 0 {
		t.Fatalf("rolled-back insert must not persist: rows=%d err=%v", len(rows), err)
	}

	if err := uow.Do(ctx, func(ctx context.Context) error {
		if err := repo.Insert(ctx, newDelivery("it-dlv-5", "it-cmd-4", "it-inv-4")); err != nil {
			return err
		}
		return repo.Mark(ctx, "it-cmd-4")
	}); err != nil {
		t.Fatal(err)
	}
	if seen, _ := repo.Seen(ctx, "it-cmd-4"); !seen {
		t.Fatal("committed mark must persist")
	}
}

type recordingRecorder struct{}

func (r recordingRecorder) RecordDelivered(context.Context, ports.ReminderDelivered) error {
	return nil
}
func (r recordingRecorder) RecordFailed(context.Context, ports.ReminderFailed) error { return nil }

func TestIntegrationContextRecorderUsesTransaction(t *testing.T) {
	pool := testPool(t)
	var seen db.Querier
	rec := NewContextRecorder(pool, func(q db.Querier) ports.EventRecorder {
		seen = q
		return recordingRecorder{}
	})
	ctx := context.Background()
	if err := db.NewTxManager(pool).WithTx(ctx, func(ctx context.Context) error {
		return rec.RecordDelivered(ctx, ports.ReminderDelivered{})
	}); err != nil {
		t.Fatal(err)
	}
	if seen == nil || seen == db.Querier(pool) {
		t.Fatal("recorder inside a transaction must be built from the transaction, not the pool")
	}
}
