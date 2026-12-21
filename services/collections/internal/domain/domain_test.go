package domain

import (
	"errors"
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func TestDefaultLadder(t *testing.T) {
	l := DefaultLadder()
	if got := l.Days(); len(got) != 3 || got[0] != 1 || got[1] != 7 || got[2] != 14 {
		t.Fatalf("default days = %v, want [1 7 14]", got)
	}
	if l.Steps() != 3 {
		t.Fatalf("steps = %d", l.Steps())
	}
}

func TestLadderDueAt(t *testing.T) {
	l := DefaultLadder()
	cases := []struct {
		step int
		want time.Time
	}{
		{1, t0.AddDate(0, 0, 1)},
		{2, t0.AddDate(0, 0, 7)},
		{3, t0.AddDate(0, 0, 14)},
	}
	for _, c := range cases {
		got, err := l.DueAt(t0, c.step)
		if err != nil {
			t.Fatalf("step %d: %v", c.step, err)
		}
		if !got.Equal(c.want) {
			t.Errorf("step %d: %v, want %v", c.step, got, c.want)
		}
	}
}

func TestLadderDueAtRejectsOutOfRangeSteps(t *testing.T) {
	l := DefaultLadder()
	for _, step := range []int{0, -1, 4} {
		if _, err := l.DueAt(t0, step); !errors.Is(err, ErrUnknownStep) {
			t.Errorf("step %d: err = %v, want ErrUnknownStep", step, err)
		}
	}
}

func TestNewLadderValidates(t *testing.T) {
	bad := [][]int{nil, {}, {0, 7}, {-1}, {7, 7}, {7, 1}}
	for _, days := range bad {
		if _, err := NewLadder(days); err == nil {
			t.Errorf("NewLadder(%v) should fail", days)
		}
	}
	l, err := NewLadder([]int{2, 5})
	if err != nil || l.Steps() != 2 {
		t.Fatalf("NewLadder([2 5]) = %v, %v", l, err)
	}
}

func TestLadderDoesNotAliasItsInput(t *testing.T) {
	in := []int{1, 7}
	l, _ := NewLadder(in)
	in[0] = 99
	out := l.Days()
	out[1] = 99
	if got, _ := l.DueAt(t0, 1); !got.Equal(t0.AddDate(0, 0, 1)) {
		t.Error("ladder changed through the input slice")
	}
	if got, _ := l.DueAt(t0, 2); !got.Equal(t0.AddDate(0, 0, 7)) {
		t.Error("ladder changed through the Days() slice")
	}
}

func TestNewPlanSchedulesOneReminderPerStep(t *testing.T) {
	p, rs, err := NewPlan("pln_1", "t1", "inv_1", t0, DefaultLadder())
	if err != nil {
		t.Fatal(err)
	}
	if p.InvoiceID != "inv_1" || p.TenantID != "t1" || p.Status != PlanActive {
		t.Fatalf("plan = %+v", p)
	}
	if p.NextStep != 1 || !p.NextSendAt.Equal(t0.AddDate(0, 0, 1)) {
		t.Fatalf("next = step %d at %v", p.NextStep, p.NextSendAt)
	}
	if len(rs) != 3 {
		t.Fatalf("reminders = %d, want 3", len(rs))
	}
	for i, r := range rs {
		if r.Step != i+1 || r.State != ReminderScheduled || r.PlanID != "pln_1" || r.InvoiceID != "inv_1" {
			t.Errorf("reminder %d = %+v", i, r)
		}
		if r.ID != ReminderID("pln_1", i+1) {
			t.Errorf("reminder %d id = %q", i, r.ID)
		}
	}
	if !rs[2].DueAt.Equal(t0.AddDate(0, 0, 14)) {
		t.Errorf("step 3 due %v", rs[2].DueAt)
	}
}

func TestNewPlanRequiresIDs(t *testing.T) {
	if _, _, err := NewPlan("", "t1", "inv_1", t0, DefaultLadder()); err == nil {
		t.Error("empty plan id accepted")
	}
	if _, _, err := NewPlan("pln_1", "t1", "", t0, DefaultLadder()); err == nil {
		t.Error("empty invoice id accepted")
	}
	if _, _, err := NewPlan("pln_1", "t1", "inv_1", t0, Ladder{}); err == nil {
		t.Error("empty ladder accepted")
	}
}

func TestPlanAdvanceAndComplete(t *testing.T) {
	l := DefaultLadder()
	p, _, _ := NewPlan("pln_1", "t1", "inv_1", t0, l)
	for want := 2; want <= 3; want++ {
		if err := p.Advance(l); err != nil {
			t.Fatal(err)
		}
		if p.NextStep != want || p.Status != PlanActive {
			t.Fatalf("after advance: step %d status %s", p.NextStep, p.Status)
		}
	}
	if !p.NextSendAt.Equal(t0.AddDate(0, 0, 14)) {
		t.Errorf("next send %v", p.NextSendAt)
	}
	if err := p.Advance(l); err != nil {
		t.Fatal(err)
	}
	if p.Status != PlanCompleted {
		t.Fatalf("status = %s, want completed (flag for a person)", p.Status)
	}
	if err := p.Advance(l); !errors.Is(err, ErrPlanClosed) {
		t.Errorf("advance on closed plan: %v", err)
	}
}

func TestPlanCancel(t *testing.T) {
	p, _, _ := NewPlan("pln_1", "t1", "inv_1", t0, DefaultLadder())
	if err := p.Cancel(); err != nil || p.Status != PlanCancelled {
		t.Fatalf("cancel: %v, %s", err, p.Status)
	}
	if err := p.Cancel(); !errors.Is(err, ErrPlanClosed) {
		t.Errorf("second cancel: %v", err)
	}
}

func newReminder() Reminder {
	_, rs, _ := NewPlan("pln_1", "t1", "inv_1", t0, DefaultLadder())
	return rs[0]
}

func TestReminderAllowedMoves(t *testing.T) {
	due := t0.AddDate(0, 0, 1)
	resume := due.Add(18 * time.Hour)

	r := newReminder()
	steps := []struct {
		name string
		do   func() error
		want ReminderState
	}{
		{"lease", func() error { return r.Lease(due.Add(time.Minute)) }, ReminderScheduled},
		{"suppress", func() error { return r.Suppress(ReasonOutsideBusinessHours, resume) }, ReminderSuppressed},
		{"resume", func() error { return r.Resume(resume) }, ReminderScheduled},
		{"sending", func() error { return r.MarkSending() }, ReminderSending},
		{"sent", func() error { return r.MarkSent() }, ReminderSent},
	}
	for _, s := range steps {
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if r.State != s.want {
			t.Fatalf("%s: state %s, want %s", s.name, r.State, s.want)
		}
	}
}

func TestReminderSuppressRecordsReasonAndResume(t *testing.T) {
	r := newReminder()
	resume := t0.AddDate(0, 0, 2)
	if err := r.Suppress(ReasonInvoiceSettled, resume); err != nil {
		t.Fatal(err)
	}
	if r.SuppressionReason != ReasonInvoiceSettled || !r.ResumeAt.Equal(resume) {
		t.Fatalf("reminder = %+v", r)
	}
	if err := r.Resume(resume); err != nil {
		t.Fatal(err)
	}
	if r.SuppressionReason != "" || !r.ResumeAt.IsZero() || !r.DueAt.Equal(resume) {
		t.Fatalf("after resume: %+v", r)
	}
	fresh := newReminder()
	if err := fresh.Suppress("", resume); err == nil {
		t.Error("suppress without a reason accepted")
	}
}

func TestReminderFailedAndRetry(t *testing.T) {
	r := newReminder()
	_ = r.MarkSending()
	if err := r.MarkFailed(); err != nil || r.State != ReminderFailed {
		t.Fatalf("fail: %v %s", err, r.State)
	}
	// a send that never got a result goes back to scheduled
	r2 := newReminder()
	_ = r2.MarkSending()
	if err := r2.Requeue(t0.AddDate(0, 0, 2)); err != nil || r2.State != ReminderScheduled {
		t.Fatalf("requeue: %v %s", err, r2.State)
	}
}

func TestReminderIllegalMoves(t *testing.T) {
	later := t0.AddDate(0, 0, 3)
	type move struct {
		name string
		do   func(*Reminder) error
	}
	moves := []move{
		{"sending", func(r *Reminder) error { return r.MarkSending() }},
		{"sent", func(r *Reminder) error { return r.MarkSent() }},
		{"failed", func(r *Reminder) error { return r.MarkFailed() }},
		{"suppress", func(r *Reminder) error { return r.Suppress(ReasonPolicyError, later) }},
		{"resume", func(r *Reminder) error { return r.Resume(later) }},
		{"requeue", func(r *Reminder) error { return r.Requeue(later) }},
		{"lease", func(r *Reminder) error { return r.Lease(later) }},
	}
	// For each state, the moves that must be refused.
	refused := map[ReminderState][]string{
		ReminderScheduled:  {"sent", "failed", "resume", "requeue"},
		ReminderSending:    {"sending", "suppress", "resume", "lease"},
		ReminderSent:       {"sending", "sent", "failed", "suppress", "resume", "requeue", "lease"},
		ReminderFailed:     {"sending", "sent", "failed", "suppress", "resume", "requeue", "lease"},
		ReminderSuppressed: {"sending", "sent", "failed", "suppress", "requeue", "lease"},
	}
	for state, names := range refused {
		for _, name := range names {
			var m move
			for _, c := range moves {
				if c.name == name {
					m = c
				}
			}
			r := newReminder()
			r.State = state
			if err := m.do(&r); !errors.Is(err, ErrInvalidTransition) {
				t.Errorf("%s from %s: err = %v, want ErrInvalidTransition", name, state, err)
			}
			if r.State != state {
				t.Errorf("%s from %s changed the state to %s", name, state, r.State)
			}
		}
	}
}

func TestLeaseAndDefer(t *testing.T) {
	r := newReminder()
	until := r.DueAt.Add(5 * time.Minute)
	if err := r.Lease(until); err != nil {
		t.Fatal(err)
	}
	if !r.LeaseUntil.Equal(until) {
		t.Fatalf("lease until %v", r.LeaseUntil)
	}
	retry := until.Add(time.Hour)
	if err := r.Defer(retry); err != nil {
		t.Fatal(err)
	}
	if !r.LeaseUntil.IsZero() || !r.DueAt.Equal(retry) || r.Attempts != 1 || r.State != ReminderScheduled {
		t.Fatalf("after defer: %+v", r)
	}
}

func TestStateTerminal(t *testing.T) {
	for s, want := range map[ReminderState]bool{
		ReminderScheduled: false, ReminderSending: false, ReminderSuppressed: false,
		ReminderSent: true, ReminderFailed: true,
	} {
		if s.Terminal() != want {
			t.Errorf("%s terminal = %v", s, s.Terminal())
		}
	}
}

func TestDecisions(t *testing.T) {
	var ds = []Decision{Allow{}, Suppress{Reason: ReasonInvoiceSettled}, Defer{Reason: ReasonPolicyError}}
	kinds := []DecisionKind{KindAllow, KindSuppress, KindDefer}
	for i, d := range ds {
		if d.Kind() != kinds[i] {
			t.Errorf("decision %d kind %s", i, d.Kind())
		}
	}
	if !IsAllow(Allow{}) || IsAllow(Suppress{}) || IsAllow(Defer{}) || IsAllow(nil) {
		t.Error("IsAllow is wrong")
	}
	if ReasonInvoiceSettled != "invoice_settled" || ReasonOutsideBusinessHours != "outside_business_hours" || ReasonPolicyError != "policy_error" {
		t.Error("reason constants changed")
	}
}
