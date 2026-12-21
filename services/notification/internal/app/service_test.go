package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/app/fakes"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
)

type rig struct {
	svc  *Service
	mail *fakes.Mailer
	deli *fakes.Deliveries
	proc *fakes.Processed
	ev   *fakes.Events
	uow  *fakes.UnitOfWork
	now  time.Time
}

func newRig() *rig {
	r := &rig{
		mail: &fakes.Mailer{}, deli: &fakes.Deliveries{}, proc: &fakes.Processed{},
		ev: &fakes.Events{}, uow: &fakes.UnitOfWork{},
		now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
	}
	n := 0
	r.svc = NewService(Deps{
		Mailer: r.mail, Deliveries: r.deli, Processed: r.proc, Events: r.ev, UnitOfWork: r.uow,
		Clock: clock.NewFake(r.now),
		NewID: func() string { n++; return "dlv_" + string(rune('0'+n)) },
	})
	return r
}

func cmd() SendReminder {
	return SendReminder{
		CommandID: "cmd-1", InvoiceID: "inv-1", InvoiceNumber: "INV-1001", CustomerID: "cus-1",
		CustomerName: "Acme Ltd", CustomerEmail: "alice@example.com", Step: 2,
		AmountDue: Money{Amount: 125000, Currency: "USD"}, DueDate: "2026-11-01", DaysOverdue: 7,
	}
}

func ctx() context.Context { return reqctx.WithTenantID(context.Background(), "ten-1") }

func TestSendRecordsDeliveryAndEvent(t *testing.T) {
	r := newRig()
	if err := r.svc.HandleSendReminder(ctx(), cmd()); err != nil {
		t.Fatal(err)
	}
	sent := r.mail.Sent()
	if len(sent) != 1 || sent[0].To != "alice@example.com" {
		t.Fatalf("sent = %+v", sent)
	}
	if !strings.Contains(sent[0].Message.Subject, "INV-1001") || !strings.Contains(sent[0].Message.Text, "USD 1,250.00") {
		t.Errorf("message not rendered from the command: %+v", sent[0].Message)
	}
	rows := r.deli.All()
	if len(rows) != 1 {
		t.Fatalf("deliveries = %d", len(rows))
	}
	d := rows[0]
	if d.Status != ports.StatusSent || d.CommandID != "cmd-1" || d.TenantID != "ten-1" || d.Step != 2 ||
		d.SentAt == nil || !d.SentAt.Equal(r.now) || d.Error != "" || d.Version != 1 {
		t.Errorf("delivery = %+v", d)
	}
	if d.RecipientMasked != "a***@example.com" {
		t.Errorf("recipient stored as %q", d.RecipientMasked)
	}
	ev := r.ev.Delivered()
	if len(ev) != 1 || ev[0].CommandID != "cmd-1" || ev[0].InvoiceID != "inv-1" || ev[0].Step != 2 || !ev[0].DeliveredAt.Equal(r.now) {
		t.Errorf("delivered events = %+v", ev)
	}
	if len(r.ev.Failed()) != 0 {
		t.Error("unexpected failed event")
	}
	if r.uow.Calls() != 1 {
		t.Errorf("unit of work calls = %d", r.uow.Calls())
	}
}

func TestRedeliveredCommandSendsOnce(t *testing.T) {
	r := newRig()
	for i := 0; i < 3; i++ {
		if err := r.svc.HandleSendReminder(ctx(), cmd()); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(r.mail.Sent()); n != 1 {
		t.Errorf("sent %d emails, want 1", n)
	}
	if n := len(r.deli.All()); n != 1 {
		t.Errorf("deliveries = %d, want 1", n)
	}
	if n := len(r.ev.Delivered()); n != 1 {
		t.Errorf("delivered events = %d, want 1", n)
	}
}

func TestRetryableSendErrorRecordsFailedRetryable(t *testing.T) {
	r := newRig()
	r.mail.Err = errx.NewUnavailable("smtp.unavailable", "smtp down").WithRetryable(true)
	if err := r.svc.HandleSendReminder(ctx(), cmd()); err != nil {
		t.Fatal(err)
	}
	f := r.ev.Failed()
	if len(f) != 1 || !f[0].Retryable || f[0].Reason == "" || f[0].CommandID != "cmd-1" || f[0].Step != 2 {
		t.Fatalf("failed events = %+v", f)
	}
	rows := r.deli.All()
	if len(rows) != 1 || rows[0].Status != ports.StatusFailed || rows[0].Error == "" || rows[0].SentAt != nil {
		t.Errorf("delivery = %+v", rows)
	}
	if len(r.ev.Delivered()) != 0 {
		t.Error("unexpected delivered event")
	}
}

func TestPlainSendErrorIsNotRetryable(t *testing.T) {
	r := newRig()
	r.mail.Err = errors.New("550 mailbox unknown")
	if err := r.svc.HandleSendReminder(ctx(), cmd()); err != nil {
		t.Fatal(err)
	}
	f := r.ev.Failed()
	if len(f) != 1 || f[0].Retryable {
		t.Fatalf("failed events = %+v", f)
	}
}

func TestFailedCommandIsNotResentOnRedelivery(t *testing.T) {
	r := newRig()
	r.mail.Err = errors.New("boom")
	_ = r.svc.HandleSendReminder(ctx(), cmd())
	r.mail.Err = nil
	_ = r.svc.HandleSendReminder(ctx(), cmd())
	if len(r.mail.Sent()) != 0 || len(r.ev.Failed()) != 1 {
		t.Errorf("sent=%d failed=%d", len(r.mail.Sent()), len(r.ev.Failed()))
	}
}

func TestUnknownStepRecordsNonRetryableFailure(t *testing.T) {
	r := newRig()
	c := cmd()
	c.Step = 9
	if err := r.svc.HandleSendReminder(ctx(), c); err != nil {
		t.Fatal(err)
	}
	f := r.ev.Failed()
	if len(f) != 1 || f[0].Retryable || len(r.mail.Sent()) != 0 {
		t.Errorf("failed=%+v sent=%d", f, len(r.mail.Sent()))
	}
}

func TestMissingCommandIDIsInvalid(t *testing.T) {
	r := newRig()
	c := cmd()
	c.CommandID = ""
	err := r.svc.HandleSendReminder(ctx(), c)
	if errx.KindOf(err) != errx.KindInvalid {
		t.Errorf("err = %v", err)
	}
}

func TestMaskEmail(t *testing.T) {
	cases := map[string]string{
		"alice@example.com": "a***@example.com",
		"a@b.co":            "a***@b.co",
		"no-at-sign":        "***",
		"@x.com":            "***",
		"":                  "***",
	}
	for in, want := range cases {
		if got := maskEmail(in); got != want {
			t.Errorf("maskEmail(%q) = %q, want %q", in, got, want)
		}
	}
}
