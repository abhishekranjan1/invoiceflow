package events

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/app/fakes"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
)

type spy struct {
	mu   sync.Mutex
	cmds []app.SendReminder
	ctxs []context.Context
}

func (s *spy) HandleSendReminder(ctx context.Context, c app.SendReminder) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cmds = append(s.cmds, c)
	s.ctxs = append(s.ctxs, ctx)
	return nil
}

func command(id string) app.SendReminder {
	return app.SendReminder{
		CommandID: id, InvoiceID: "inv-1", InvoiceNumber: "INV-1001", CustomerID: "cus-1",
		CustomerName: "Acme Ltd", CustomerEmail: "alice@example.com", Step: 1,
		AmountDue: app.Money{Amount: 125000, Currency: "USD"}, DueDate: "2026-11-01", DaysOverdue: 7,
	}
}

func envelope(t *testing.T, data any) eventbus.Envelope {
	t.Helper()
	env, err := eventbus.NewEnvelope(context.Background(), nil, "collections.reminder.send", "invoiceflow/collections", CommandSubject, data)
	if err != nil {
		t.Fatal(err)
	}
	return env
}

func drain(t *testing.T, b *eventbus.MemoryBus) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Drain(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSubscribeUsesDurableNameAndSubject(t *testing.T) {
	bus := eventbus.NewMemoryBus(eventbus.WithBackoff())
	seen := inbox.NewMemory()
	h := &spy{}
	if err := Subscribe(context.Background(), bus, seen, h); err != nil {
		t.Fatal(err)
	}
	// The durable name is taken, so a second consumer with it conflicts.
	err := bus.Subscribe(context.Background(), CommandSubject, "notification", func(context.Context, eventbus.Envelope) error { return nil })
	if ae, ok := errx.As(err); !ok || ae.Code != "durable_exists" {
		t.Fatalf("durable name not registered as notification: %v", err)
	}
	env := envelope(t, command("cmd-1"))
	if err := bus.Publish(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	drain(t, bus)
	if len(h.cmds) != 1 || h.cmds[0].CommandID != "cmd-1" {
		t.Fatalf("handled %+v", h.cmds)
	}
	// The inbox records the event id under the same consumer name.
	if ok, _ := seen.Seen(context.Background(), env.ID, "notification"); !ok {
		t.Fatal("inbox did not record the event for consumer notification")
	}
}

func TestHandlerSetsDefaultTenantAndUser(t *testing.T) {
	h := &spy{}
	if err := NewHandler(h)(context.Background(), envelope(t, command("c"))); err != nil {
		t.Fatal(err)
	}
	ctx := h.ctxs[0]
	if reqctx.TenantID(ctx) != "default" || reqctx.UserID(ctx) != "notification-service" {
		t.Fatalf("tenant %q user %q", reqctx.TenantID(ctx), reqctx.UserID(ctx))
	}
}

func TestHandlerKeepsExistingPrincipal(t *testing.T) {
	h := &spy{}
	ctx := reqctx.WithUserID(reqctx.WithTenantID(context.Background(), "ten-9"), "u-1")
	if err := NewHandler(h)(ctx, envelope(t, command("c"))); err != nil {
		t.Fatal(err)
	}
	if reqctx.TenantID(h.ctxs[0]) != "ten-9" || reqctx.UserID(h.ctxs[0]) != "u-1" {
		t.Fatal("existing tenant or user was replaced")
	}
}

func TestHandlerRestoresTraceAndCorrelation(t *testing.T) {
	h := &spy{}
	src := reqctx.WithCorrelationID(context.Background(), "corr-42")
	env, err := eventbus.NewEnvelope(src, nil, "collections.reminder.send", "x", CommandSubject, command("c"))
	if err != nil {
		t.Fatal(err)
	}
	if err := NewHandler(h)(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	if got := reqctx.CorrelationID(h.ctxs[0]); got != "corr-42" {
		t.Fatalf("correlation id %q", got)
	}
}

func TestInvalidPayloadIsTerminal(t *testing.T) {
	bad := map[string]any{"command_id": "c", "step": 9}
	h := &spy{}
	err := NewHandler(h)(context.Background(), envelope(t, bad))
	if !errors.Is(err, eventbus.ErrTerminal) || len(h.cmds) != 0 {
		t.Fatalf("err %v, handled %d", err, len(h.cmds))
	}
	// Through the bus it is dead-lettered after one attempt, not retried.
	bus := eventbus.NewMemoryBus(eventbus.WithBackoff())
	if err := Subscribe(context.Background(), bus, inbox.NewMemory(), h); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(context.Background(), envelope(t, bad)); err != nil {
		t.Fatal(err)
	}
	drain(t, bus)
	dl := bus.DeadLetters()
	if len(dl) != 1 || !dl[0].Terminal || dl[0].Attempts != 1 || dl[0].Durable != "notification" {
		t.Fatalf("dead letters %+v", dl)
	}
}

func TestRecorderWritesBothEvents(t *testing.T) {
	store := outbox.NewMemory()
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	rec := NewRecorder(store, clock.NewFake(now))
	ctx := context.Background()
	if err := rec.RecordDelivered(ctx, ports.ReminderDelivered{CommandID: "c1", InvoiceID: "i1", Step: 2, DeliveredAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := rec.RecordFailed(ctx, ports.ReminderFailed{CommandID: "c2", InvoiceID: "i1", Step: 3, Reason: "refused", Retryable: true}); err != nil {
		t.Fatal(err)
	}
	rows, _ := store.LockPending(ctx, 10)
	if len(rows) != 2 {
		t.Fatalf("rows %d", len(rows))
	}
	for i, want := range []string{"notification.reminder.delivered", "notification.reminder.failed"} {
		e := rows[i].Envelope
		if rows[i].Subject != want || e.Type != want || e.Subject != want || e.Source != "invoiceflow/notification" || !e.Time.Equal(now) {
			t.Fatalf("row %d: %+v", i, rows[i])
		}
	}
	var f ports.ReminderFailed
	if err := json.Unmarshal(rows[1].Envelope.Data, &f); err != nil || f.CommandID != "c2" || f.Reason != "refused" || !f.Retryable {
		t.Fatalf("failed payload %+v %v", f, err)
	}
}

func TestRecorderRefusesPayloadBreakingContract(t *testing.T) {
	store := outbox.NewMemory()
	rec := NewRecorder(store, nil)
	err := rec.RecordFailed(context.Background(), ports.ReminderFailed{InvoiceID: "i1", Step: 1})
	if err == nil {
		t.Fatal("missing command_id accepted")
	}
	if n, _ := store.CountPending(context.Background()); n != 0 {
		t.Fatalf("outbox has %d rows", n)
	}
}

// The whole path on in-memory parts: the same command twice, in two envelopes, sends one mail
// and writes one delivered event.
func TestCommandHandledOnceEndToEnd(t *testing.T) {
	mail := &fakes.Mailer{}
	store := outbox.NewMemory()
	svc := app.NewService(app.Deps{
		Mailer: mail, Deliveries: &fakes.Deliveries{}, Processed: &fakes.Processed{},
		Events: NewRecorder(store, nil), UnitOfWork: &fakes.UnitOfWork{},
	})
	bus := eventbus.NewMemoryBus(eventbus.WithBackoff())
	if err := Subscribe(context.Background(), bus, inbox.NewMemory(), svc); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := bus.Publish(context.Background(), envelope(t, command("cmd-7"))); err != nil {
			t.Fatal(err)
		}
	}
	drain(t, bus)
	if got := len(mail.Sent()); got != 1 {
		t.Fatalf("mails sent: %d", got)
	}
	rows, _ := store.LockPending(context.Background(), 10)
	if len(rows) != 1 || rows[0].Subject != DeliveredSubject {
		t.Fatalf("outbox %+v", rows)
	}
	if !strings.Contains(string(rows[0].Envelope.Data), `"command_id":"cmd-7"`) {
		t.Fatalf("data %s", rows[0].Envelope.Data)
	}
}
