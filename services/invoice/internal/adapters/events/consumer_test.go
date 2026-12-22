package events

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app/fakes"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
)

type rig struct {
	svc *app.Service
	mem *fakes.Memory
	bus *eventbus.MemoryBus
	ctx context.Context
	inv *domain.Invoice
}

func usd(n int64) domain.Money { return domain.Money{Amount: n, Currency: "USD"} }

// newRig has one open invoice of 87550 in the default tenant, the consumer wired to a memory bus.
func newRig(t *testing.T, store inbox.Store) *rig {
	t.Helper()
	mem := fakes.NewMemory()
	svc := app.New(app.Deps{Invoices: mem, Customers: mem, UoW: mem, Clock: clock.NewFake(time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)), IDs: fakes.NewSequentialIDs()})
	ctx := reqctx.WithTenantID(context.Background(), DefaultTenant)
	cus, err := svc.CreateCustomer(ctx, app.CreateCustomerInput{Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	inv, err := svc.CreateInvoice(ctx, app.CreateInvoiceInput{
		CustomerID: cus.ID, Number: "INV-1", DueDate: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), Currency: "USD",
		Lines: []domain.Line{{Description: "work", Quantity: 1, UnitPrice: usd(87550)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	bus := eventbus.NewMemoryBus(eventbus.WithBackoff(), eventbus.WithMaxDeliver(3))
	t.Cleanup(bus.Close)
	if err := NewConsumer(svc, store).Subscribe(context.Background(), bus); err != nil {
		t.Fatal(err)
	}
	return &rig{svc: svc, mem: mem, bus: bus, ctx: ctx, inv: inv}
}

func (r *rig) publish(t *testing.T, id string, data any) {
	t.Helper()
	env, err := eventbus.NewEnvelope(context.Background(), nil, "dispute.resolved", "invoiceflow/dispute", "dispute.resolved", data)
	if err != nil {
		t.Fatal(err)
	}
	env.ID = id
	if err := r.bus.Publish(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	dctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.bus.Drain(dctx); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) state(t *testing.T) (domain.Money, domain.Status, int) {
	t.Helper()
	inv, err := r.svc.GetInvoice(r.ctx, r.inv.ID)
	if err != nil {
		t.Fatal(err)
	}
	return inv.Balance(), inv.Status, len(inv.Credits)
}

func resolved(invoiceID, dispute, outcome string, credit, amount int64) map[string]any {
	m := map[string]any{"dispute_id": dispute, "invoice_id": invoiceID, "outcome": outcome,
		"amount": map[string]any{"amount": amount, "currency": "USD"}}
	if credit > 0 {
		m["credit"] = map[string]any{"amount": credit, "currency": "USD"}
	}
	return m
}

func TestSettledEventCreditsTheInvoice(t *testing.T) {
	r := newRig(t, inbox.NewMemory())
	r.publish(t, "ev1", resolved(r.inv.ID, "dsp_1", "settled", 7550, 20000))
	if b, st, n := r.state(t); b != usd(80000) || st != domain.StatusPartiallyPaid || n != 1 {
		t.Fatalf("balance %v status %s credits %d", b, st, n)
	}
}

func TestUpheldEventCreditsTheDisputedAmountAndRejectedNothing(t *testing.T) {
	r := newRig(t, inbox.NewMemory())
	r.publish(t, "ev1", resolved(r.inv.ID, "dsp_1", "rejected", 0, 20000))
	if b, _, n := r.state(t); b != usd(87550) || n != 0 {
		t.Fatalf("rejected changed the invoice: %v %d", b, n)
	}
	r.publish(t, "ev2", resolved(r.inv.ID, "dsp_2", "upheld", 0, 87550))
	if b, st, n := r.state(t); !b.IsZero() || st != domain.StatusPaid || n != 1 {
		t.Fatalf("balance %v status %s credits %d", b, st, n)
	}
}

func TestRedeliveredAndDuplicateEventsCreditOnce(t *testing.T) {
	r := newRig(t, inbox.NewMemory())
	ev := resolved(r.inv.ID, "dsp_1", "settled", 1000, 5000)
	r.publish(t, "ev1", ev)
	r.publish(t, "ev1", ev) // same event id: the inbox skips it
	r.publish(t, "ev2", ev) // new event id, same dispute: the invoice refuses to credit twice
	if b, _, n := r.state(t); b != usd(86550) || n != 1 {
		t.Fatalf("balance %v credits %d", b, n)
	}
}

func TestBadEventsGoToTheDeadLetters(t *testing.T) {
	r := newRig(t, inbox.NewMemory())
	r.publish(t, "ev1", map[string]any{"dispute_id": "d", "invoice_id": r.inv.ID, "outcome": "maybe"})
	r.publish(t, "ev2", resolved("inv_unknown", "dsp_9", "upheld", 0, 100))
	dl := r.bus.DeadLetters()
	if len(dl) != 2 || !dl[0].Terminal || !dl[1].Terminal || !errors.Is(dl[0].Err, eventbus.ErrTerminal) {
		t.Fatalf("dead letters %+v", dl)
	}
	if _, _, n := r.state(t); n != 0 {
		t.Fatal("a bad event credited the invoice")
	}
}

type flakyInbox struct {
	inbox.Store
	fails int
}

func (f *flakyInbox) Seen(ctx context.Context, id, c string) (bool, error) {
	if f.fails > 0 {
		f.fails--
		return false, errors.New("database down")
	}
	return f.Store.Seen(ctx, id, c)
}

func TestTransientFailureIsRetriedAndCreditsOnce(t *testing.T) {
	r := newRig(t, &flakyInbox{Store: inbox.NewMemory(), fails: 2})
	b, _ := json.Marshal(resolved(r.inv.ID, "dsp_1", "settled", 1000, 5000))
	r.publish(t, "ev1", json.RawMessage(b))
	if bal, _, n := r.state(t); bal != usd(86550) || n != 1 || len(r.bus.DeadLetters()) != 0 {
		t.Fatalf("balance %v credits %d dead %d", bal, n, len(r.bus.DeadLetters()))
	}
}
