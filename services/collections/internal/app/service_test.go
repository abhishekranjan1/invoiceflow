package app_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app/fakes"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

// recMetrics counts Inc calls by name and reason label.
type recMetrics struct{ counts map[string]int }

func (m *recMetrics) Inc(name string, labels map[string]string) {
	if m.counts == nil {
		m.counts = map[string]int{}
	}
	k := name
	if r, ok := labels["reason"]; ok {
		k += "{" + r + "}"
	}
	m.counts[k]++
}

// fixedPolicy returns one decision (or error) for every reminder and counts calls.
type fixedPolicy struct {
	d     domain.Decision
	err   error
	calls int
}

func (p *fixedPolicy) Evaluate(context.Context, domain.Reminder) (domain.Decision, error) {
	p.calls++
	return p.d, p.err
}

type env struct {
	ctx context.Context
	svc *app.Service
	mem *fakes.Memory
	inv *fakes.Invoices
	clk *clock.Fake
	met *recMetrics
	pol *fixedPolicy
}

var day0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) // due date of the sample invoice

func invoice(id string, status policy.InvoiceStatus, amount int64) policy.InvoiceInfo {
	return policy.InvoiceInfo{
		ID: id, Number: "INV-" + id, CustomerID: "cus_1", CustomerName: "Acme Ltd",
		CustomerEmail: "ap@acme.test", Status: status,
		Balance: policy.Money{Amount: amount, Currency: "USD"}, DueDate: day0,
	}
}

func newEnv(t *testing.T, pol policy.ReminderPolicy, now time.Time) *env {
	t.Helper()
	e := &env{
		ctx: reqctx.WithTenantID(context.Background(), "ten_1"),
		mem: fakes.NewMemory(), inv: fakes.NewInvoices(), clk: clock.NewFake(now), met: &recMetrics{},
	}
	if fp, ok := pol.(*fixedPolicy); ok {
		e.pol = fp
	}
	svc, err := app.New(app.Deps{
		Plans: e.mem, UoW: e.mem, Invoices: e.inv, Policy: pol, Clock: e.clk, Metrics: e.met,
	}, app.Options{DeferRetryAfter: 10 * time.Minute, LeaseFor: 5 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	e.svc = svc
	return e
}

func (e *env) plan(t *testing.T) {
	t.Helper()
	if _, err := e.svc.PlanOverdue(e.ctx); err != nil {
		t.Fatal(err)
	}
}

func (e *env) reminder(t *testing.T, step int) domain.Reminder {
	t.Helper()
	rs, err := e.mem.ListForInvoice(e.ctx, "i1")
	if err != nil || len(rs) < step {
		t.Fatalf("reminders: %v (%d)", err, len(rs))
	}
	return rs[step-1]
}

func TestNewRejectsMissingDependencies(t *testing.T) {
	if _, err := app.New(app.Deps{}, app.Options{}); err == nil {
		t.Fatal("New accepted empty dependencies")
	}
}

func TestPlanOverdueCreatesLadderReminders(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 3))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	res, err := e.svc.PlanOverdue(e.ctx)
	if err != nil || res.Planned != 1 || res.Skipped != 0 {
		t.Fatalf("PlanOverdue = %+v, %v", res, err)
	}
	rs, _ := e.mem.ListForInvoice(e.ctx, "i1")
	if len(rs) != 3 {
		t.Fatalf("got %d reminders, want 3", len(rs))
	}
	for i, days := range []int{1, 7, 14} {
		want := day0.AddDate(0, 0, days)
		if rs[i].Step != i+1 || !rs[i].DueAt.Equal(want) || rs[i].State != domain.ReminderScheduled {
			t.Errorf("reminder %d = %+v, want step %d due %s scheduled", i, rs[i], i+1, want)
		}
		if rs[i].TenantID != "ten_1" {
			t.Errorf("reminder %d tenant = %q", i, rs[i].TenantID)
		}
	}
	plans, _ := e.mem.ListPlans(e.ctx, domain.PlanActive)
	if len(plans) != 1 || plans[0].InvoiceID != "i1" || plans[0].NextStep != 1 {
		t.Fatalf("plans = %+v", plans)
	}
}

func TestPlanOverdueTwiceCreatesNothingNew(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 3))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	res, err := e.svc.PlanOverdue(e.ctx)
	if err != nil || res.Planned != 0 || res.Skipped != 1 {
		t.Fatalf("second PlanOverdue = %+v, %v; want planned 0 skipped 1", res, err)
	}
	if rs, _ := e.mem.ListForInvoice(e.ctx, "i1"); len(rs) != 3 {
		t.Fatalf("got %d reminders after a second plan, want 3", len(rs))
	}
}

func TestPlanOverdueSkipsInvoicesNotOwed(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 3))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 0)) // stale row: open but nothing owed
	res, err := e.svc.PlanOverdue(e.ctx)
	if err != nil || res.Planned != 0 || res.Skipped != 1 {
		t.Fatalf("PlanOverdue = %+v, %v", res, err)
	}
	if plans, _ := e.mem.ListPlans(e.ctx, ""); len(plans) != 0 {
		t.Fatalf("plans = %+v, want none", plans)
	}
}

func TestPlanOverdueErrors(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0)
	e.inv.ListErr = errors.New("invoice service down")
	if _, err := e.svc.PlanOverdue(e.ctx); !errors.Is(err, e.inv.ListErr) {
		t.Fatalf("err = %v, want the lookup error", err)
	}
	e.inv.ListErr = nil
	if _, err := e.svc.PlanOverdue(context.Background()); errx.KindOf(err) != errx.KindInvalid {
		t.Fatalf("no tenant: err = %v, want an Invalid error", err)
	}
}

func TestRunDueAllowRecordsOneCommandAndMarksSending(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	counts, err := e.svc.RunDue(e.ctx) // only step 1 (day 1) is due
	if err != nil || counts.Leased != 1 || counts.Allowed != 1 || counts.Suppressed != 0 || counts.Deferred != 0 {
		t.Fatalf("RunDue = %+v, %v", counts, err)
	}
	r := e.reminder(t, 1)
	if r.State != domain.ReminderSending || !r.LeaseUntil.IsZero() {
		t.Fatalf("reminder = %+v, want sending and unleased", r)
	}
	sent := e.mem.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent %d commands, want 1", len(sent))
	}
	c := sent[0]
	if c.CommandID != r.ID+"_a0" || c.InvoiceID != "i1" || c.InvoiceNumber != "INV-i1" ||
		c.CustomerID != "cus_1" || c.CustomerName != "Acme Ltd" || c.CustomerEmail != "ap@acme.test" ||
		c.Step != 1 || c.AmountDue != 500 || c.Currency != "USD" || !c.DueDate.Equal(day0) || c.DaysOverdue != 2 {
		t.Fatalf("command = %+v", c)
	}
	plans, _ := e.mem.ListPlans(e.ctx, "")
	if plans[0].NextStep != 2 {
		t.Fatalf("plan next step = %d, want 2 after step 1 was sent", plans[0].NextStep)
	}
	// A second run finds nothing: the sending reminder is not due again.
	if c2, _ := e.svc.RunDue(e.ctx); c2.Leased != 0 || len(e.mem.Sent()) != 1 {
		t.Fatalf("second run = %+v, sent %d", c2, len(e.mem.Sent()))
	}
}

func TestRunDueSkipsReminderNotYetDue(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.Add(12*time.Hour))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	if counts, err := e.svc.RunDue(e.ctx); err != nil || counts.Leased != 0 || e.pol.calls != 0 {
		t.Fatalf("RunDue = %+v, %v, policy calls %d", counts, err, e.pol.calls)
	}
}

func TestRunDueCommandIDIsStableAcrossRetries(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	if _, err := e.svc.RunDue(e.ctx); err != nil {
		t.Fatal(err)
	}
	first := e.mem.Sent()[0].CommandID
	// The result never arrived and the reminder went back to the schedule: the retry reuses the id.
	r := e.reminder(t, 1)
	if err := r.Requeue(e.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if err := e.mem.Save(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RunDue(e.ctx); err != nil {
		t.Fatal(err)
	}
	sent := e.mem.Sent()
	if len(sent) != 2 || sent[1].CommandID != first {
		t.Fatalf("commands = %+v, want the same id twice (%s)", sent, first)
	}
}

func TestRunDueSuppressParksWithReasonAndCountsIt(t *testing.T) {
	resume := day0.AddDate(0, 0, 3).Add(9 * time.Hour)
	e := newEnv(t, &fixedPolicy{d: domain.Suppress{Reason: domain.ReasonOutsideBusinessHours, ResumeAt: resume}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	counts, err := e.svc.RunDue(e.ctx)
	if err != nil || counts.Suppressed != 1 || counts.Allowed != 0 {
		t.Fatalf("RunDue = %+v, %v", counts, err)
	}
	r := e.reminder(t, 1)
	if r.State != domain.ReminderSuppressed || r.SuppressionReason != domain.ReasonOutsideBusinessHours ||
		!r.ResumeAt.Equal(resume) || !r.LeaseUntil.IsZero() {
		t.Fatalf("reminder = %+v", r)
	}
	if got := e.met.counts["invoiceflow_reminders_suppressed_total{outside_business_hours}"]; got != 1 {
		t.Fatalf("suppressed metric = %d (%v)", got, e.met.counts)
	}
	if len(e.mem.Sent()) != 0 {
		t.Fatal("a suppressed reminder was sent")
	}
	// Before ResumeAt nothing happens; at ResumeAt it is tried again, and allowed this time.
	e.clk.Set(resume.Add(-time.Minute))
	if c, _ := e.svc.RunDue(e.ctx); c.Leased != 0 {
		t.Fatalf("run before ResumeAt leased %d", c.Leased)
	}
	e.pol.d = domain.Allow{}
	e.clk.Set(resume)
	c, err := e.svc.RunDue(e.ctx)
	if err != nil || c.Allowed != 1 {
		t.Fatalf("run at ResumeAt = %+v, %v", c, err)
	}
	if r := e.reminder(t, 1); r.State != domain.ReminderSending || r.SuppressionReason != "" || !r.ResumeAt.IsZero() {
		t.Fatalf("resumed reminder = %+v", r)
	}
}

func TestRunDueSuppressWithoutResumeWaits(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Suppress{Reason: "custom_reason"}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	if _, err := e.svc.RunDue(e.ctx); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(30 * 24 * time.Hour)
	e.pol.d = domain.Allow{}
	_, _ = e.svc.RunDue(e.ctx) // later steps are due now; step 1 has no ResumeAt and is not leased
	if e.reminder(t, 1).State != domain.ReminderSuppressed {
		t.Fatalf("a suppress with no ResumeAt must stay parked, got %+v", e.reminder(t, 1))
	}
}

func TestRunDueSettledInvoiceCancelsPlan(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Suppress{Reason: domain.ReasonInvoiceSettled}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	if _, err := e.svc.RunDue(e.ctx); err != nil {
		t.Fatal(err)
	}
	plans, _ := e.mem.ListPlans(e.ctx, "")
	if plans[0].Status != domain.PlanCancelled {
		t.Fatalf("plan = %+v, want cancelled", plans[0])
	}
	if got := e.met.counts["invoiceflow_reminders_suppressed_total{invoice_settled}"]; got != 1 {
		t.Fatalf("metric = %v", e.met.counts)
	}
}

func TestRunDueDeferReleasesLeaseAndRetriesLater(t *testing.T) {
	now := day0.AddDate(0, 0, 2)
	e := newEnv(t, &fixedPolicy{d: domain.Defer{Reason: domain.ReasonPolicyError}}, now)
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	counts, err := e.svc.RunDue(e.ctx)
	if err != nil || counts.Deferred != 1 {
		t.Fatalf("RunDue = %+v, %v", counts, err)
	}
	r := e.reminder(t, 1)
	if r.State != domain.ReminderScheduled || r.Attempts != 1 || !r.LeaseUntil.IsZero() || !r.DueAt.Equal(now.Add(10*time.Minute)) {
		t.Fatalf("reminder = %+v", r)
	}
	if len(e.mem.Sent()) != 0 || len(e.met.counts) != 0 {
		t.Fatalf("a defer must not send or count suppression: %d sent, %v", len(e.mem.Sent()), e.met.counts)
	}
	e.clk.Advance(10 * time.Minute)
	e.pol.d = domain.Allow{}
	if c, _ := e.svc.RunDue(e.ctx); c.Allowed != 1 {
		t.Fatalf("retry = %+v", c)
	}
	if got := e.mem.Sent()[0].CommandID; got != e.reminder(t, 1).ID+"_a1" {
		t.Fatalf("command id after one defer = %s", got)
	}
}

func TestRunDuePolicyErrorNeverSends(t *testing.T) {
	boom := &fixedPolicy{err: errors.New("lookup failed")}
	// Through the real chain a policy error is a Defer.
	chain := policy.NewChain(boom)
	e := newEnv(t, chain, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	counts, err := e.svc.RunDue(e.ctx)
	if err != nil || counts.Deferred != 1 || counts.Allowed != 0 || len(e.mem.Sent()) != 0 {
		t.Fatalf("RunDue = %+v, %v, sent %d", counts, err, len(e.mem.Sent()))
	}
	// A bare policy that returns an error (no chain) must not send either.
	e2 := newEnv(t, boom, day0.AddDate(0, 0, 2))
	e2.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e2.plan(t)
	counts, _ = e2.svc.RunDue(e2.ctx)
	if counts.Deferred != 1 || len(e2.mem.Sent()) != 0 {
		t.Fatalf("bare erroring policy: %+v, sent %d", counts, len(e2.mem.Sent()))
	}
}

func TestRunDueInvoiceLookupFailureAtSendDefers(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	e.inv.GetErr = errors.New("down")
	counts, err := e.svc.RunDue(e.ctx)
	if err != nil || counts.Deferred != 1 || len(e.mem.Sent()) != 0 {
		t.Fatalf("RunDue = %+v, %v, sent %d", counts, err, len(e.mem.Sent()))
	}
}

func TestRunDueSaveFailureRollsBackTheCommand(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	e.mem.FailSave = errors.New("disk full")
	counts, err := e.svc.RunDue(e.ctx)
	if err == nil || !errors.Is(err, e.mem.FailSave) || counts.Allowed != 0 {
		t.Fatalf("RunDue = %+v, %v; want the save error and no allowed", counts, err)
	}
	if len(e.mem.Sent()) != 0 {
		t.Fatal("a command survived a failed unit of work")
	}
	if r := e.reminder(t, 1); r.State != domain.ReminderScheduled {
		t.Fatalf("state = %s, want scheduled", r.State)
	}
}

func TestRunDueTwoRunnersNeverShareAReminder(t *testing.T) {
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	a, err := e.mem.LeaseDue(e.ctx, e.clk.Now(), 10, time.Minute)
	if err != nil || len(a) != 1 {
		t.Fatalf("first lease = %v, %v", a, err)
	}
	if counts, _ := e.svc.RunDue(e.ctx); counts.Leased != 0 {
		t.Fatalf("second runner leased %d while the first holds the lease", counts.Leased)
	}
}

func TestHandleResult(t *testing.T) {
	setup := func(t *testing.T) *env {
		e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 2))
		e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
		e.plan(t)
		if _, err := e.svc.RunDue(e.ctx); err != nil {
			t.Fatal(err)
		}
		return e
	}
	t.Run("delivered", func(t *testing.T) {
		e := setup(t)
		id := e.reminder(t, 1).ID
		if err := e.svc.HandleResult(e.ctx, app.ReminderResult{ReminderID: id, Delivered: true}); err != nil {
			t.Fatal(err)
		}
		if e.reminder(t, 1).State != domain.ReminderSent || e.met.counts["invoiceflow_reminders_sent_total"] != 1 {
			t.Fatalf("state %s, metrics %v", e.reminder(t, 1).State, e.met.counts)
		}
		// The same result delivered again changes nothing and is not counted twice.
		if err := e.svc.HandleResult(e.ctx, app.ReminderResult{ReminderID: id, Delivered: true}); err != nil {
			t.Fatalf("replay: %v", err)
		}
		if e.met.counts["invoiceflow_reminders_sent_total"] != 1 {
			t.Fatalf("replay was counted: %v", e.met.counts)
		}
	})
	t.Run("failed", func(t *testing.T) {
		e := setup(t)
		if err := e.svc.HandleResult(e.ctx, app.ReminderResult{ReminderID: e.reminder(t, 1).ID}); err != nil {
			t.Fatal(err)
		}
		if e.reminder(t, 1).State != domain.ReminderFailed || e.met.counts["invoiceflow_reminders_sent_total"] != 0 {
			t.Fatalf("state %s, metrics %v", e.reminder(t, 1).State, e.met.counts)
		}
	})
	t.Run("conflicting result after a final one", func(t *testing.T) {
		e := setup(t)
		id := e.reminder(t, 1).ID
		_ = e.svc.HandleResult(e.ctx, app.ReminderResult{ReminderID: id, Delivered: true})
		if err := e.svc.HandleResult(e.ctx, app.ReminderResult{ReminderID: id}); errx.KindOf(err) != errx.KindConflict {
			t.Fatalf("err = %v, want Conflict", err)
		}
	})
	t.Run("not sending yet", func(t *testing.T) {
		e := setup(t)
		if err := e.svc.HandleResult(e.ctx, app.ReminderResult{ReminderID: e.reminder(t, 2).ID, Delivered: true}); errx.KindOf(err) != errx.KindConflict {
			t.Fatalf("err = %v, want Conflict", err)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		e := setup(t)
		if err := e.svc.HandleResult(e.ctx, app.ReminderResult{ReminderID: "nope", Delivered: true}); errx.KindOf(err) != errx.KindNotFound {
			t.Fatalf("err = %v, want NotFound", err)
		}
	})
}

func TestNoopMetricsAreTheDefault(t *testing.T) {
	mem := fakes.NewMemory()
	svc, err := app.New(app.Deps{Plans: mem, UoW: mem, Invoices: fakes.NewInvoices(), Policy: &fixedPolicy{d: domain.Allow{}}, Clock: clock.NewFake(day0)}, app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunDue(reqctx.WithTenantID(context.Background(), "t")); err != nil {
		t.Fatal(err)
	}
}

func TestRunDueSeveralDueStepsSendOnlyTheHighest(t *testing.T) {
	cases := []struct {
		name     string
		daysLate int
		wantStep int
		wantSup  int
	}{
		{"one due step", 2, 1, 0},
		{"two due steps", 10, 2, 1},
		{"three due steps", 20, 3, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, c.daysLate))
			e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
			e.plan(t)
			counts, err := e.svc.RunDue(e.ctx)
			if err != nil || counts.Allowed != 1 || counts.Superseded != c.wantSup || counts.Leased != c.wantSup+1 {
				t.Fatalf("RunDue = %+v, %v", counts, err)
			}
			sent := e.mem.Sent()
			if len(sent) != 1 || sent[0].Step != c.wantStep {
				t.Fatalf("sent = %+v, want one command for step %d", sent, c.wantStep)
			}
			if e.pol.calls != 1 {
				t.Fatalf("policy ran %d times, want 1 (superseded steps are not judged)", e.pol.calls)
			}
			for step := 1; step < c.wantStep; step++ {
				r := e.reminder(t, step)
				if r.State != domain.ReminderSuppressed || r.SuppressionReason != domain.ReasonSuperseded || !r.ResumeAt.IsZero() {
					t.Errorf("step %d = %+v, want suppressed superseded", step, r)
				}
			}
			if r := e.reminder(t, c.wantStep); r.State != domain.ReminderSending {
				t.Errorf("step %d = %s, want sending", c.wantStep, r.State)
			}
			plans, _ := e.mem.ListPlans(e.ctx, "")
			if plans[0].NextStep != c.wantStep+1 {
				t.Errorf("plan NextStep = %d, want %d", plans[0].NextStep, c.wantStep+1)
			}
			if len(e.met.counts) != 0 {
				t.Errorf("superseding must not count: %v", e.met.counts)
			}
			// Nothing is left to run.
			if c2, _ := e.svc.RunDue(e.ctx); c2.Leased != 0 {
				t.Errorf("second run leased %d", c2.Leased)
			}
		})
	}
}

func TestRunDueResumedStepIsSupersededByALaterDueStep(t *testing.T) {
	resume := day0.AddDate(0, 0, 8)
	e := newEnv(t, &fixedPolicy{d: domain.Suppress{Reason: domain.ReasonOutsideBusinessHours, ResumeAt: resume}}, day0.AddDate(0, 0, 2))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.plan(t)
	if _, err := e.svc.RunDue(e.ctx); err != nil { // step 1 parked until day 8
		t.Fatal(err)
	}
	e.pol.d = domain.Allow{}
	e.clk.Set(resume) // step 1 resumes and step 2 (day 7) is due as well
	counts, err := e.svc.RunDue(e.ctx)
	if err != nil || counts.Allowed != 1 || counts.Superseded != 1 {
		t.Fatalf("RunDue = %+v, %v", counts, err)
	}
	if s := e.mem.Sent(); len(s) != 1 || s[0].Step != 2 {
		t.Fatalf("sent = %+v, want one command for step 2", s)
	}
	if r := e.reminder(t, 1); r.State != domain.ReminderSuppressed || r.SuppressionReason != domain.ReasonSuperseded || !r.ResumeAt.IsZero() {
		t.Fatalf("step 1 = %+v", r)
	}
}

func twoPlannedInvoices(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, &fixedPolicy{d: domain.Allow{}}, day0.AddDate(0, 0, 3))
	e.inv.Put(invoice("i1", policy.InvoiceOpen, 500))
	e.inv.Put(invoice("i2", policy.InvoiceOpen, 700))
	e.plan(t)
	return e
}

func reminderKeys(p app.ReminderPage) []string {
	var out []string
	for _, r := range p.Items {
		out = append(out, r.InvoiceID+"#"+strconv.Itoa(r.Step))
	}
	return out
}

func TestListRemindersLatestDueFirstThenIDDescending(t *testing.T) {
	e := twoPlannedInvoices(t)
	p, err := e.svc.ListReminders(e.ctx, app.ListRemindersInput{})
	if err != nil || p.HasMore {
		t.Fatalf("ListReminders = %+v, %v", p, err)
	}
	want := "i2#3,i1#3,i2#2,i1#2,i2#1,i1#1" // same due_at in both invoices: the larger id first
	if got := strings.Join(reminderKeys(p), ","); got != want {
		t.Fatalf("order = %s, want %s", got, want)
	}
}

func TestListRemindersPagesWithAKeyset(t *testing.T) {
	e := twoPlannedInvoices(t)
	var seen []string
	var ks ports.Keyset
	for pages := 0; pages < 10; pages++ {
		p, err := e.svc.ListReminders(e.ctx, app.ListRemindersInput{Limit: 4, Keyset: ks})
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, reminderKeys(p)...)
		if !p.HasMore {
			if got := strings.Join(seen, ","); got != "i2#3,i1#3,i2#2,i1#2,i2#1,i1#1" {
				t.Fatalf("all pages = %s", got)
			}
			if pages != 1 {
				t.Fatalf("took %d pages, want 2", pages+1)
			}
			return
		}
		last := p.Items[len(p.Items)-1]
		ks = ports.Keyset{BeforeDueAt: last.DueAt, BeforeID: last.ID}
		if len(p.Items) != 4 {
			t.Fatalf("page size = %d, want 4", len(p.Items))
		}
	}
	t.Fatal("paging never ended")
}

func TestListRemindersStateFilter(t *testing.T) {
	e := twoPlannedInvoices(t)
	r := e.reminder(t, 1)
	if err := r.MarkSending(); err != nil {
		t.Fatal(err)
	}
	if err := e.mem.Save(e.ctx, r); err != nil {
		t.Fatal(err)
	}
	p, err := e.svc.ListReminders(e.ctx, app.ListRemindersInput{State: domain.ReminderSending})
	if err != nil || strings.Join(reminderKeys(p), ",") != "i1#1" {
		t.Fatalf("sending = %v, %v", reminderKeys(p), err)
	}
	p, err = e.svc.ListReminders(e.ctx, app.ListRemindersInput{State: domain.ReminderScheduled})
	if err != nil || len(p.Items) != 5 {
		t.Fatalf("scheduled = %v, %v", reminderKeys(p), err)
	}
	if p, _ = e.svc.ListReminders(e.ctx, app.ListRemindersInput{State: domain.ReminderFailed}); len(p.Items) != 0 {
		t.Fatalf("failed = %v", reminderKeys(p))
	}
}

func TestListRemindersNeedsATenantAndClampsTheLimit(t *testing.T) {
	e := twoPlannedInvoices(t)
	if _, err := e.svc.ListReminders(context.Background(), app.ListRemindersInput{}); err == nil {
		t.Fatal("ListReminders without a tenant succeeded")
	}
	p, err := e.svc.ListReminders(e.ctx, app.ListRemindersInput{Limit: 100000})
	if err != nil || len(p.Items) != 6 || p.HasMore {
		t.Fatalf("huge limit = %d items more=%v, %v", len(p.Items), p.HasMore, err)
	}
}
