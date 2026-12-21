package inbox

import (
	"context"
	"errors"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

func ev(id string) eventbus.Envelope { return eventbus.Envelope{ID: id} }

func TestOnceSkipsADuplicate(t *testing.T) {
	store := NewMemory()
	calls := 0
	h := Once(store, "collections", func(context.Context, eventbus.Envelope) error { calls++; return nil })
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := h(ctx, ev("e1")); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("handler ran %d times", calls)
	}
	if err := h(ctx, ev("e2")); err != nil || calls != 2 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestOnceRecordsOnlyAfterSuccess(t *testing.T) {
	store := NewMemory()
	fail := errors.New("db down")
	calls := 0
	h := Once(store, "c", func(context.Context, eventbus.Envelope) error {
		calls++
		if calls == 1 {
			return fail
		}
		return nil
	})
	ctx := context.Background()
	if err := h(ctx, ev("e1")); !errors.Is(err, fail) {
		t.Fatalf("err = %v", err)
	}
	if seen, _ := store.Seen(ctx, "e1", "c"); seen {
		t.Fatal("failed event recorded as processed")
	}
	if err := h(ctx, ev("e1")); err != nil || calls != 2 {
		t.Fatalf("redelivery: calls=%d err=%v", calls, err)
	}
	if seen, _ := store.Seen(ctx, "e1", "c"); !seen {
		t.Fatal("successful event not recorded")
	}
}

func TestConsumersAreIndependent(t *testing.T) {
	store := NewMemory()
	a, b := 0, 0
	ha := Once(store, "a", func(context.Context, eventbus.Envelope) error { a++; return nil })
	hb := Once(store, "b", func(context.Context, eventbus.Envelope) error { b++; return nil })
	_ = ha(context.Background(), ev("e1"))
	_ = hb(context.Background(), ev("e1"))
	_ = ha(context.Background(), ev("e1"))
	if a != 1 || b != 1 {
		t.Fatalf("a=%d b=%d", a, b)
	}
}

type brokenStore struct{ Store }

func (brokenStore) Seen(context.Context, string, string) (bool, error) {
	return false, errors.New("store down")
}

func TestOnceReturnsStoreErrorWithoutRunningHandler(t *testing.T) {
	ran := false
	h := Once(brokenStore{NewMemory()}, "c", func(context.Context, eventbus.Envelope) error { ran = true; return nil })
	if err := h(context.Background(), ev("e1")); err == nil || ran {
		t.Fatalf("err=%v ran=%v", err, ran)
	}
}

func TestOnceOnTheMemoryBusRunsRedeliveryOnce(t *testing.T) {
	bus := eventbus.NewMemoryBus(eventbus.WithBackoff())
	store := NewMemory()
	calls := 0
	h := Once(store, "c", func(context.Context, eventbus.Envelope) error { calls++; return nil })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := bus.Subscribe(ctx, "a.>", "c", h); err != nil {
		t.Fatal(err)
	}
	e, _ := eventbus.NewEnvelope(ctx, nil, "t", "src", "a.b", nil)
	_ = bus.Publish(ctx, e)
	_ = bus.Publish(ctx, e) // the same id again, as a broker redelivery would
	if err := bus.Drain(ctx); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d", calls)
	}
}
