package outbox

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

func env(t *testing.T, id, subject string) eventbus.Envelope {
	t.Helper()
	e, err := eventbus.NewEnvelope(context.Background(), nil, subject, "invoiceflow/test", subject, map[string]string{"n": id})
	if err != nil {
		t.Fatal(err)
	}
	e.ID = id
	return e
}

// recordingPublisher records ids and fails the ids listed in failing, as many times as given.
type recordingPublisher struct {
	mu      sync.Mutex
	ids     []string
	failing map[string]int
}

func (p *recordingPublisher) Publish(_ context.Context, e eventbus.Envelope) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failing[e.ID] > 0 {
		p.failing[e.ID]--
		return errors.New("broker down")
	}
	p.ids = append(p.ids, e.ID)
	return nil
}

func (p *recordingPublisher) published() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.ids...)
}

func TestWriterAddValidates(t *testing.T) {
	w := NewWriter(NewMemory())
	ctx := context.Background()
	if err := w.Add(ctx, "", env(t, "a", "x.y")); err == nil {
		t.Fatal("empty subject accepted")
	}
	if err := w.Add(ctx, "x.z", env(t, "a", "x.y")); err == nil {
		t.Fatal("subject mismatch accepted")
	}
	bad := env(t, "a", "x.y")
	bad.Type = ""
	if err := w.Add(ctx, "x.y", bad); err == nil {
		t.Fatal("invalid envelope accepted")
	}
}

func TestWriterFillsEnvelopeSubject(t *testing.T) {
	m := NewMemory()
	e := env(t, "a", "x.y")
	e.Subject = ""
	if err := NewWriter(m).Add(context.Background(), "x.y", e); err != nil {
		t.Fatal(err)
	}
	rows, _ := m.LockPending(context.Background(), 10)
	if len(rows) != 1 || rows[0].Envelope.Subject != "x.y" || rows[0].Subject != "x.y" {
		t.Fatalf("rows = %+v", rows)
	}
}

func TestMemoryPendingInIDOrder(t *testing.T) {
	m := NewMemory()
	ctx := context.Background()
	for _, id := range []string{"a", "b", "c"} {
		if err := m.Insert(ctx, "x.y", env(t, id, "x.y")); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := m.LockPending(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Envelope.ID != "a" || rows[1].Envelope.ID != "b" || rows[0].ID >= rows[1].ID {
		t.Fatalf("rows = %+v", rows)
	}
}

func newRelay(m *Memory, pub eventbus.Publisher, extra ...Option) (*Relay, *[]time.Duration) {
	var sleeps []time.Duration
	opts := []Option{
		WithSleep(func(ctx context.Context, d time.Duration) error { sleeps = append(sleeps, d); return ctx.Err() }),
		WithRand(func() float64 { return 1 }),
	}
	return NewRelay(m, pub, append(opts, extra...)...), &sleeps
}

func TestRelayPublishesInOrderAndMarks(t *testing.T) {
	m := NewMemory()
	ctx := context.Background()
	for _, id := range []string{"a", "b", "c"} {
		_ = m.Insert(ctx, "x.y", env(t, id, "x.y"))
	}
	pub := &recordingPublisher{}
	r, _ := newRelay(m, pub, WithBatchSize(2))
	n, err := r.RunOnce(ctx)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if r.Pending(ctx) != 1 {
		t.Fatalf("pending = %d", r.Pending(ctx))
	}
	if _, err := r.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	got := pub.published()
	if len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Fatalf("published = %v", got)
	}
	if r.Pending(ctx) != 0 {
		t.Fatal("rows left pending")
	}
}

func TestRelayNeverSkipsAFailedRow(t *testing.T) {
	m := NewMemory()
	ctx := context.Background()
	for _, id := range []string{"a", "b", "c"} {
		_ = m.Insert(ctx, "x.y", env(t, id, "x.y"))
	}
	pub := &recordingPublisher{failing: map[string]int{"b": 1}}
	r, _ := newRelay(m, pub)
	n, err := r.RunOnce(ctx)
	if err == nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if got := pub.published(); len(got) != 1 || got[0] != "a" {
		t.Fatalf("published = %v (c must not pass b)", got)
	}
	rows, _ := m.LockPending(ctx, 10)
	if len(rows) != 2 || rows[0].Envelope.ID != "b" || rows[0].Attempts != 1 || rows[0].LastError == "" {
		t.Fatalf("rows = %+v", rows)
	}
	if _, err := r.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if got := pub.published(); len(got) != 3 || got[1] != "b" || got[2] != "c" {
		t.Fatalf("published = %v", got)
	}
}

func TestRunBacksOffAndStopsOnCancel(t *testing.T) {
	m := NewMemory()
	_ = m.Insert(context.Background(), "x.y", env(t, "a", "x.y"))
	pub := &recordingPublisher{failing: map[string]int{"a": 3}}
	ctx, cancel := context.WithCancel(context.Background())
	var sleeps []time.Duration
	var gauge []int
	r := NewRelay(m, pub,
		WithBackoff(time.Second, 3*time.Second),
		WithPollInterval(time.Minute),
		WithRand(func() float64 { return 1 }),
		WithGauge(func(n int) { gauge = append(gauge, n) }),
		WithSleep(func(ctx context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			if len(sleeps) == 5 {
				cancel()
			}
			return ctx.Err()
		}))
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop on cancel")
	}
	// three failures: 1s, 2s, 3s (capped); then success, then idle polls.
	want := []time.Duration{time.Second, 2 * time.Second, 3 * time.Second, time.Minute, time.Minute}
	if len(sleeps) != len(want) {
		t.Fatalf("sleeps = %v", sleeps)
	}
	for i := range want {
		if sleeps[i] != want[i] {
			t.Fatalf("sleeps = %v, want %v", sleeps, want)
		}
	}
	if got := pub.published(); len(got) != 1 || got[0] != "a" {
		t.Fatalf("published = %v", got)
	}
	if len(gauge) == 0 || gauge[len(gauge)-1] != 0 || gauge[0] != 1 {
		t.Fatalf("gauge = %v", gauge)
	}
}

type fakeTx struct{ calls int }

func (f *fakeTx) WithTx(ctx context.Context, fn func(context.Context) error) error {
	f.calls++
	return fn(ctx)
}

func TestRelayRunsEachBatchInATransaction(t *testing.T) {
	m := NewMemory()
	_ = m.Insert(context.Background(), "x.y", env(t, "a", "x.y"))
	tx := &fakeTx{}
	r, _ := newRelay(m, &recordingPublisher{}, WithTx(tx))
	if _, err := r.RunOnce(context.Background()); err != nil || tx.calls != 1 {
		t.Fatalf("calls=%d err=%v", tx.calls, err)
	}
}
