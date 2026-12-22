package domain

import (
	"errors"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

func usd(n int64) Money { return Money{Amount: n, Currency: "USD"} }

func newDispute(t *testing.T) *Dispute {
	t.Helper()
	d, err := New("dsp_1", "ten_1", "inv_1", "goods arrived damaged", usd(125000), "usr_fin", t0)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return d
}

func inReview(t *testing.T) *Dispute {
	t.Helper()
	d := newDispute(t)
	if err := d.StartReview("usr_fin", t0); err != nil {
		t.Fatalf("StartReview: %v", err)
	}
	return d
}

func TestNew(t *testing.T) {
	d := newDispute(t)
	if d.State != StateOpen || !d.IsActive() || d.Outcome != "" || d.Credit != nil {
		t.Fatalf("unexpected new dispute: %+v", d)
	}
	if d.Notes == nil || len(d.Notes) != 0 {
		t.Fatalf("Notes must be an empty non-nil slice, got %#v", d.Notes)
	}
	if d.InvoiceID != "inv_1" || d.Amount != usd(125000) || d.OpenedBy != "usr_fin" || !d.CreatedAt.Equal(t0) {
		t.Fatalf("fields not set: %+v", d)
	}
}

func TestNewRejectsBadInput(t *testing.T) {
	cases := []struct {
		name    string
		id, inv string
		reason  string
		amount  Money
		by      string
		want    error
	}{
		{"empty reason", "dsp_1", "inv_1", "  ", usd(1), "u", ErrReasonRequired},
		{"zero amount", "dsp_1", "inv_1", "r", usd(0), "u", ErrAmountInvalid},
		{"negative amount", "dsp_1", "inv_1", "r", usd(-5), "u", ErrAmountInvalid},
		{"bad currency", "dsp_1", "inv_1", "r", Money{Amount: 5, Currency: "usd"}, "u", ErrAmountInvalid},
		{"no invoice", "dsp_1", "", "r", usd(1), "u", ErrInvoiceRequired},
		{"no id", "", "inv_1", "r", usd(1), "u", ErrIDRequired},
		{"no actor", "dsp_1", "inv_1", "r", usd(1), "", ErrActorRequired},
	}
	for _, c := range cases {
		_, err := New(c.id, "ten_1", c.inv, c.reason, c.amount, c.by, t0)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

func TestStartReview(t *testing.T) {
	d := newDispute(t)
	later := t0.Add(time.Hour)
	if err := d.StartReview("usr_fin", later); err != nil {
		t.Fatal(err)
	}
	if d.State != StateUnderReview || !d.UpdatedAt.Equal(later) || !d.IsActive() {
		t.Fatalf("after review: %+v", d)
	}
	if err := d.StartReview("usr_fin", later); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("second review err = %v, want ErrInvalidTransition", err)
	}
}

func TestStartReviewOnResolved(t *testing.T) {
	d := inReview(t)
	if err := d.Resolve(OutcomeRejected, nil, "usr_fin", t0); err != nil {
		t.Fatal(err)
	}
	if err := d.StartReview("usr_fin", t0); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("err = %v, want ErrAlreadyResolved", err)
	}
}

func TestAddNote(t *testing.T) {
	d := newDispute(t)
	if err := d.AddNote("note_1", "usr_fin", "called the customer", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if len(d.Notes) != 1 || d.Notes[0].Text != "called the customer" || d.Notes[0].Author != "usr_fin" || d.Notes[0].ID != "note_1" {
		t.Fatalf("notes = %+v", d.Notes)
	}
	if err := d.AddNote("note_2", "usr_fin", "   ", t0); !errors.Is(err, ErrNoteEmpty) {
		t.Fatalf("empty note err = %v", err)
	}
	if err := d.AddNote("note_2", "", "x", t0); !errors.Is(err, ErrActorRequired) {
		t.Fatalf("no author err = %v", err)
	}
	if len(d.Notes) != 1 {
		t.Fatalf("rejected notes were stored: %+v", d.Notes)
	}
}

func TestAddNoteOnResolvedRefused(t *testing.T) {
	d := inReview(t)
	_ = d.Resolve(OutcomeRejected, nil, "usr_fin", t0)
	if err := d.AddNote("note_9", "usr_fin", "late", t0); !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("err = %v, want ErrAlreadyResolved", err)
	}
	if len(d.Notes) != 0 {
		t.Fatal("note stored on resolved dispute")
	}
}

func TestResolveOutcomes(t *testing.T) {
	credit := usd(40000)
	cases := []struct {
		name    string
		outcome Outcome
		credit  *Money
		want    error
	}{
		{"upheld", OutcomeUpheld, nil, nil},
		{"rejected", OutcomeRejected, nil, nil},
		{"settled partial", OutcomeSettled, &credit, nil},
		{"settled full", OutcomeSettled, &Money{Amount: 125000, Currency: "USD"}, nil},
		{"unknown outcome", Outcome("maybe"), nil, ErrOutcomeInvalid},
		{"empty outcome", Outcome(""), nil, ErrOutcomeInvalid},
		{"settled without credit", OutcomeSettled, nil, ErrCreditRequired},
		{"settled zero credit", OutcomeSettled, &Money{Amount: 0, Currency: "USD"}, ErrCreditInvalid},
		{"settled over amount", OutcomeSettled, &Money{Amount: 125001, Currency: "USD"}, ErrCreditExceedsAmount},
		{"settled wrong currency", OutcomeSettled, &Money{Amount: 10, Currency: "EUR"}, ErrCurrencyMismatch},
		{"upheld with credit", OutcomeUpheld, &credit, ErrCreditNotAllowed},
		{"rejected with credit", OutcomeRejected, &credit, ErrCreditNotAllowed},
	}
	for _, c := range cases {
		d := inReview(t)
		at := t0.Add(2 * time.Hour)
		err := d.Resolve(c.outcome, c.credit, "usr_boss", at)
		if !errors.Is(err, c.want) || (c.want == nil && err != nil) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
			continue
		}
		if c.want != nil {
			if d.State != StateUnderReview || d.Outcome != "" || d.Credit != nil || d.ResolvedAt != nil {
				t.Errorf("%s: failed Resolve changed the dispute: %+v", c.name, d)
			}
			continue
		}
		if d.State != StateResolved || d.Outcome != c.outcome || d.IsActive() || d.ResolvedBy != "usr_boss" ||
			d.ResolvedAt == nil || !d.ResolvedAt.Equal(at) || !d.UpdatedAt.Equal(at) {
			t.Errorf("%s: resolved dispute wrong: %+v", c.name, d)
		}
		if c.credit != nil && (d.Credit == nil || *d.Credit != *c.credit) {
			t.Errorf("%s: credit = %v", c.name, d.Credit)
		}
	}
}

func TestResolveCreditIsCopied(t *testing.T) {
	d := inReview(t)
	c := usd(100)
	if err := d.Resolve(OutcomeSettled, &c, "u", t0); err != nil {
		t.Fatal(err)
	}
	c.Amount = 999
	if d.Credit.Amount != 100 {
		t.Fatal("dispute shares the caller's credit value")
	}
}

func TestResolveTwiceIsRefused(t *testing.T) {
	d := inReview(t)
	if err := d.Resolve(OutcomeRejected, nil, "u", t0); err != nil {
		t.Fatal(err)
	}
	err := d.Resolve(OutcomeUpheld, nil, "u", t0.Add(time.Hour))
	if !errors.Is(err, ErrAlreadyResolved) {
		t.Fatalf("err = %v, want ErrAlreadyResolved", err)
	}
	if d.Outcome != OutcomeRejected {
		t.Fatalf("outcome changed to %q", d.Outcome)
	}
}

func TestResolveFromOpen(t *testing.T) {
	d := newDispute(t)
	at := t0.Add(time.Hour)
	if err := d.Resolve(OutcomeRejected, nil, "u", at); err != nil {
		t.Fatalf("resolving an open dispute directly: %v", err)
	}
	if d.State != StateResolved || d.Outcome != OutcomeRejected || d.ResolvedBy != "u" || d.ResolvedAt == nil || !d.ResolvedAt.Equal(at) {
		t.Fatalf("resolved dispute wrong: %+v", d)
	}
}

func TestIsActive(t *testing.T) {
	for state, want := range map[State]bool{StateOpen: true, StateUnderReview: true, StateResolved: false} {
		if got := (&Dispute{State: state}).IsActive(); got != want {
			t.Errorf("IsActive(%s) = %v, want %v", state, got, want)
		}
	}
}

func TestEvents(t *testing.T) {
	d := newDispute(t)
	op := NewDisputeOpened(d)
	if op.EventType() != "dispute.opened" || op.DisputeID != "dsp_1" || op.InvoiceID != "inv_1" ||
		op.Reason != d.Reason || op.Amount != usd(125000) || op.OpenedBy != "usr_fin" || !op.OccurredAt.Equal(t0) {
		t.Fatalf("opened event = %+v", op)
	}
	if _, err := NewDisputeResolved(d); !errors.Is(err, ErrNotResolved) {
		t.Fatalf("resolved event on open dispute err = %v", err)
	}
	_ = d.StartReview("u", t0)
	c := usd(500)
	at := t0.Add(time.Hour)
	if err := d.Resolve(OutcomeSettled, &c, "usr_boss", at); err != nil {
		t.Fatal(err)
	}
	ev, err := NewDisputeResolved(d)
	if err != nil {
		t.Fatal(err)
	}
	if ev.EventType() != "dispute.resolved" || ev.Outcome != OutcomeSettled || ev.Credit == nil || *ev.Credit != c ||
		ev.Amount != usd(125000) || ev.ResolvedBy != "usr_boss" || !ev.OccurredAt.Equal(at) || ev.DisputeID != "dsp_1" || ev.InvoiceID != "inv_1" {
		t.Fatalf("resolved event = %+v", ev)
	}
	var _ Event = op
	var _ Event = ev
}
