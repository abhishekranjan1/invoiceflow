//go:build integration

package nats

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

// Needs NATS_URL pointing at a disposable JetStream server.
func TestRoundTripRedeliveryAndDLQ(t *testing.T) {
	url := os.Getenv("NATS_URL")
	if url == "" {
		t.Skip("NATS_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_, js, err := Connect(ctx, Config{URL: url, Name: "invoiceflow-test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := EnsureStreams(ctx, js); err != nil {
		t.Fatal(err)
	}
	if err := EnsureStreams(ctx, js); err != nil { // second call updates, never fails
		t.Fatal(err)
	}
	bus := New(js)

	got := make(chan eventbus.Envelope, 4)
	if err := bus.Subscribe(ctx, "invoice.itest.ok", "itest-ok", func(_ context.Context, e eventbus.Envelope) error {
		got <- e
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	env, _ := eventbus.NewEnvelope(ctx, nil, "invoice.itest.ok", "itest", "invoice.itest.ok", map[string]int{"n": 1})
	if err := bus.Publish(ctx, env); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(ctx, env); err != nil { // same id: broker drops the duplicate
		t.Fatal(err)
	}
	select {
	case e := <-got:
		if e.ID != env.ID {
			t.Fatalf("id = %s", e.ID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no delivery")
	}
	select {
	case <-got:
		t.Fatal("duplicate delivered")
	case <-time.After(2 * time.Second):
	}

	// A terminal failure lands on dlq.<subject>.
	dead := make(chan eventbus.Envelope, 1)
	if err := bus.Subscribe(ctx, "dlq.invoice.itest.bad", "itest-dlq", func(_ context.Context, e eventbus.Envelope) error {
		dead <- e
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Subscribe(ctx, "invoice.itest.bad", "itest-bad", func(context.Context, eventbus.Envelope) error {
		return errors.Join(errors.New("nope"), eventbus.ErrTerminal)
	}); err != nil {
		t.Fatal(err)
	}
	bad, _ := eventbus.NewEnvelope(ctx, nil, "invoice.itest.bad", "itest", "invoice.itest.bad", nil)
	if err := bus.Publish(ctx, bad); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-dead:
		if e.ID != bad.ID {
			t.Fatalf("dlq id = %s", e.ID)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("nothing in the DLQ")
	}
}
