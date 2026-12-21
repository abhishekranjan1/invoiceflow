//go:build integration

// Package scenarios holds the cross-service scenario tests. They run against the Compose stack
// (make up) and are started by a person or by make test-integration; they cannot run inside a
// Dev block.
package scenarios

import (
	"context"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/tests/harness"
)

const baselineRecipient = "billing@atlas-supply.example"

// TestBaselineBothOverdueInvoicesAreReminded documents the behaviour as it is today, before the
// dispute pause exists: Collections reminds Atlas Supply about both overdue invoices, including
// INV-1042, which has an open dispute. The dispute pause feature changes this, and this test is
// then changed with it (see dispute_pause_test.go for the finished behaviour).
func TestBaselineBothOverdueInvoicesAreReminded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	h := harness.New(harness.StackFromEnv())

	if err := h.Reset(ctx); err != nil {
		t.Fatal(err)
	}
	// A business hour today (UTC), so the hours policy allows sending. Both invoices are overdue
	// by the seed's own dates, and only the highest due step of each is sent.
	if err := h.SetClock(ctx, harness.BusinessHourToday(time.Now())); err != nil {
		t.Fatal(err)
	}
	res, msgs, err := h.RunRemindersAndWait(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Allowed != 2 {
		t.Errorf("run allowed %d reminders, want 2 (%+v)", res.Allowed, res)
	}
	for _, number := range []string{"INV-1041", "INV-1042"} {
		if n := harness.CountAbout(msgs, number); n != 1 {
			t.Errorf("mail catcher holds %d reminders for %s, want exactly 1", n, number)
		}
	}
	for _, m := range msgs {
		if !m.SentTo(baselineRecipient) {
			t.Errorf("reminder %q went to %v, want Atlas Supply at %s", m.Subject, m.To, baselineRecipient)
		}
	}
	if len(msgs) != 2 {
		t.Errorf("mail catcher holds %d messages, want 2", len(msgs))
	}
}
