package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app/fakes"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

var t0 = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

type env struct {
	svc *app.Service
	mem *fakes.Memory
	clk *clock.Fake
}

func newEnv() env {
	mem := fakes.NewMemory()
	clk := clock.NewFake(t0)
	return env{mem: mem, clk: clk, svc: app.New(app.Deps{
		Repo: mem, Audit: mem, Events: mem, UoW: mem, Clock: clk, IDs: mem,
	})}
}

func ctxAs(user, req string) context.Context {
	c := reqctx.WithTenantID(context.Background(), "ten_1")
	c = reqctx.WithUserID(c, user)
	return reqctx.WithRequestID(c, req)
}

func usd(n int64) domain.Money { return domain.Money{Amount: n, Currency: "USD"} }

func open(t *testing.T, e env, invoice string) *domain.Dispute {
	t.Helper()
	d, err := e.svc.OpenDispute(ctxAs("usr_fin", "req_1"), app.OpenInput{InvoiceID: invoice, Reason: "damaged", Amount: usd(1000)})
	if err != nil {
		t.Fatalf("OpenDispute: %v", err)
	}
	return d
}

func wantErr(t *testing.T, err error, kind errx.Kind, code string) {
	t.Helper()
	ae, ok := errx.As(err)
	if !ok || ae.Kind != kind || ae.Code != code {
		t.Fatalf("err = %v, want kind %s code %s", err, kind, code)
	}
}

func TestOpenDispute(t *testing.T) {
	e := newEnv()
	d := open(t, e, "inv_1")
	if d.ID != "dsp_0001" || d.State != domain.StateOpen || d.TenantID != "ten_1" || d.OpenedBy != "usr_fin" || !d.CreatedAt.Equal(t0) {
		t.Fatalf("dispute = %+v", d)
	}
	got, err := e.svc.GetDispute(ctxAs("usr_x", "r"), d.ID)
	if err != nil || got.InvoiceID != "inv_1" {
		t.Fatalf("GetDispute = %+v, %v", got, err)
	}
	audit := e.mem.AuditEntries()
	if len(audit) != 1 {
		t.Fatalf("audit = %+v", audit)
	}
	a := audit[0]
	if a.Action != "dispute.opened" || a.Actor != "usr_fin" || a.RequestID != "req_1" || a.DisputeID != d.ID ||
		a.TenantID != "ten_1" || !a.CreatedAt.Equal(t0) || a.Detail["invoice_id"] != "inv_1" || a.Detail["amount_minor"] != int64(1000) {
		t.Fatalf("audit entry = %+v", a)
	}
	evs := e.mem.Events()
	if len(evs) != 1 || evs[0].EventType() != "dispute.opened" {
		t.Fatalf("events = %+v", evs)
	}
}

func TestSecondActiveDisputeIsConflict(t *testing.T) {
	e := newEnv()
	open(t, e, "inv_1")
	_, err := e.svc.OpenDispute(ctxAs("usr_fin", "r"), app.OpenInput{InvoiceID: "inv_1", Reason: "again", Amount: usd(5)})
	wantErr(t, err, errx.KindConflict, "dispute.already_open")
	if len(e.mem.AuditEntries()) != 1 || len(e.mem.Events()) != 1 {
		t.Fatal("a refused open left audit or events behind")
	}
	// another invoice is fine
	open(t, e, "inv_2")
}

func TestOpenAgainAfterResolved(t *testing.T) {
	e := newEnv()
	d := open(t, e, "inv_1")
	if _, err := e.svc.Resolve(ctxAs("usr_fin", "r"), app.ResolveInput{DisputeID: d.ID, Outcome: domain.OutcomeRejected}); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(time.Hour)
	d2 := open(t, e, "inv_1")
	st, err := e.svc.StatusOf(ctxAs("usr_x", "r"), "inv_1")
	if err != nil || st.State != "open" || st.DisputeID != d2.ID {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

func TestSaveRaceMapsToAlreadyOpen(t *testing.T) {
	// the repo's unique index can fire even when the pre-check passed
	e := newEnv()
	open(t, e, "inv_1")
	svc := app.New(app.Deps{Repo: raceRepo{e.mem}, Audit: e.mem, Events: e.mem, UoW: e.mem, Clock: e.clk, IDs: e.mem})
	_, err := svc.OpenDispute(ctxAs("usr_fin", "r"), app.OpenInput{InvoiceID: "inv_1", Reason: "x", Amount: usd(5)})
	wantErr(t, err, errx.KindConflict, "dispute.already_open")
}

// raceRepo hides the existing dispute from ActiveByInvoice so Save has to refuse.
type raceRepo struct{ *fakes.Memory }

func (raceRepo) ActiveByInvoice(context.Context, string, string) (*domain.Dispute, error) {
	return nil, ports.ErrNotFound
}

func TestOpenInvalidInput(t *testing.T) {
	e := newEnv()
	cases := []app.OpenInput{
		{InvoiceID: "inv_1", Reason: " ", Amount: usd(5)},
		{InvoiceID: "inv_1", Reason: "x", Amount: usd(0)},
		{InvoiceID: "", Reason: "x", Amount: usd(5)},
	}
	for _, in := range cases {
		_, err := e.svc.OpenDispute(ctxAs("usr_fin", "r"), in)
		wantErr(t, err, errx.KindInvalid, "dispute.invalid_input")
	}
	_, err := e.svc.OpenDispute(reqctx.WithTenantID(context.Background(), "ten_1"), app.OpenInput{InvoiceID: "inv_1", Reason: "x", Amount: usd(5)})
	wantErr(t, err, errx.KindInvalid, "dispute.invalid_input") // no acting user
	_, err = e.svc.OpenDispute(context.Background(), app.OpenInput{InvoiceID: "inv_1", Reason: "x", Amount: usd(5)})
	wantErr(t, err, errx.KindInvalid, "dispute.invalid_input") // no tenant
	if len(e.mem.AuditEntries()) != 0 {
		t.Fatal("audit written for refused input")
	}
}

func TestReviewNoteResolveFlow(t *testing.T) {
	e := newEnv()
	d := open(t, e, "inv_1")
	e.clk.Advance(time.Hour)
	d, err := e.svc.StartReview(ctxAs("usr_rev", "req_2"), d.ID)
	if err != nil || d.State != domain.StateUnderReview {
		t.Fatalf("StartReview = %+v, %v", d, err)
	}
	d, err = e.svc.AddNote(ctxAs("usr_rev", "req_3"), d.ID, " called customer ")
	if err != nil || len(d.Notes) != 1 || d.Notes[0].ID != "nte_0002" || d.Notes[0].Text != "called customer" || d.Notes[0].Author != "usr_rev" {
		t.Fatalf("AddNote = %+v, %v", d, err)
	}
	credit := usd(400)
	d, err = e.svc.Resolve(ctxAs("usr_boss", "req_4"), app.ResolveInput{DisputeID: d.ID, Outcome: domain.OutcomeSettled, Credit: &credit})
	if err != nil || d.State != domain.StateResolved || d.Credit == nil || d.Credit.Amount != 400 {
		t.Fatalf("Resolve = %+v, %v", d, err)
	}
	stored, _ := e.svc.GetDispute(ctxAs("u", "r"), d.ID)
	if stored.State != domain.StateResolved || len(stored.Notes) != 1 || stored.ResolvedBy != "usr_boss" {
		t.Fatalf("stored = %+v", stored)
	}

	audit := e.mem.AuditEntries()
	wantActions := []string{"dispute.opened", "dispute.review_started", "dispute.note_added", "dispute.resolved"}
	wantActors := []string{"usr_fin", "usr_rev", "usr_rev", "usr_boss"}
	wantReqs := []string{"req_1", "req_2", "req_3", "req_4"}
	if len(audit) != 4 {
		t.Fatalf("audit = %+v", audit)
	}
	for i, a := range audit {
		if a.Action != wantActions[i] || a.Actor != wantActors[i] || a.RequestID != wantReqs[i] || a.DisputeID != d.ID {
			t.Errorf("audit[%d] = %+v", i, a)
		}
	}
	if audit[2].Detail["note_id"] != "nte_0002" || audit[3].Detail["outcome"] != "settled" || audit[3].Detail["credit_minor"] != int64(400) {
		t.Errorf("audit details = %+v / %+v", audit[2].Detail, audit[3].Detail)
	}
	if !audit[1].CreatedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("audit time = %v", audit[1].CreatedAt)
	}
	evs := e.mem.Events()
	if len(evs) != 2 || evs[1].EventType() != "dispute.resolved" {
		t.Fatalf("events = %+v", evs)
	}
	if r := evs[1].(domain.DisputeResolved); r.Outcome != domain.OutcomeSettled || r.Credit == nil || r.Credit.Amount != 400 {
		t.Fatalf("resolved event = %+v", r)
	}
}

func TestResolveDirectlyFromOpen(t *testing.T) {
	e := newEnv()
	d := open(t, e, "inv_1")
	d, err := e.svc.Resolve(ctxAs("usr_fin", "r"), app.ResolveInput{DisputeID: d.ID, Outcome: domain.OutcomeUpheld})
	if err != nil || d.State != domain.StateResolved {
		t.Fatalf("Resolve open = %+v, %v", d, err)
	}
}

func TestStateErrorsMapToConflict(t *testing.T) {
	e := newEnv()
	d := open(t, e, "inv_1")
	ctx := ctxAs("usr_fin", "r")
	if _, err := e.svc.StartReview(ctx, d.ID); err != nil {
		t.Fatal(err)
	}
	_, err := e.svc.StartReview(ctx, d.ID)
	wantErr(t, err, errx.KindConflict, "dispute.invalid_transition")
	if _, err := e.svc.Resolve(ctx, app.ResolveInput{DisputeID: d.ID, Outcome: domain.OutcomeRejected}); err != nil {
		t.Fatal(err)
	}
	before := len(e.mem.AuditEntries())
	_, err = e.svc.Resolve(ctx, app.ResolveInput{DisputeID: d.ID, Outcome: domain.OutcomeUpheld})
	wantErr(t, err, errx.KindConflict, "dispute.already_resolved")
	_, err = e.svc.AddNote(ctx, d.ID, "late")
	wantErr(t, err, errx.KindConflict, "dispute.already_resolved")
	_, err = e.svc.StartReview(ctx, d.ID)
	wantErr(t, err, errx.KindConflict, "dispute.already_resolved")
	if len(e.mem.AuditEntries()) != before {
		t.Fatal("refused changes wrote audit entries")
	}
}

func TestResolveInputErrorsAreInvalid(t *testing.T) {
	e := newEnv()
	d := open(t, e, "inv_1")
	ctx := ctxAs("usr_fin", "r")
	big, eur, zero := usd(1001), domain.Money{Amount: 5, Currency: "EUR"}, usd(0)
	cases := []app.ResolveInput{
		{DisputeID: d.ID, Outcome: "maybe"},
		{DisputeID: d.ID, Outcome: domain.OutcomeSettled},
		{DisputeID: d.ID, Outcome: domain.OutcomeSettled, Credit: &big},
		{DisputeID: d.ID, Outcome: domain.OutcomeSettled, Credit: &eur},
		{DisputeID: d.ID, Outcome: domain.OutcomeSettled, Credit: &zero},
		{DisputeID: d.ID, Outcome: domain.OutcomeUpheld, Credit: &big},
	}
	for i, in := range cases {
		_, err := e.svc.Resolve(ctx, in)
		if ae, ok := errx.As(err); !ok || ae.Kind != errx.KindInvalid || ae.Code != "dispute.invalid_input" {
			t.Errorf("case %d: err = %v", i, err)
		}
	}
	got, _ := e.svc.GetDispute(ctx, d.ID)
	if got.State != domain.StateOpen {
		t.Fatalf("state = %s after refused resolves", got.State)
	}
}

func TestNotFound(t *testing.T) {
	e := newEnv()
	ctx := ctxAs("usr_fin", "r")
	_, err := e.svc.GetDispute(ctx, "dsp_missing")
	wantErr(t, err, errx.KindNotFound, "dispute.not_found")
	_, err = e.svc.StartReview(ctx, "dsp_missing")
	wantErr(t, err, errx.KindNotFound, "dispute.not_found")
	_, err = e.svc.AddNote(ctx, "dsp_missing", "x")
	wantErr(t, err, errx.KindNotFound, "dispute.not_found")
	_, err = e.svc.Resolve(ctx, app.ResolveInput{DisputeID: "dsp_missing", Outcome: domain.OutcomeUpheld})
	wantErr(t, err, errx.KindNotFound, "dispute.not_found")
}

func TestTenantIsolation(t *testing.T) {
	e := newEnv()
	d := open(t, e, "inv_1")
	other := reqctx.WithTenantID(ctxAs("usr_fin", "r"), "ten_2")
	_, err := e.svc.GetDispute(other, d.ID)
	wantErr(t, err, errx.KindNotFound, "dispute.not_found")
	st, err := e.svc.StatusOf(other, "inv_1")
	if err != nil || st.State != "none" {
		t.Fatalf("status = %+v, %v", st, err)
	}
}

func TestStatusOf(t *testing.T) {
	e := newEnv()
	ctx := ctxAs("usr_fin", "r")
	st, err := e.svc.StatusOf(ctx, "inv_1")
	if err != nil || st != (app.Status{InvoiceID: "inv_1", State: "none"}) {
		t.Fatalf("none: %+v, %v", st, err)
	}
	d := open(t, e, "inv_1")
	check := func(want string) {
		t.Helper()
		st, err := e.svc.StatusOf(ctx, "inv_1")
		if err != nil || st.State != want || st.DisputeID != d.ID || st.InvoiceID != "inv_1" {
			t.Fatalf("status = %+v, %v; want %s", st, err, want)
		}
	}
	check("open")
	_, _ = e.svc.StartReview(ctx, d.ID)
	check("under_review")
	_, _ = e.svc.Resolve(ctx, app.ResolveInput{DisputeID: d.ID, Outcome: domain.OutcomeRejected})
	check("resolved")
}

func TestFailureInsideUnitOfWorkRollsBack(t *testing.T) {
	e := newEnv()
	e.mem.FailEventsWith = errors.New("outbox down")
	_, err := e.svc.OpenDispute(ctxAs("usr_fin", "r"), app.OpenInput{InvoiceID: "inv_1", Reason: "x", Amount: usd(5)})
	wantErr(t, err, errx.KindInternal, "dispute.internal")
	if strings.Contains(err.Error(), "outbox down") == false {
		t.Errorf("cause lost from the log text: %v", err)
	}
	if _, err := e.mem.ActiveByInvoice(context.Background(), "ten_1", "inv_1"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("dispute survived a failed unit of work: %v", err)
	}
	if len(e.mem.AuditEntries()) != 0 {
		t.Fatal("audit entry survived a failed unit of work")
	}

	e.mem.FailEventsWith = nil
	d := open(t, e, "inv_1")
	e.mem.FailAuditWith = errors.New("audit down")
	if _, err := e.svc.StartReview(ctxAs("usr_fin", "r"), d.ID); err == nil {
		t.Fatal("expected error")
	}
	got, _ := e.svc.GetDispute(ctxAs("usr_fin", "r"), d.ID)
	if got.State != domain.StateOpen {
		t.Fatalf("state = %s, review should have been rolled back", got.State)
	}
}

func TestVersionConflictMapsToConflict(t *testing.T) {
	e := newEnv()
	d := open(t, e, "inv_1")
	// save a stale copy directly
	a, _ := e.mem.Get(context.Background(), "ten_1", d.ID)
	b, _ := e.mem.Get(context.Background(), "ten_1", d.ID)
	if err := e.mem.Save(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if err := e.mem.Save(context.Background(), b); !errors.Is(err, ports.ErrVersionConflict) {
		t.Fatalf("stale save err = %v", err)
	}
}

func TestNopEventRecorder(t *testing.T) {
	var r ports.EventRecorder = app.NopEventRecorder{}
	if err := r.Record(context.Background(), domain.DisputeOpened{}); err != nil {
		t.Fatal(err)
	}
	e := newEnv()
	svc := app.New(app.Deps{Repo: e.mem, Audit: e.mem, Events: app.NopEventRecorder{}, UoW: e.mem, Clock: e.clk, IDs: e.mem})
	if _, err := svc.OpenDispute(ctxAs("usr_fin", "r"), app.OpenInput{InvoiceID: "inv_1", Reason: "x", Amount: usd(5)}); err != nil {
		t.Fatal(err)
	}
	if len(e.mem.Events()) != 0 {
		t.Fatal("NopEventRecorder must discard events")
	}
}

func TestULIDGenerator(t *testing.T) {
	var g ports.IDGenerator = app.ULIDGenerator{}
	d, n := g.NewDisputeID(), g.NewNoteID()
	if !strings.HasPrefix(d, "dsp_") || len(d) != 4+26 || !strings.HasPrefix(n, "nte_") || len(n) != 4+26 || d == g.NewDisputeID() {
		t.Fatalf("ids = %q %q", d, n)
	}
}

// seedDisputes opens one dispute per invoice, a minute apart, and returns them oldest first.
func seedDisputes(t *testing.T, e env, invoices ...string) []*domain.Dispute {
	t.Helper()
	var out []*domain.Dispute
	for _, inv := range invoices {
		out = append(out, open(t, e, inv))
		e.clk.Advance(time.Minute)
	}
	return out
}

func ids(p app.Page) []string {
	var out []string
	for _, d := range p.Items {
		out = append(out, d.ID)
	}
	return out
}

func TestListDisputesNewestFirstAndPaged(t *testing.T) {
	e := newEnv()
	ds := seedDisputes(t, e, "inv_1", "inv_2", "inv_3")
	ctx := ctxAs("usr_v", "r")

	p, err := e.svc.ListDisputes(ctx, app.ListInput{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(p), ","); got != ds[2].ID+","+ds[1].ID || !p.HasMore {
		t.Fatalf("page 1 = %s more=%v, want %s,%s more", got, p.HasMore, ds[2].ID, ds[1].ID)
	}
	last := p.Items[len(p.Items)-1]
	p, err = e.svc.ListDisputes(ctx, app.ListInput{Limit: 2, Keyset: ports.Keyset{BeforeCreatedAt: last.CreatedAt, BeforeID: last.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(p), ","); got != ds[0].ID || p.HasMore {
		t.Fatalf("page 2 = %s more=%v, want %s and no more", got, p.HasMore, ds[0].ID)
	}
}

func TestListDisputesSameInstantBreaksTieByID(t *testing.T) {
	e := newEnv() // the clock never moves: all three share created_at
	a, b, c := open(t, e, "inv_1"), open(t, e, "inv_2"), open(t, e, "inv_3")
	p, err := e.svc.ListDisputes(ctxAs("u", "r"), app.ListInput{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(ids(p), ","); got != c.ID+","+b.ID+","+a.ID {
		t.Fatalf("order = %s, want id descending %s,%s,%s", got, c.ID, b.ID, a.ID)
	}
}

func TestListDisputesStateFilter(t *testing.T) {
	e := newEnv()
	ds := seedDisputes(t, e, "inv_1", "inv_2", "inv_3")
	ctx := ctxAs("usr_fin", "r")
	if _, err := e.svc.StartReview(ctx, ds[1].ID); err != nil {
		t.Fatal(err)
	}
	for state, want := range map[string]string{"open": ds[2].ID + "," + ds[0].ID, "under_review": ds[1].ID, "resolved": ""} {
		p, err := e.svc.ListDisputes(ctx, app.ListInput{State: state})
		if err != nil {
			t.Fatalf("%s: %v", state, err)
		}
		if got := strings.Join(ids(p), ","); got != want {
			t.Errorf("state %s = %q, want %q", state, got, want)
		}
	}
	p, err := e.svc.ListDisputes(ctx, app.ListInput{})
	if err != nil || len(p.Items) != 3 {
		t.Fatalf("no filter = %d items, %v", len(p.Items), err)
	}
}

func TestListDisputesRejectsUnknownState(t *testing.T) {
	e := newEnv()
	_, err := e.svc.ListDisputes(ctxAs("u", "r"), app.ListInput{State: "closed"})
	wantErr(t, err, errx.KindInvalid, app.CodeInvalidInput)
	if ae, _ := errx.As(err); ae.Status() != 400 {
		t.Fatalf("status = %d, want 400", ae.Status())
	}
}

func TestListDisputesIsTenantScoped(t *testing.T) {
	e := newEnv()
	seedDisputes(t, e, "inv_1")
	other := reqctx.WithTenantID(context.Background(), "ten_2")
	p, err := e.svc.ListDisputes(other, app.ListInput{})
	if err != nil || len(p.Items) != 0 {
		t.Fatalf("other tenant sees %d disputes, %v", len(p.Items), err)
	}
	_, err = e.svc.ListDisputes(context.Background(), app.ListInput{})
	wantErr(t, err, errx.KindInvalid, app.CodeInvalidInput)
}
