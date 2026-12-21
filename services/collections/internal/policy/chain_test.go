package policy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// fake is a policy that records that it ran and returns what it was given.
type fake struct {
	d     domain.Decision
	err   error
	calls *[]string
	name  string
}

func (f fake) Evaluate(_ context.Context, _ domain.Reminder) (domain.Decision, error) {
	if f.calls != nil {
		*f.calls = append(*f.calls, f.name)
	}
	return f.d, f.err
}

func eval(t *testing.T, c *Chain) domain.Decision {
	t.Helper()
	d, err := c.Evaluate(context.Background(), domain.Reminder{ID: "r1", Step: 1})
	if err != nil {
		t.Fatalf("Evaluate returned an error: %v", err)
	}
	return d
}

func TestEmptyChainAllows(t *testing.T) {
	if d := eval(t, NewChain()); !domain.IsAllow(d) {
		t.Fatalf("empty chain = %#v, want Allow", d)
	}
}

func TestAllAllowMeansAllow(t *testing.T) {
	c := NewChain(fake{d: domain.Allow{}}, fake{d: domain.Allow{}})
	if d := eval(t, c); !domain.IsAllow(d) {
		t.Fatalf("got %#v", d)
	}
}

func TestFirstNonAllowWinsAndLaterPoliciesDoNotRun(t *testing.T) {
	var calls []string
	sup := domain.Suppress{Reason: domain.ReasonInvoiceSettled}
	c := NewChain(
		fake{d: domain.Allow{}, calls: &calls, name: "a"},
		fake{d: sup, calls: &calls, name: "b"},
		fake{d: domain.Defer{Reason: "x"}, calls: &calls, name: "c"},
	)
	d := eval(t, c)
	if d != domain.Decision(sup) {
		t.Fatalf("got %#v, want %#v", d, sup)
	}
	if len(calls) != 2 || calls[0] != "a" || calls[1] != "b" {
		t.Fatalf("policies ran %v, want [a b]", calls)
	}
}

func TestSuppressKeepsResumeAt(t *testing.T) {
	at := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	c := NewChain(fake{d: domain.Suppress{Reason: domain.ReasonOutsideBusinessHours, ResumeAt: at}})
	s, ok := eval(t, c).(domain.Suppress)
	if !ok || !s.ResumeAt.Equal(at) || s.Reason != domain.ReasonOutsideBusinessHours {
		t.Fatalf("got %#v", s)
	}
}

func TestPolicyErrorDefersAndNeverAllows(t *testing.T) {
	boom := errors.New("lookup failed")
	var calls []string
	c := NewChain(
		fake{err: boom, d: domain.Allow{}, calls: &calls, name: "a"}, // an Allow next to an error is still an error
		fake{d: domain.Allow{}, calls: &calls, name: "b"},
	)
	d := eval(t, c)
	df, ok := d.(domain.Defer)
	if !ok || df.Reason != domain.ReasonPolicyError {
		t.Fatalf("got %#v, want Defer{policy_error}", d)
	}
	if len(calls) != 1 {
		t.Fatalf("policies after the failing one ran: %v", calls)
	}
}

func TestNilDecisionWithoutErrorDefers(t *testing.T) {
	d := eval(t, NewChain(fake{}))
	if df, ok := d.(domain.Defer); !ok || df.Reason != domain.ReasonPolicyError {
		t.Fatalf("got %#v", d)
	}
}

func TestObserverSeesTheError(t *testing.T) {
	boom := errors.New("lookup failed")
	var got error
	var gotPolicy ReminderPolicy
	bad := fake{err: boom}
	c := NewChain(bad).ObserveErrors(func(_ context.Context, p ReminderPolicy, err error) {
		gotPolicy, got = p, err
	})
	eval(t, c)
	if !errors.Is(got, boom) || gotPolicy == nil {
		t.Fatalf("observer got policy=%v err=%v", gotPolicy, got)
	}
}

func TestChainIsAPolicyItself(t *testing.T) {
	var _ ReminderPolicy = (*Chain)(nil)
	inner := NewChain(fake{d: domain.Suppress{Reason: "r"}})
	outer := NewChain(inner, fake{d: domain.Allow{}})
	if d := eval(t, outer); d.Kind() != domain.KindSuppress {
		t.Fatalf("got %#v", d)
	}
}

func TestPoliciesRunInConstructorOrder(t *testing.T) {
	var calls []string
	c := NewChain(
		fake{d: domain.Allow{}, calls: &calls, name: "1"},
		fake{d: domain.Allow{}, calls: &calls, name: "2"},
		fake{d: domain.Allow{}, calls: &calls, name: "3"},
	)
	eval(t, c)
	if got := calls[0] + calls[1] + calls[2]; got != "123" {
		t.Fatalf("order %s", got)
	}
}
