package eventbus_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/trace"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

func mk(t *testing.T, ctx context.Context, subject string) eventbus.Envelope {
	t.Helper()
	env, err := eventbus.NewEnvelope(ctx, nil, "invoice.issued", "invoice-service", subject, map[string]any{"n": 1})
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

func TestEnvelopeJSONAttributes(t *testing.T) {
	fc := clock.NewFake(time.Date(2026, 12, 20, 10, 0, 0, 0, time.FixedZone("x", 3600)))
	env, err := eventbus.NewEnvelope(context.Background(), fc, "invoice.issued", "invoice-service", "invoice.issued", json.RawMessage(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(env)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"specversion": "1.0", "type": "invoice.issued", "source": "invoice-service", "subject": "invoice.issued",
		"datacontenttype": "application/json", "time": "2026-12-20T09:00:00Z",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %v, want %v", k, m[k], v)
		}
	}
	if len(env.ID) != 26 {
		t.Errorf("id %q is not a ULID", env.ID)
	}
	if d, ok := m["data"].(map[string]any); !ok || d["a"] != float64(1) {
		t.Errorf("data = %v, want raw JSON object", m["data"])
	}
	if err := env.Validate(); err != nil {
		t.Error(err)
	}
}

func TestNewEnvelopeRejectsBadData(t *testing.T) {
	if _, err := eventbus.NewEnvelope(context.Background(), nil, "t", "s", "a.b", json.RawMessage(`{bad`)); err == nil {
		t.Error("want error for invalid JSON")
	}
	if _, err := eventbus.NewEnvelope(context.Background(), nil, "t", "s", "a.b", make(chan int)); err == nil {
		t.Error("want error for unmarshalable data")
	}
}

func TestContextRoundTripCarriesTraceBaggageCorrelation(t *testing.T) {
	tid, _ := trace.TraceIDFromHex("0af7651916cd43dd8448eb211c80319c")
	sid, _ := trace.SpanIDFromHex("b7ad6b7169203331")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled, Remote: true}))
	tenant, _ := baggage.NewMember("tenant.id", "t1")
	secret, _ := baggage.NewMember("password", "x")
	bag, _ := baggage.New(tenant, secret)
	ctx = baggage.ContextWithBaggage(ctx, bag)
	ctx = reqctx.WithCorrelationID(ctx, "corr-42")

	env := mk(t, ctx, "invoice.issued")
	if env.Traceparent == "" || env.Baggage == "" {
		t.Fatalf("trace not injected: %+v", env)
	}
	got := eventbus.Context(context.Background(), env)
	if otelx.TraceID(got) != tid.String() {
		t.Errorf("trace id = %q", otelx.TraceID(got))
	}
	if reqctx.CorrelationID(got) != "corr-42" {
		t.Errorf("correlation = %q", reqctx.CorrelationID(got))
	}
	gb := baggage.FromContext(got)
	if gb.Member("tenant.id").Value() != "t1" {
		t.Error("tenant.id baggage lost")
	}
	if gb.Member("password").Key() != "" {
		t.Error("unknown baggage key must be stripped")
	}
}

func TestSubjectMatches(t *testing.T) {
	cases := []struct {
		p, s string
		want bool
	}{
		{"a.b", "a.b", true}, {"a.b", "a.c", false}, {"a.*", "a.b", true}, {"a.*", "a.b.c", false},
		{"a.*", "a", false}, {"a.>", "a.b.c", true}, {"a.>", "a.b", true}, {"a.>", "a", false},
		{"*.b", "x.b", true}, {">", "a.b", true}, {"a.b", "a.b.c", false},
	}
	for _, c := range cases {
		if got := eventbus.SubjectMatches(c.p, c.s); got != c.want {
			t.Errorf("SubjectMatches(%q,%q)=%v want %v", c.p, c.s, got, c.want)
		}
	}
}

func TestPublishDeliversToMatchingDurablesOnly(t *testing.T) {
	b := eventbus.NewMemoryBus(eventbus.WithBackoff())
	ctx := context.Background()
	var mu sync.Mutex
	got := map[string]int{}
	h := func(name string) eventbus.Handler {
		return func(_ context.Context, _ eventbus.Envelope) error {
			mu.Lock()
			got[name]++
			mu.Unlock()
			return nil
		}
	}
	for name, pat := range map[string]string{"exact": "invoice.issued", "star": "invoice.*", "tail": "invoice.>", "other": "dispute.*"} {
		if err := b.Subscribe(ctx, pat, name, h(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.Publish(ctx, mk(t, ctx, "invoice.issued")); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, mk(t, ctx, "invoice.payment.received")); err != nil {
		t.Fatal(err)
	}
	drain(t, b)
	want := map[string]int{"exact": 1, "star": 1, "tail": 2}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s got %d want %d", k, got[k], v)
		}
	}
	if got["other"] != 0 {
		t.Error("non-matching subscriber received a message")
	}
}

func TestHandlerContextCarriesCorrelation(t *testing.T) {
	b := eventbus.NewMemoryBus()
	ctx := reqctx.WithCorrelationID(context.Background(), "c-9")
	var seen atomic.Value
	_ = b.Subscribe(ctx, "a.b", "d", func(hc context.Context, _ eventbus.Envelope) error {
		seen.Store(reqctx.CorrelationID(hc))
		return nil
	})
	_ = b.Publish(ctx, mk(t, ctx, "a.b"))
	drain(t, b)
	if seen.Load() != "c-9" {
		t.Errorf("handler saw correlation %v", seen.Load())
	}
}

func TestRedeliversThenSucceeds(t *testing.T) {
	b := eventbus.NewMemoryBus(eventbus.WithBackoff())
	var n atomic.Int32
	_ = b.Subscribe(context.Background(), "a.b", "d", func(context.Context, eventbus.Envelope) error {
		if n.Add(1) < 3 {
			return errors.New("transient")
		}
		return nil
	})
	_ = b.Publish(context.Background(), mk(t, context.Background(), "a.b"))
	drain(t, b)
	if n.Load() != 3 {
		t.Errorf("attempts = %d, want 3", n.Load())
	}
	if len(b.DeadLetters()) != 0 {
		t.Error("message must not be dead-lettered")
	}
}

func TestDeadLettersAfterMaxDeliver(t *testing.T) {
	b := eventbus.NewMemoryBus(eventbus.WithBackoff())
	var n atomic.Int32
	_ = b.Subscribe(context.Background(), "a.b", "d", func(context.Context, eventbus.Envelope) error {
		n.Add(1)
		return errors.New("always")
	})
	env := mk(t, context.Background(), "a.b")
	_ = b.Publish(context.Background(), env)
	drain(t, b)
	if n.Load() != 5 {
		t.Errorf("attempts = %d, want default MaxDeliver 5", n.Load())
	}
	dl := b.DeadLetters()
	if len(dl) != 1 || dl[0].Envelope.ID != env.ID || dl[0].Attempts != 5 || dl[0].Durable != "d" || dl[0].Terminal {
		t.Errorf("dead letters = %+v", dl)
	}
}

func TestCustomMaxDeliver(t *testing.T) {
	b := eventbus.NewMemoryBus(eventbus.WithMaxDeliver(2), eventbus.WithBackoff())
	var n atomic.Int32
	_ = b.Subscribe(context.Background(), "a.b", "d", func(context.Context, eventbus.Envelope) error {
		n.Add(1)
		return errors.New("x")
	})
	_ = b.Publish(context.Background(), mk(t, context.Background(), "a.b"))
	drain(t, b)
	if n.Load() != 2 || len(b.DeadLetters()) != 1 {
		t.Errorf("attempts=%d dead=%d", n.Load(), len(b.DeadLetters()))
	}
}

func TestTerminalErrorSkipsRetries(t *testing.T) {
	b := eventbus.NewMemoryBus(eventbus.WithBackoff())
	var n atomic.Int32
	_ = b.Subscribe(context.Background(), "a.b", "d", func(context.Context, eventbus.Envelope) error {
		n.Add(1)
		return fmt.Errorf("bad payload: %w", eventbus.ErrTerminal)
	})
	_ = b.Publish(context.Background(), mk(t, context.Background(), "a.b"))
	drain(t, b)
	dl := b.DeadLetters()
	if n.Load() != 1 || len(dl) != 1 || !dl[0].Terminal || !errors.Is(dl[0].Err, eventbus.ErrTerminal) {
		t.Errorf("attempts=%d dead=%+v", n.Load(), dl)
	}
}

func TestPanicIsAFailureNotACrash(t *testing.T) {
	b := eventbus.NewMemoryBus(eventbus.WithMaxDeliver(2), eventbus.WithBackoff())
	_ = b.Subscribe(context.Background(), "a.b", "d", func(context.Context, eventbus.Envelope) error { panic("boom") })
	_ = b.Publish(context.Background(), mk(t, context.Background(), "a.b"))
	drain(t, b)
	if len(b.DeadLetters()) != 1 {
		t.Error("panicking handler must end in dead letters")
	}
}

func TestOneFailingConsumerDoesNotAffectAnother(t *testing.T) {
	b := eventbus.NewMemoryBus(eventbus.WithBackoff())
	var ok atomic.Int32
	_ = b.Subscribe(context.Background(), "a.b", "bad", func(context.Context, eventbus.Envelope) error { return errors.New("x") })
	_ = b.Subscribe(context.Background(), "a.b", "good", func(context.Context, eventbus.Envelope) error { ok.Add(1); return nil })
	_ = b.Publish(context.Background(), mk(t, context.Background(), "a.b"))
	drain(t, b)
	if ok.Load() != 1 || len(b.DeadLetters()) != 1 {
		t.Errorf("ok=%d dead=%d", ok.Load(), len(b.DeadLetters()))
	}
}

func TestOrderPerSubscriber(t *testing.T) {
	b := eventbus.NewMemoryBus()
	var mu sync.Mutex
	var ids []string
	_ = b.Subscribe(context.Background(), "a.b", "d", func(_ context.Context, e eventbus.Envelope) error {
		mu.Lock()
		ids = append(ids, e.ID)
		mu.Unlock()
		return nil
	})
	var sent []string
	for i := 0; i < 20; i++ {
		e := mk(t, context.Background(), "a.b")
		sent = append(sent, e.ID)
		_ = b.Publish(context.Background(), e)
	}
	drain(t, b)
	for i := range sent {
		if ids[i] != sent[i] {
			t.Fatalf("order broken at %d", i)
		}
	}
}

func TestPublishValidatesAndSubscribeRejects(t *testing.T) {
	b := eventbus.NewMemoryBus()
	ctx := context.Background()
	if err := b.Publish(ctx, eventbus.Envelope{}); err == nil {
		t.Error("empty envelope must be rejected")
	}
	h := func(context.Context, eventbus.Envelope) error { return nil }
	for _, bad := range []string{"", "a..b", "a.>.b", "a*"} {
		if err := b.Subscribe(ctx, bad, "x"+bad, h); err == nil {
			t.Errorf("pattern %q must be rejected", bad)
		}
	}
	if err := b.Subscribe(ctx, "a.b", "same", h); err != nil {
		t.Fatal(err)
	}
	if err := b.Subscribe(ctx, "a.c", "same", h); err == nil {
		t.Error("duplicate durable must be rejected")
	}
	if err := b.Subscribe(ctx, "a.c", "", h); err == nil {
		t.Error("empty durable must be rejected")
	}
}

func TestCancelledSubscriptionStopsReceiving(t *testing.T) {
	b := eventbus.NewMemoryBus()
	sctx, cancel := context.WithCancel(context.Background())
	var n atomic.Int32
	_ = b.Subscribe(sctx, "a.b", "d", func(context.Context, eventbus.Envelope) error { n.Add(1); return nil })
	cancel()
	_ = b.Publish(context.Background(), mk(t, context.Background(), "a.b"))
	drain(t, b)
	if n.Load() != 0 {
		t.Error("cancelled subscription received a message")
	}
}

func TestDrainHonoursContextAndClose(t *testing.T) {
	b := eventbus.NewMemoryBus(eventbus.WithBackoff(time.Hour))
	_ = b.Subscribe(context.Background(), "a.b", "d", func(context.Context, eventbus.Envelope) error { return errors.New("x") })
	_ = b.Publish(context.Background(), mk(t, context.Background(), "a.b"))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := b.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Drain = %v, want deadline exceeded", err)
	}
	b.Close()
	drain(t, b)
	if err := b.Publish(context.Background(), mk(t, context.Background(), "a.b")); err == nil {
		t.Error("publish after Close must fail")
	}
}

func TestHandlerMayPublishAndDrainWaits(t *testing.T) {
	b := eventbus.NewMemoryBus()
	var got atomic.Int32
	_ = b.Subscribe(context.Background(), "a.first", "one", func(ctx context.Context, _ eventbus.Envelope) error {
		return b.Publish(ctx, mk(t, ctx, "a.second"))
	})
	_ = b.Subscribe(context.Background(), "a.second", "two", func(context.Context, eventbus.Envelope) error { got.Add(1); return nil })
	_ = b.Publish(context.Background(), mk(t, context.Background(), "a.first"))
	drain(t, b)
	if got.Load() != 1 {
		t.Errorf("chained event not delivered before Drain returned (got %d)", got.Load())
	}
}
