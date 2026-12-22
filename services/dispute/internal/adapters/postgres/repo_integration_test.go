//go:build integration

package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/migrations"
)

// testStore applies the real migration into a private schema and returns a store on it.
func testStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("dispute_it_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		admin.Close()
	})
	up, err := migrations.FS.ReadFile("0001_init.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(up)); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	order, err := migrations.FS.ReadFile("0003_list_order.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(order)); err != nil {
		t.Fatalf("apply list-order migration: %v", err)
	}
	return New(pool), pool
}

func newDispute(id, tenant, invoice string) *domain.Dispute {
	d, err := domain.New(id, tenant, invoice, "wrong total", domain.Money{Amount: 5000, Currency: "USD"}, "u1", t0)
	if err != nil {
		panic(err)
	}
	return d
}

func TestIntegrationSaveGetRoundTrip(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	d := newDispute("dsp_1", "t1", "inv_1")
	if err := s.Save(ctx, d); err != nil {
		t.Fatal(err)
	}
	if d.Version != 1 {
		t.Fatalf("version after insert = %d", d.Version)
	}
	if err := d.AddNote("nte_1", "u1", "first", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := d.StartReview("u2", t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := d.AddNote("nte_2", "u2", "second", t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := d.Resolve(domain.OutcomeSettled, &domain.Money{Amount: 2000, Currency: "USD"}, "u2", t0.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, d); err != nil {
		t.Fatal(err)
	}
	if d.Version != 2 {
		t.Fatalf("version after update = %d", d.Version)
	}
	got, err := s.Get(ctx, "t1", "dsp_1")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.StateResolved || got.Outcome != domain.OutcomeSettled || got.Credit == nil ||
		got.Credit.Amount != 2000 || got.Version != 2 || got.ResolvedBy != "u2" || got.ResolvedAt == nil {
		t.Fatalf("got %+v", got)
	}
	if len(got.Notes) != 2 || got.Notes[0].ID != "nte_1" || got.Notes[1].ID != "nte_2" {
		t.Fatalf("notes %+v", got.Notes)
	}
}

func TestIntegrationTenantIsolation(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.Save(ctx, newDispute("dsp_1", "t1", "inv_1")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, "t2", "dsp_1"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("other tenant Get = %v", err)
	}
	if _, err := s.ActiveByInvoice(ctx, "t2", "inv_1"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("other tenant Active = %v", err)
	}
	if _, err := s.LatestByInvoice(ctx, "t2", "inv_1"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("other tenant Latest = %v", err)
	}
	// the same invoice id in another tenant is a separate invoice
	if err := s.Save(ctx, newDispute("dsp_2", "t2", "inv_1")); err != nil {
		t.Fatalf("same invoice, other tenant: %v", err)
	}
}

func TestIntegrationOneActiveDisputePerInvoice(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	first := newDispute("dsp_1", "t1", "inv_1")
	if err := s.Save(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, newDispute("dsp_2", "t1", "inv_1")); !errors.Is(err, ports.ErrActiveExists) {
		t.Fatalf("second active = %v", err)
	}
	// once resolved, a new dispute may open and Latest/Active tell them apart
	if err := first.StartReview("u2", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := first.Resolve(domain.OutcomeRejected, nil, "u2", t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := newDispute("dsp_2", "t1", "inv_1")
	second.CreatedAt, second.UpdatedAt = t0.Add(time.Hour), t0.Add(time.Hour)
	if err := s.Save(ctx, second); err != nil {
		t.Fatal(err)
	}
	if a, err := s.ActiveByInvoice(ctx, "t1", "inv_1"); err != nil || a.ID != "dsp_2" {
		t.Fatalf("active = %+v, %v", a, err)
	}
	if l, err := s.LatestByInvoice(ctx, "t1", "inv_1"); err != nil || l.ID != "dsp_2" {
		t.Fatalf("latest = %+v, %v", l, err)
	}
}

func TestIntegrationVersionConflict(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if err := s.Save(ctx, newDispute("dsp_1", "t1", "inv_1")); err != nil {
		t.Fatal(err)
	}
	a, _ := s.Get(ctx, "t1", "dsp_1")
	b, _ := s.Get(ctx, "t1", "dsp_1")
	if err := a.StartReview("u2", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := b.AddNote("nte_1", "u3", "late", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, b); !errors.Is(err, ports.ErrVersionConflict) {
		t.Fatalf("stale save = %v", err)
	}
	got, _ := s.Get(ctx, "t1", "dsp_1")
	if len(got.Notes) != 0 {
		t.Fatalf("a failed save must not leave its note: %+v", got.Notes)
	}
}

func TestIntegrationUnitOfWorkRollsBackDisputeAndAudit(t *testing.T) {
	s, pool := testStore(t)
	ctx := context.Background()
	boom := errors.New("boom")
	err := s.Do(ctx, func(ctx context.Context) error {
		if err := s.Save(ctx, newDispute("dsp_1", "t1", "inv_1")); err != nil {
			return err
		}
		if err := s.Append(ctx, ports.AuditEntry{TenantID: "t1", DisputeID: "dsp_1", Action: "dispute.opened",
			Actor: "u1", RequestID: "req_1", Detail: map[string]any{"k": "v"}, CreatedAt: t0}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("Do = %v", err)
	}
	var disputes, audits int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM disputes").Scan(&disputes); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM dispute_audit").Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if disputes != 0 || audits != 0 {
		t.Fatalf("after rollback disputes=%d audits=%d", disputes, audits)
	}
}

func TestIntegrationAuditAppendOnly(t *testing.T) {
	s, pool := testStore(t)
	ctx := context.Background()
	if err := s.Save(ctx, newDispute("dsp_1", "t1", "inv_1")); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(ctx, ports.AuditEntry{TenantID: "t1", DisputeID: "dsp_1", Action: "dispute.opened",
		Actor: "u1", RequestID: "req_1", Detail: map[string]any{"amount": 5000}, CreatedAt: t0}); err != nil {
		t.Fatal(err)
	}
	var action, detail string
	if err := pool.QueryRow(ctx, "SELECT action, detail::text FROM dispute_audit WHERE tenant_id = $1 AND dispute_id = $2",
		"t1", "dsp_1").Scan(&action, &detail); err != nil {
		t.Fatal(err)
	}
	if action != "dispute.opened" || detail != `{"amount": 5000}` {
		t.Fatalf("audit row = %q %q", action, detail)
	}
	if _, err := pool.Exec(ctx, "UPDATE dispute_audit SET actor = 'x'"); err == nil {
		t.Fatal("the audit trail must refuse updates")
	}
}

func listIDs(t *testing.T, s *Store, tenant string, f ports.ListFilter) string {
	t.Helper()
	got, err := s.List(context.Background(), tenant, f)
	if err != nil {
		t.Fatal(err)
	}
	var out string
	for i, d := range got {
		if i > 0 {
			out += ","
		}
		out += d.ID
	}
	return out
}

func TestIntegrationListNewestFirstWithKeysetAndFilter(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	// dsp_a and dsp_b share a created_at, so the id breaks the tie (descending).
	for i, c := range []struct {
		id, inv string
		min     int
	}{{"dsp_a", "inv_1", 0}, {"dsp_b", "inv_2", 0}, {"dsp_c", "inv_3", 5}} {
		d := newDispute(c.id, "t1", c.inv)
		d.CreatedAt = t0.Add(time.Duration(c.min) * time.Minute)
		d.UpdatedAt = d.CreatedAt
		if err := s.Save(ctx, d); err != nil {
			t.Fatalf("save %d: %v", i, err)
		}
	}
	if err := s.Save(ctx, newDispute("dsp_x", "t2", "inv_1")); err != nil {
		t.Fatal(err)
	}
	if got := listIDs(t, s, "t1", ports.ListFilter{}); got != "dsp_c,dsp_b,dsp_a" {
		t.Fatalf("order = %s", got)
	}
	// keyset: continue after dsp_c, then after dsp_b (same instant as dsp_a)
	if got := listIDs(t, s, "t1", ports.ListFilter{Keyset: ports.Keyset{BeforeCreatedAt: t0.Add(5 * time.Minute), BeforeID: "dsp_c"}}); got != "dsp_b,dsp_a" {
		t.Fatalf("after dsp_c = %s", got)
	}
	if got := listIDs(t, s, "t1", ports.ListFilter{Keyset: ports.Keyset{BeforeCreatedAt: t0, BeforeID: "dsp_b"}, Limit: 1}); got != "dsp_a" {
		t.Fatalf("after dsp_b = %s", got)
	}
	if got := listIDs(t, s, "t1", ports.ListFilter{Limit: 2}); got != "dsp_c,dsp_b" {
		t.Fatalf("limit 2 = %s", got)
	}
	// state filter and notes
	b, err := s.Get(ctx, "t1", "dsp_b")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.AddNote("nte_1", "u1", "called", t0); err != nil {
		t.Fatal(err)
	}
	if err := b.StartReview("u1", t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got := listIDs(t, s, "t1", ports.ListFilter{State: domain.StateUnderReview}); got != "dsp_b" {
		t.Fatalf("under_review = %s", got)
	}
	rows, err := s.List(ctx, "t1", ports.ListFilter{State: domain.StateUnderReview})
	if err != nil || len(rows) != 1 || len(rows[0].Notes) != 1 || rows[0].Notes[0].Text != "called" {
		t.Fatalf("listed notes = %+v, %v", rows, err)
	}
	// tenant isolation
	if got := listIDs(t, s, "t2", ports.ListFilter{}); got != "dsp_x" {
		t.Fatalf("t2 sees %s", got)
	}
	if got := listIDs(t, s, "nobody", ports.ListFilter{}); got != "" {
		t.Fatalf("unknown tenant sees %s", got)
	}
}

func TestIntegrationCountUnresolved(t *testing.T) {
	s, _ := testStore(t)
	ctx := context.Background()
	if n, err := s.CountUnresolved(ctx); err != nil || n != 0 {
		t.Fatalf("empty table: n=%d err=%v", n, err)
	}
	// Two tenants, one open, one under review, one resolved: the gauge counts across tenants
	// and leaves the resolved one out.
	open := newDispute("dsp_1", "t1", "inv_1")
	review := newDispute("dsp_2", "t2", "inv_2")
	done := newDispute("dsp_3", "t1", "inv_3")
	for _, d := range []*domain.Dispute{open, review, done} {
		if err := s.Save(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := review.StartReview("u2", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, review); err != nil {
		t.Fatal(err)
	}
	if err := done.Resolve(domain.OutcomeRejected, nil, "u2", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(ctx, done); err != nil {
		t.Fatal(err)
	}
	n, err := s.CountUnresolved(ctx)
	if err != nil || n != 2 {
		t.Fatalf("unresolved = %d, err=%v; want 2", n, err)
	}
}
