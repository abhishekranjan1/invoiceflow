//go:build integration

package postgres_test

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
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/adapters/postgres"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/ports"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/migrations"
)

var (
	migrateOnce sync.Once
	migrateErr  error
)

// env applies the migrations once and returns a store on a pool, plus a context for a tenant that
// no other test uses (names carry the test name and the time), so tests do not see each other's rows.
func env(t *testing.T) (*postgres.Store, *postgres.UnitOfWork, context.Context) {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrateOnce.Do(func() { migrateErr = migrate.Run(ctx, url, migrations.Files, ".") })
	if migrateErr != nil {
		t.Fatalf("migrate: %v", migrateErr)
	}
	pool, err := db.NewPool(ctx, db.Config{URL: url, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	tenant := fmt.Sprintf("t-%s-%d", t.Name(), time.Now().UnixNano())
	return postgres.NewStore(pool), postgres.NewUnitOfWork(pool), reqctx.WithTenantID(ctx, tenant)
}

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func usd(n int64) domain.Money { return domain.Money{Amount: n, Currency: "USD"} }

var seq int

func newCustomer(t *testing.T, s *postgres.Store, ctx context.Context, name string) *domain.Customer {
	t.Helper()
	seq++
	c, err := domain.NewCustomer(fmt.Sprintf("cus_%s_%d_%d", t.Name(), time.Now().UnixNano(), seq), name, "", time.Now().UTC().Truncate(time.Microsecond))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveCustomer(ctx, c); err != nil {
		t.Fatal(err)
	}
	return c
}

func newInvoice(t *testing.T, cust, number string, due time.Time, created time.Time) *domain.Invoice {
	t.Helper()
	seq++
	inv, err := domain.NewInvoice(domain.NewInvoiceParams{
		ID: fmt.Sprintf("inv_%s_%d_%d", t.Name(), time.Now().UnixNano(), seq), CustomerID: cust, Number: number,
		IssueDate: day(2026, 11, 1), DueDate: due, Currency: "USD", CreatedAt: created,
		Lines: []domain.Line{
			{Description: "Widgets", Quantity: 3, UnitPrice: usd(1250)},
			{Description: "Support", Quantity: 1, UnitPrice: usd(99999)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := inv.Issue(); err != nil {
		t.Fatal(err)
	}
	return inv
}

func TestSaveAndGetRoundTrip(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "Atlas Supply")
	inv := newInvoice(t, c.ID, "INV-1", day(2026, 12, 31), time.Now().UTC().Truncate(time.Microsecond))
	if err := s.Save(ctx, inv); err != nil {
		t.Fatal(err)
	}
	if inv.Version != 1 {
		t.Fatalf("a new invoice keeps version 1, got %d", inv.Version)
	}
	got, err := s.Get(ctx, inv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Number != "INV-1" || got.Status != domain.StatusOpen || len(got.Lines) != 2 || got.Version != 1 {
		t.Fatalf("%+v", got)
	}
	if got.Lines[0].UnitPrice != usd(1250) || got.Lines[1].UnitPrice != usd(99999) || got.Lines[0].Quantity != 3 {
		t.Fatalf("lines %+v", got.Lines)
	}
	if !got.DueDate.Equal(day(2026, 12, 31)) || !got.CreatedAt.Equal(inv.CreatedAt) || got.Payments == nil {
		t.Fatalf("dates or payments: %+v", got)
	}
	byNum, err := s.GetByNumber(ctx, "INV-1")
	if err != nil || byNum.ID != inv.ID {
		t.Fatalf("by number: %v %v", byNum, err)
	}
	if _, err := s.Get(ctx, "inv_missing"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if _, err := s.GetByNumber(ctx, "INV-404"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestUpdateBumpsVersionAndDetectsConflict(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "A")
	inv := newInvoice(t, c.ID, "INV-1", day(2026, 12, 31), time.Now().UTC())
	if err := s.Save(ctx, inv); err != nil {
		t.Fatal(err)
	}
	stale, _ := s.Get(ctx, inv.ID)

	if _, err := inv.RecordPaymentWithID("pay_a_"+inv.ID, usd(1000), time.Now().UTC().Truncate(time.Microsecond)); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, inv); err != nil {
		t.Fatal(err)
	}
	if inv.Version != 2 {
		t.Fatalf("version after update %d, want 2", inv.Version)
	}
	got, _ := s.Get(ctx, inv.ID)
	if got.Status != domain.StatusPartiallyPaid || len(got.Payments) != 1 || got.Payments[0].Amount != usd(1000) || got.Version != 2 {
		t.Fatalf("%+v", got)
	}
	if len(got.Lines) != 2 {
		t.Fatalf("lines must be kept, got %d", len(got.Lines))
	}

	if err := stale.Void(); err != nil {
		t.Fatal(err)
	}
	before := stale.Version
	if err := s.Save(ctx, stale); !errors.Is(err, ports.ErrVersionConflict) {
		t.Fatalf("want ErrVersionConflict, got %v", err)
	}
	if stale.Version != before {
		t.Fatal("a failed save must not change the version")
	}
	if again, _ := s.Get(ctx, inv.ID); again.Status != domain.StatusPartiallyPaid {
		t.Fatal("the conflicting save must change nothing")
	}
}

func TestDuplicateNumberIsPerTenant(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "A")
	if err := s.Save(ctx, newInvoice(t, c.ID, "INV-1", day(2026, 12, 31), time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, newInvoice(t, c.ID, "INV-1", day(2026, 12, 31), time.Now().UTC())); !errors.Is(err, ports.ErrDuplicateNumber) {
		t.Fatalf("want ErrDuplicateNumber, got %v", err)
	}
	// Another tenant may use the same number.
	other := reqctx.WithTenantID(context.Background(), "other-"+reqctx.TenantID(ctx))
	oc := newCustomer(t, s, other, "B")
	if err := s.Save(other, newInvoice(t, oc.ID, "INV-1", day(2026, 12, 31), time.Now().UTC())); err != nil {
		t.Fatalf("same number in another tenant: %v", err)
	}
}

func TestTenantIsolation(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "Mine")
	inv := newInvoice(t, c.ID, "INV-1", day(2026, 12, 31), time.Now().UTC())
	if err := s.Save(ctx, inv); err != nil {
		t.Fatal(err)
	}
	other := reqctx.WithTenantID(context.Background(), "other-"+reqctx.TenantID(ctx))
	if _, err := s.Get(other, inv.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("other tenant must not see the invoice: %v", err)
	}
	if _, err := s.GetCustomer(other, c.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("other tenant must not see the customer: %v", err)
	}
	if l, err := s.List(other, ports.Filter{}); err != nil || len(l) != 0 {
		t.Fatalf("list in other tenant: %v %v", l, err)
	}
	if _, err := s.Get(context.Background(), inv.ID); err == nil {
		t.Fatal("a context without a tenant must be refused")
	}
}

func TestListKeysetPagingAndFilters(t *testing.T) {
	s, _, ctx := env(t)
	a, b := newCustomer(t, s, ctx, "Alpha"), newCustomer(t, s, ctx, "Beta")
	base := time.Now().UTC().Truncate(time.Second)
	var all []*domain.Invoice
	for i := 0; i < 5; i++ {
		cust := a.ID
		if i%2 == 1 {
			cust = b.ID
		}
		inv := newInvoice(t, cust, fmt.Sprintf("INV-%d", i), day(2026, 12, 31), base.Add(time.Duration(i/2)*time.Second)) // pairs share created_at
		all = append(all, inv)
		if err := s.Save(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	// Walk the pages of two and expect every invoice once, in (created_at, id) order.
	var seen []string
	var key ports.Keyset
	for page := 0; page < 10; page++ {
		rows, err := s.List(ctx, ports.Filter{Keyset: key, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			seen = append(seen, r.Number)
		}
		if len(rows) < 2 {
			break
		}
		last := rows[len(rows)-1]
		key = ports.Keyset{AfterCreatedAt: last.CreatedAt, AfterID: last.ID}
	}
	if len(seen) != 5 {
		t.Fatalf("paging saw %v", seen)
	}
	uniq := map[string]bool{}
	for _, n := range seen {
		uniq[n] = true
	}
	if len(uniq) != 5 {
		t.Fatalf("duplicates or gaps while paging: %v", seen)
	}
	if rows, _ := s.List(ctx, ports.Filter{CustomerID: b.ID}); len(rows) != 2 {
		t.Fatalf("customer filter: %d", len(rows))
	}
	if rows, _ := s.List(ctx, ports.Filter{Number: "INV-3"}); len(rows) != 1 || rows[0].Number != "INV-3" {
		t.Fatalf("number filter: %v", rows)
	}
	if rows, _ := s.List(ctx, ports.Filter{Status: domain.StatusDraft}); len(rows) != 0 {
		t.Fatalf("status filter: %d", len(rows))
	}
	if rows, _ := s.List(ctx, ports.Filter{Status: domain.StatusOpen}); len(rows) != 5 {
		t.Fatalf("status filter open: %d", len(rows))
	}
	if rows, _ := s.List(ctx, ports.Filter{}); len(rows) != 5 {
		t.Fatalf("limit 0 must mean no limit, got %d", len(rows))
	}
	_ = all
}

func TestListOverdue(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "A")
	today := day(2026, 12, 20)
	save := func(number string, due time.Time, mutate func(*domain.Invoice)) {
		inv := newInvoice(t, c.ID, number, due, time.Now().UTC())
		if mutate != nil {
			mutate(inv)
		}
		if err := s.Save(ctx, inv); err != nil {
			t.Fatal(err)
		}
	}
	save("PAST-OPEN", day(2026, 12, 1), nil)
	save("DUE-TODAY", today, nil)
	save("FUTURE", day(2027, 1, 15), nil)
	save("PAST-PART", day(2026, 12, 1), func(i *domain.Invoice) {
		if _, err := i.RecordPaymentWithID("pay_p_"+i.ID, usd(100), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	})
	save("PAST-PAID", day(2026, 12, 1), func(i *domain.Invoice) {
		if _, err := i.RecordPaymentWithID("pay_q_"+i.ID, i.Total(), time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
	})
	save("PAST-VOID", day(2026, 12, 1), func(i *domain.Invoice) {
		if err := i.Void(); err != nil {
			t.Fatal(err)
		}
	})
	names := func(rows []*domain.Invoice) map[string]bool {
		m := map[string]bool{}
		for _, r := range rows {
			m[r.Number] = true
		}
		return m
	}
	yes, no := true, false
	rows, err := s.List(ctx, ports.Filter{Overdue: &yes, Today: today.Add(15 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if got := names(rows); len(got) != 2 || !got["PAST-OPEN"] || !got["PAST-PART"] {
		t.Fatalf("overdue=true: %v", got)
	}
	rows, _ = s.List(ctx, ports.Filter{Overdue: &no, Today: today})
	if got := names(rows); len(got) != 4 || got["PAST-OPEN"] || got["PAST-PART"] {
		t.Fatalf("overdue=false: %v", got)
	}
	// Each answer must agree with the domain rule.
	for _, r := range mustList(t, s, ctx) {
		want := r.IsOverdue(today)
		rowsYes, _ := s.List(ctx, ports.Filter{Overdue: &yes, Today: today, Number: r.Number})
		if (len(rowsYes) == 1) != want {
			t.Errorf("%s: SQL overdue=%v, domain %v", r.Number, len(rowsYes) == 1, want)
		}
	}
}

func mustList(t *testing.T, s *postgres.Store, ctx context.Context) []*domain.Invoice {
	t.Helper()
	rows, err := s.List(ctx, ports.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestCustomers(t *testing.T) {
	s, _, ctx := env(t)
	base := time.Now().UTC().Truncate(time.Second)
	mk := func(i int, name, email string) *domain.Customer {
		c, err := domain.NewCustomer(fmt.Sprintf("cus_%s_%d", t.Name(), i), name, email, base.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveCustomer(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	atlas := mk(1, "Atlas Supply", "ap@atlas.example")
	mk(2, "ATLAS Freight", "")
	mk(3, "100% Real_Co", "")

	got, err := s.GetCustomer(ctx, atlas.ID)
	if err != nil || got.Email != "ap@atlas.example" || got.Version != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if rows, _ := s.ListCustomers(ctx, ports.CustomerFilter{Query: "atlas"}); len(rows) != 2 {
		t.Fatalf("case-insensitive query: %d", len(rows))
	}
	if rows, _ := s.ListCustomers(ctx, ports.CustomerFilter{Query: "%"}); len(rows) != 1 {
		t.Fatalf("a percent sign is plain text: %d", len(rows))
	}
	if rows, _ := s.ListCustomers(ctx, ports.CustomerFilter{Query: "_"}); len(rows) != 1 {
		t.Fatalf("an underscore is plain text: %d", len(rows))
	}
	first, _ := s.ListCustomers(ctx, ports.CustomerFilter{Limit: 2})
	next, _ := s.ListCustomers(ctx, ports.CustomerFilter{Limit: 2, Keyset: ports.Keyset{AfterCreatedAt: first[1].CreatedAt, AfterID: first[1].ID}})
	if len(first) != 2 || len(next) != 1 || next[0].Name != "100% Real_Co" {
		t.Fatalf("paging: %d then %d", len(first), len(next))
	}

	stale := *got
	got.Name = "Atlas Supply Ltd"
	if err := s.SaveCustomer(ctx, got); err != nil || got.Version != 2 {
		t.Fatalf("update: %v version %d", err, got.Version)
	}
	if err := s.SaveCustomer(ctx, &stale); !errors.Is(err, ports.ErrVersionConflict) {
		t.Fatalf("want ErrVersionConflict, got %v", err)
	}
}

func TestUnitOfWorkRollsBackEverything(t *testing.T) {
	s, uow, ctx := env(t)
	c := newCustomer(t, s, ctx, "A")
	boom := errors.New("boom")
	var id string
	err := uow.Do(ctx, func(ctx context.Context) error {
		inv := newInvoice(t, c.ID, "INV-RB", day(2026, 12, 31), time.Now().UTC())
		id = inv.ID
		if err := s.Save(ctx, inv); err != nil {
			return err
		}
		if _, err := s.Get(ctx, id); err != nil {
			return fmt.Errorf("must see its own write: %w", err)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("want boom, got %v", err)
	}
	if _, err := s.Get(ctx, id); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("rolled back invoice must be gone: %v", err)
	}
	var committed string
	if err := uow.Do(ctx, func(ctx context.Context) error {
		inv := newInvoice(t, c.ID, "INV-OK", day(2026, 12, 31), time.Now().UTC())
		committed = inv.ID
		return s.Save(ctx, inv)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, committed); err != nil {
		t.Fatalf("committed invoice: %v", err)
	}
}

func TestConcurrentUpdatesOneWins(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "A")
	inv := newInvoice(t, c.ID, "INV-1", day(2026, 12, 31), time.Now().UTC())
	if err := s.Save(ctx, inv); err != nil {
		t.Fatal(err)
	}
	const n = 4
	errs := make(chan error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cp, err := s.Get(ctx, inv.ID)
			if err != nil {
				errs <- err
				return
			}
			cp.Status = domain.StatusVoid
			errs <- s.Save(ctx, cp)
		}()
	}
	wg.Wait()
	close(errs)
	ok, conflicts := 0, 0
	for err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ports.ErrVersionConflict):
			conflicts++
		default:
			t.Fatalf("unexpected: %v", err)
		}
	}
	if ok < 1 || ok+conflicts != n {
		t.Fatalf("ok=%d conflicts=%d", ok, conflicts)
	}
	if got, _ := s.Get(ctx, inv.ID); got.Version != 1+ok {
		t.Fatalf("version %d after %d successful saves", got.Version, ok)
	}
}

func TestCreditsRoundTripAndBalance(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "Credit Co")
	inv := newInvoice(t, c.ID, "INV-CR1", day(2026, 12, 31), time.Now().UTC().Truncate(time.Microsecond))
	if err := s.Save(ctx, inv); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	got, err := s.Get(ctx, inv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, applied, err := got.ApplyCredit("crd_"+inv.ID, "dsp_1", "settled", usd(7550), at); err != nil || !applied {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	if err := s.Save(ctx, got); err != nil {
		t.Fatal(err)
	}
	back, err := s.Get(ctx, inv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Credits) != 1 || back.Credits[0].Amount != usd(7550) || back.Credits[0].DisputeID != "dsp_1" ||
		back.Credits[0].Outcome != "settled" || !back.Credits[0].CreatedAt.Equal(at) {
		t.Fatalf("credits %+v", back.Credits)
	}
	if back.Balance() != usd(inv.Total().Amount-7550) || back.Status != domain.StatusPartiallyPaid {
		t.Fatalf("balance %v status %s", back.Balance(), back.Status)
	}
	// Saving again keeps a single row, and the list sees the credit too.
	if err := s.Save(ctx, back); err != nil {
		t.Fatal(err)
	}
	rows := mustList(t, s, ctx)
	if len(rows) != 1 || len(rows[0].Credits) != 1 {
		t.Fatalf("list %+v", rows)
	}
}

// The unique (tenant, dispute) constraint is the last line of defence: a second credit for the
// same dispute, even under a new id, is not stored.
func TestOneCreditPerDisputeInTheDatabase(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "Dup Co")
	inv := newInvoice(t, c.ID, "INV-CR2", day(2026, 12, 31), time.Now().UTC().Truncate(time.Microsecond))
	if err := s.Save(ctx, inv); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	a, _ := s.Get(ctx, inv.ID)
	if _, _, err := a.ApplyCredit("crd_a_"+inv.ID, "dsp_same", "settled", usd(1000), at); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, a); err != nil {
		t.Fatal(err)
	}
	// Forge a second credit for the same dispute under another id, bypassing the domain guard.
	b, _ := s.Get(ctx, inv.ID)
	b.Credits = append(b.Credits, domain.Credit{ID: "crd_b_" + inv.ID, DisputeID: "dsp_same", Amount: usd(1000), Outcome: "settled", CreatedAt: at})
	if err := s.Save(ctx, b); err != nil {
		t.Fatal(err)
	}
	back, _ := s.Get(ctx, inv.ID)
	if len(back.Credits) != 1 || back.Credits[0].ID != "crd_a_"+inv.ID {
		t.Fatalf("credits %+v", back.Credits)
	}
}

func TestCreditsAreTenantScopedAndCountInOverdue(t *testing.T) {
	s, _, ctx := env(t)
	c := newCustomer(t, s, ctx, "Tenant Co")
	inv := newInvoice(t, c.ID, "INV-CR3", day(2026, 12, 1), time.Now().UTC().Truncate(time.Microsecond))
	if err := s.Save(ctx, inv); err != nil {
		t.Fatal(err)
	}
	g, _ := s.Get(ctx, inv.ID)
	if _, _, err := g.ApplyCredit("crd_t_"+inv.ID, "dsp_t", "upheld", usd(1000), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, g); err != nil {
		t.Fatal(err)
	}
	other := reqctx.WithTenantID(context.Background(), "another-tenant-"+inv.ID)
	if _, err := s.Get(other, inv.ID); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("other tenant sees the invoice: %v", err)
	}
	// Still owed after a part credit: overdue. SQL and domain must agree.
	yes := true
	today := day(2026, 12, 20)
	rows, err := s.List(ctx, ports.Filter{Overdue: &yes, Today: today})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	// Credits that cover the whole total leave nothing owed: not overdue, whatever the status says.
	full := rows[0]
	full.Credits = append(full.Credits, domain.Credit{ID: "crd_u_" + inv.ID, DisputeID: "dsp_u", Amount: full.Balance(), Outcome: "upheld", CreatedAt: time.Now().UTC()})
	if err := s.Save(ctx, full); err != nil {
		t.Fatal(err)
	}
	rows, err = s.List(ctx, ports.Filter{Overdue: &yes, Today: today})
	if err != nil || len(rows) != 0 {
		t.Fatalf("a fully credited invoice is overdue: rows=%d err=%v", len(rows), err)
	}
}
