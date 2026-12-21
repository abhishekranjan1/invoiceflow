//go:build integration && feature_dispute_pause

package scenarios

import (
	"context"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/tests/harness"
)

// These tests describe the finished behaviour: an invoice with an active dispute is not
// reminded, and reminders resume after resolution only while a balance remains. They fail on
// the baseline ON PURPOSE (INV-1042 is reminded today) and pass once the dispute pause is built.
// They run only with: -tags 'integration feature_dispute_pause'.

const featureRecipient = "billing@atlas-supply.example"

// TestDisputedInvoiceIsNotReminded: INV-1041 is reminded, the disputed INV-1042 is not.
func TestDisputedInvoiceIsNotReminded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	h := harness.New(harness.StackFromEnv())

	if err := h.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.SetClock(ctx, harness.BusinessHourToday(time.Now())); err != nil {
		t.Fatal(err)
	}
	_, msgs, err := h.RunRemindersAndWait(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if harness.CountAbout(msgs, "INV-1041") != 1 {
		t.Errorf("INV-1041 was not reminded exactly once (%d reminders)", harness.CountAbout(msgs, "INV-1041"))
	}
	if harness.CountAbout(msgs, "INV-1042") != 0 {
		t.Error("disputed invoice INV-1042 was reminded")
	}
}

// TestRemindersResumeAfterRejectedDisputeUntilPaid: a rejected dispute leaves the balance owing,
// so INV-1042 is reminded once; after full payment no further reminder follows.
func TestRemindersResumeAfterRejectedDisputeUntilPaid(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	h := harness.New(harness.StackFromEnv())

	if err := h.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	day := harness.BusinessHourToday(time.Now())
	if err := h.SetClock(ctx, day); err != nil {
		t.Fatal(err)
	}
	_, msgs, err := h.RunRemindersAndWait(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if harness.CountAbout(msgs, "INV-1042") != 0 {
		t.Fatal("disputed invoice INV-1042 was reminded")
	}

	inv, err := h.Invoice(ctx, "INV-1042")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.ResolveDispute(ctx, inv.ID, "rejected"); err != nil {
		t.Fatal(err)
	}
	if err := h.SetClock(ctx, day.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, msgs, err = h.RunRemindersAndWait(ctx, len(msgs))
	if err != nil {
		t.Fatal(err)
	}
	if n := harness.CountAbout(msgs, "INV-1042"); n != 1 {
		t.Fatalf("after the dispute was rejected INV-1042 has %d reminders, want 1", n)
	}
	for _, m := range msgs {
		if m.About("INV-1042") && !m.SentTo(featureRecipient) {
			t.Errorf("reminder %q went to %v, want %s", m.Subject, m.To, featureRecipient)
		}
	}

	inv, err = h.Invoice(ctx, "INV-1042")
	if err != nil {
		t.Fatal(err)
	}
	if err := h.PayInvoice(ctx, inv.ID, inv.Balance); err != nil {
		t.Fatal(err)
	}
	// Six days on: the next ladder step of INV-1042 would be due, so a reminder here would show
	// that a paid invoice is still chased.
	if err := h.SetClock(ctx, day.Add(6*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	_, msgs, err = h.RunRemindersAndWait(ctx, len(msgs))
	if err != nil {
		t.Fatal(err)
	}
	if n := harness.CountAbout(msgs, "INV-1042"); n != 1 {
		t.Errorf("paid invoice INV-1042 has %d reminders, want still 1", n)
	}
}
