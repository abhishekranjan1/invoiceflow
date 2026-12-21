package events

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/ports"
)

func sampleCmd() ports.SendReminderCommand {
	return ports.SendReminderCommand{
		CommandID: "rem_inv1_1_a0", InvoiceID: "inv1", InvoiceNumber: "INV-0001", CustomerID: "c1",
		CustomerName: "Acme", CustomerEmail: "ap@acme.test", Step: 1, AmountDue: 12345, Currency: "EUR",
		DueDate: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), DaysOverdue: 3,
	}
}

func TestRecorderWritesSendCommand(t *testing.T) {
	store := outbox.NewMemory()
	rec := NewRecorder(store, clock.NewFake(time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)))
	if err := rec.RecordSend(context.Background(), sampleCmd()); err != nil {
		t.Fatal(err)
	}
	rows, _ := store.LockPending(context.Background(), 10)
	if len(rows) != 1 {
		t.Fatalf("rows %d", len(rows))
	}
	env := rows[0].Envelope
	if rows[0].Subject != "collections.reminder.send" || env.Subject != "collections.reminder.send" ||
		env.Type != "collections.reminder.send" || env.Source != "invoiceflow/collections" {
		t.Fatalf("envelope %+v subject %q", env, rows[0].Subject)
	}
	var got map[string]any
	if err := json.Unmarshal(env.Data, &got); err != nil {
		t.Fatal(err)
	}
	amt, _ := got["amount_due"].(map[string]any)
	if amt["amount"] != float64(12345) || amt["currency"] != "EUR" || got["due_date"] != "2026-12-01" ||
		got["command_id"] != "rem_inv1_1_a0" || got["step"] != float64(1) || got["days_overdue"] != float64(3) {
		t.Fatalf("payload %s", env.Data)
	}
}

func TestRecorderRejectsInvalidCommand(t *testing.T) {
	store := outbox.NewMemory()
	rec := NewRecorder(store, nil)
	cmd := sampleCmd()
	cmd.CustomerEmail = "" // the schema requires an address
	err := rec.RecordSend(context.Background(), cmd)
	if errx.KindOf(err) != errx.KindInvalid {
		t.Fatalf("want invalid, got %v", err)
	}
	if rows, _ := store.LockPending(context.Background(), 10); len(rows) != 0 {
		t.Fatalf("an invalid command was written: %d rows", len(rows))
	}
}

func TestReminderIDFromCommand(t *testing.T) {
	ok := map[string]string{"rem_inv1_1_a0": "rem_inv1_1", "r_a12": "r", "rem_a_a3": "rem_a"}
	for in, want := range ok {
		if got, err := ReminderIDFromCommand(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "rem_1", "_a1", "rem_a", "rem_ax", "rem_a-1"} {
		if got, err := ReminderIDFromCommand(in); err == nil {
			t.Errorf("%q: want an error, got %q", in, got)
		}
	}
	r := domain.Reminder{ID: "rem_inv9_2", Attempts: 4}
	if got, err := ReminderIDFromCommand(app.CommandID(r)); err != nil || got != r.ID {
		t.Fatalf("round trip: %q %v", got, err)
	}
}

type stubResults struct {
	mu    sync.Mutex
	got   []app.ReminderResult
	tens  []string
	users []string
	err   error
	calls int
}

func (s *stubResults) HandleResult(ctx context.Context, r app.ReminderResult) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.tens = append(s.tens, reqctx.TenantID(ctx))
	s.users = append(s.users, reqctx.UserID(ctx))
	if s.err != nil {
		return s.err
	}
	s.got = append(s.got, r)
	return nil
}

func setup(t *testing.T, svc *stubResults) (*eventbus.MemoryBus, context.Context) {
	t.Helper()
	bus := eventbus.NewMemoryBus(eventbus.WithMaxDeliver(2), eventbus.WithBackoff())
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := NewConsumer(svc, inbox.NewMemory()).Subscribe(ctx, bus); err != nil {
		t.Fatal(err)
	}
	return bus, ctx
}

func publish(t *testing.T, bus *eventbus.MemoryBus, subject string, data any) eventbus.Envelope {
	t.Helper()
	env, err := eventbus.NewEnvelope(context.Background(), nil, subject, "invoiceflow/notification", subject, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	drain(t, bus)
	return env
}

func drain(t *testing.T, bus *eventbus.MemoryBus) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := bus.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}

var (
	delivered = map[string]any{"command_id": "rem_inv1_1_a0", "invoice_id": "inv1", "step": 1, "delivered_at": "2026-12-04T10:00:00Z"}
	failed    = map[string]any{"command_id": "rem_inv1_2_a1", "invoice_id": "inv1", "step": 2, "reason": "smtp down", "retryable": false}
)

func TestConsumerAppliesResults(t *testing.T) {
	svc := &stubResults{}
	bus, _ := setup(t, svc)
	publish(t, bus, SubjectDelivered, delivered)
	publish(t, bus, SubjectFailed, failed)
	if len(svc.got) != 2 ||
		svc.got[0] != (app.ReminderResult{ReminderID: "rem_inv1_1", Delivered: true}) ||
		svc.got[1] != (app.ReminderResult{ReminderID: "rem_inv1_2", Delivered: false}) {
		t.Fatalf("results %+v", svc.got)
	}
	if svc.tens[0] != "default" || svc.users[0] != "collections-service" {
		t.Fatalf("tenant %q user %q", svc.tens[0], svc.users[0])
	}
	if len(bus.DeadLetters()) != 0 {
		t.Fatalf("dead letters %v", bus.DeadLetters())
	}
}

func TestConsumerSkipsRedeliveredEvent(t *testing.T) {
	svc := &stubResults{}
	bus, _ := setup(t, svc)
	env := publish(t, bus, SubjectDelivered, delivered)
	if err := bus.Publish(context.Background(), env); err != nil { // same event id again
		t.Fatal(err)
	}
	drain(t, bus)
	if svc.calls != 1 {
		t.Fatalf("handled %d times", svc.calls)
	}
}

func TestConsumerSendsBadPayloadsToDeadLetters(t *testing.T) {
	svc := &stubResults{}
	bus, _ := setup(t, svc)
	publish(t, bus, SubjectDelivered, map[string]any{"command_id": "rem_inv1_1_a0"}) // fails the schema
	bad := map[string]any{"command_id": "noattempt", "invoice_id": "i", "step": 1, "delivered_at": "2026-12-04T10:00:00Z"}
	publish(t, bus, SubjectDelivered, bad)
	dl := bus.DeadLetters()
	if len(dl) != 2 || svc.calls != 0 {
		t.Fatalf("dead letters %d, calls %d", len(dl), svc.calls)
	}
	for _, d := range dl {
		if !d.Terminal || d.Attempts != 1 || !errors.Is(d.Err, eventbus.ErrTerminal) {
			t.Fatalf("not terminal: %+v", d)
		}
	}
}

func TestConsumerNotFoundIsTerminalOtherErrorsRetry(t *testing.T) {
	svc := &stubResults{err: errx.NewNotFound("reminder.not_found", "no such reminder")}
	bus, _ := setup(t, svc)
	publish(t, bus, SubjectDelivered, delivered)
	dl := bus.DeadLetters()
	if len(dl) != 1 || !dl[0].Terminal || svc.calls != 1 {
		t.Fatalf("not found: dead %+v calls %d", dl, svc.calls)
	}

	svc2 := &stubResults{err: errors.New("database down")}
	bus2, _ := setup(t, svc2)
	publish(t, bus2, SubjectFailed, failed)
	dl = bus2.DeadLetters()
	if svc2.calls != 2 || len(dl) != 1 || dl[0].Terminal {
		t.Fatalf("retry: calls %d dead %+v", svc2.calls, dl)
	}
}

func TestConsumerKeepsTenantFromContext(t *testing.T) {
	svc := &stubResults{}
	h := NewConsumer(svc, inbox.NewMemory()).handle("reminder.delivered.v1", true)
	ctx := reqctx.WithUserID(reqctx.WithTenantID(context.Background(), "acme"), "someone")
	data, _ := json.Marshal(delivered)
	if err := h(ctx, eventbus.Envelope{Data: data}); err != nil {
		t.Fatal(err)
	}
	if svc.tens[0] != "acme" || svc.users[0] != "someone" {
		t.Fatalf("overwrote %q %q", svc.tens[0], svc.users[0])
	}
}
