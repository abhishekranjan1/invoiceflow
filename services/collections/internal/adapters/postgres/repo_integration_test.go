//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/migrate"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
	"github.com/abhishekranjan1/invoiceflow/services/collections/migrations"
)

type noEvents struct{}

func (noEvents) RecordSend(context.Context, ports.SendReminderCommand) error { return nil }

// setup needs a disposable Postgres in DATABASE_URL. Each test uses its own tenant, so tests do
// not see each other's rows.
func setup(t *testing.T) (context.Context, *Repo, *UnitOfWork, *db.TxManager) {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	if err := migrate.Run(ctx, dsn, migrations.Files, "."); err != nil {
		t.Fatal(err)
	}
	pool, err := db.NewPool(ctx, db.Config{URL: dsn, MaxConns: 8})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tx := db.NewTxManager(pool)
	repo := NewRepo(pool, tx)
	uow := NewUnitOfWork(tx, repo, func(db.Querier) ports.EventRecorder { return noEvents{} })
	tenantCtx := reqctx.WithTenantID(ctx, fmt.Sprintf("ten_%d", time.Now().UnixNano()))
	return tenantCtx, repo, uow, tx
}

var due0 = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

// uid makes an invoice id unique per test tenant: plan ids are global (invoice ids are ULIDs in
// production), and every test shares one database.
func uid(ctx context.Context, name string) string { return name + "_" + reqctx.TenantID(ctx) }

func seed(t *testing.T, ctx context.Context, repo *Repo, invoice string) []domain.Reminder {
	t.Helper()
	invoice = uid(ctx, invoice)
	p, rs, err := domain.NewPlan("plan_"+invoice, reqctx.TenantID(ctx), invoice, due0.AddDate(0, 0, -1), domain.DefaultLadder())
	if err != nil {
		t.Fatal(err)
	}
	if created, err := repo.UpsertPlan(ctx, p, rs); err != nil || !created {
		t.Fatalf("UpsertPlan = %v, %v", created, err)
	}
	return rs
}

func TestIntegrationUpsertIsIdempotentAndTenantScoped(t *testing.T) {
	ctx, repo, _, _ := setup(t)
	seed(t, ctx, repo, "i1")
	p, rs, _ := domain.NewPlan("plan_"+uid(ctx, "i1")+"b", reqctx.TenantID(ctx), uid(ctx, "i1"), due0, domain.DefaultLadder())
	if created, err := repo.UpsertPlan(ctx, p, rs); err != nil || created {
		t.Fatalf("second UpsertPlan = %v, %v; want created=false", created, err)
	}
	if got, _ := repo.ListForInvoice(ctx, uid(ctx, "i1")); len(got) != 3 || got[0].Step != 1 {
		t.Fatalf("reminders = %+v", got)
	}
	other := reqctx.WithTenantID(context.Background(), "someone_else")
	if got, _ := repo.ListForInvoice(other, uid(ctx, "i1")); len(got) != 0 {
		t.Fatalf("another tenant sees %d reminders", len(got))
	}
}

func TestIntegrationTwoLeasersNeverShareARow(t *testing.T) {
	ctx, repo, _, _ := setup(t)
	for i := 0; i < 20; i++ {
		seed(t, ctx, repo, fmt.Sprintf("inv%02d", i))
	}
	now := due0.AddDate(0, 0, 30) // every step of every plan is due: 60 reminders
	var wg sync.WaitGroup
	results := make([][]domain.Reminder, 2)
	errs := make([]error, 2)
	for w := 0; w < 2; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				got, err := repo.LeaseDue(ctx, now, 7, time.Minute)
				if err != nil {
					errs[w] = err
					return
				}
				if len(got) == 0 {
					return
				}
				results[w] = append(results[w], got...)
			}
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e != nil {
			t.Fatal(e)
		}
	}
	seen := map[string]int{}
	for _, rs := range results {
		for _, r := range rs {
			seen[r.ID]++
		}
	}
	if len(seen) != 60 {
		t.Fatalf("leased %d distinct reminders, want 60", len(seen))
	}
	for id, n := range seen {
		if n != 1 {
			t.Errorf("%s leased %d times", id, n)
		}
	}
}

func TestIntegrationLeaseRulesAndOrder(t *testing.T) {
	ctx, repo, _, _ := setup(t)
	rs := seed(t, ctx, repo, "i1") // due day 1 (Dec 2), 7 (Dec 8), 14 (Dec 15)
	got, err := repo.LeaseDue(ctx, rs[0].DueAt.Add(-time.Second), 10, time.Minute)
	if err != nil || len(got) != 0 {
		t.Fatalf("lease before due = %v, %v", got, err)
	}
	now := rs[1].DueAt
	got, err = repo.LeaseDue(ctx, now, 10, time.Minute)
	if err != nil || len(got) != 2 || got[0].Step != 1 || got[1].Step != 2 || !got[0].LeaseUntil.Equal(now.Add(time.Minute)) {
		t.Fatalf("lease = %+v, %v", got, err)
	}
	if again, _ := repo.LeaseDue(ctx, now, 10, time.Minute); len(again) != 0 {
		t.Fatalf("leased rows leased again: %+v", again)
	}
	// Once the lease has expired they come back.
	if again, _ := repo.LeaseDue(ctx, now.Add(2*time.Minute), 10, time.Minute); len(again) != 2 {
		t.Fatalf("after expiry got %d, want 2", len(again))
	}
	// A suppressed reminder is leased only once its resume time has passed.
	r := got[0]
	r.LeaseUntil = time.Time{}
	if err := r.Suppress(domain.ReasonOutsideBusinessHours, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(ctx, r); err != nil {
		t.Fatal(err)
	}
	later := now.Add(10 * time.Minute)
	for _, x := range mustLease(t, ctx, repo, later) {
		if x.ID == r.ID {
			t.Fatal("suppressed reminder leased before ResumeAt")
		}
	}
	found := false
	for _, x := range mustLease(t, ctx, repo, now.Add(2*time.Hour)) {
		if x.ID == r.ID && x.State == domain.ReminderSuppressed && x.SuppressionReason == domain.ReasonOutsideBusinessHours {
			found = true
		}
	}
	if !found {
		t.Fatal("suppressed reminder not leased after ResumeAt")
	}
	saved, err := repo.GetReminder(ctx, r.ID)
	if err != nil || saved.State != domain.ReminderSuppressed {
		t.Fatalf("GetReminder = %+v, %v", saved, err)
	}
}

func mustLease(t *testing.T, ctx context.Context, repo *Repo, now time.Time) []domain.Reminder {
	t.Helper()
	got, err := repo.LeaseDue(ctx, now, 50, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestIntegrationUnitOfWorkRollsBack(t *testing.T) {
	ctx, repo, uow, _ := setup(t)
	rs := seed(t, ctx, repo, "i1")
	boom := errors.New("boom")
	err := uow.Do(ctx, func(ctx context.Context, r ports.Repos) error {
		x := rs[0]
		if err := x.MarkSending(); err != nil {
			return err
		}
		if err := r.Plans.Save(ctx, x); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if got, _ := repo.GetReminder(ctx, rs[0].ID); got.State != domain.ReminderScheduled {
		t.Fatalf("state = %s after rollback, want scheduled", got.State)
	}
	err = uow.Do(ctx, func(ctx context.Context, r ports.Repos) error {
		x := rs[0]
		_ = x.MarkSending()
		return r.Plans.Save(ctx, x)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.GetReminder(ctx, rs[0].ID); got.State != domain.ReminderSending {
		t.Fatalf("state = %s after commit, want sending", got.State)
	}
}

func TestIntegrationPlanSaveAndList(t *testing.T) {
	ctx, repo, _, _ := setup(t)
	seed(t, ctx, repo, "i1")
	p, err := repo.GetPlan(ctx, "plan_"+uid(ctx, "i1"))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Cancel(); err != nil {
		t.Fatal(err)
	}
	if err := repo.SavePlan(ctx, p); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.ListPlans(ctx, domain.PlanCancelled); len(got) != 1 || got[0].Status != domain.PlanCancelled {
		t.Fatalf("cancelled plans = %+v", got)
	}
	if got, _ := repo.ListPlans(ctx, domain.PlanActive); len(got) != 0 {
		t.Fatalf("active plans = %+v", got)
	}
	if got, _ := repo.ListPlans(ctx, ""); len(got) != 1 {
		t.Fatalf("all plans = %+v", got)
	}
}

func TestIntegrationListRemindersOrderKeysetAndTenant(t *testing.T) {
	ctx, repo, _, _ := setup(t)
	seed(t, ctx, repo, "a")
	seed(t, ctx, repo, "b") // same due dates as "a": the id breaks the tie
	all, err := repo.ListReminders(ctx, ports.ReminderFilter{})
	if err != nil || len(all) != 6 {
		t.Fatalf("ListReminders = %d, %v", len(all), err)
	}
	for i := 1; i < len(all); i++ {
		p, c := all[i-1], all[i]
		if c.DueAt.After(p.DueAt) || (c.DueAt.Equal(p.DueAt) && c.ID >= p.ID) {
			t.Fatalf("order broken between %s and %s", p.ID, c.ID)
		}
	}
	// walk the pages of 4 with the keyset and meet every row exactly once
	var walked []domain.Reminder
	var ks ports.Keyset
	for {
		page, err := repo.ListReminders(ctx, ports.ReminderFilter{Keyset: ks, Limit: 4})
		if err != nil {
			t.Fatal(err)
		}
		walked = append(walked, page...)
		if len(page) < 4 {
			break
		}
		last := page[len(page)-1]
		ks = ports.Keyset{BeforeDueAt: last.DueAt, BeforeID: last.ID}
	}
	if len(walked) != 6 {
		t.Fatalf("walked %d rows, want 6", len(walked))
	}
	for i := range walked {
		if walked[i].ID != all[i].ID {
			t.Fatalf("walk differs from the full list at %d: %s vs %s", i, walked[i].ID, all[i].ID)
		}
	}
	// state filter
	r := all[5]
	if err := r.MarkSending(); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(ctx, r); err != nil {
		t.Fatal(err)
	}
	if got, _ := repo.ListReminders(ctx, ports.ReminderFilter{State: domain.ReminderSending}); len(got) != 1 || got[0].ID != r.ID {
		t.Fatalf("sending = %+v", got)
	}
	if got, _ := repo.ListReminders(ctx, ports.ReminderFilter{State: domain.ReminderScheduled}); len(got) != 5 {
		t.Fatalf("scheduled = %d, want 5", len(got))
	}
	other := reqctx.WithTenantID(context.Background(), "someone_else")
	if got, err := repo.ListReminders(other, ports.ReminderFilter{}); err != nil || len(got) != 0 {
		t.Fatalf("another tenant sees %d reminders, %v", len(got), err)
	}
	if _, err := repo.ListReminders(context.Background(), ports.ReminderFilter{}); err == nil {
		t.Fatal("ListReminders without a tenant succeeded")
	}
}
