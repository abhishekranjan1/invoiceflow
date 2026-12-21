package resilience

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/sony/gobreaker"
)

var errDown = errors.New("boom")

func fail(b *Breaker, n int) {
	for i := 0; i < n; i++ {
		_ = b.Do(func() error { return errDown })
	}
}

func code(err error) string {
	if ae, ok := errx.As(err); ok {
		return ae.Code
	}
	return ""
}

func TestBreakerOpensAfterMoreThanFiveFailures(t *testing.T) {
	b := NewBreaker(BreakerConfig{Name: "disputes"})
	fail(b, 5)
	if b.State() != gobreaker.StateClosed {
		t.Fatalf("5 failures must not open, state %v", b.State())
	}
	fail(b, 1)
	if b.State() != gobreaker.StateOpen {
		t.Fatalf("6 failures must open, state %v", b.State())
	}
	called := false
	err := b.Do(func() error { called = true; return nil })
	if called || code(err) != "dependency.circuit_open" || errx.KindOf(err) != errx.KindUnavailable {
		t.Fatalf("called=%v err=%v", called, err)
	}
}

func TestBreakerSuccessResetsConsecutiveCount(t *testing.T) {
	b := NewBreaker(BreakerConfig{Name: "x"})
	fail(b, 5)
	_ = b.Do(func() error { return nil })
	fail(b, 5)
	if b.State() != gobreaker.StateClosed {
		t.Fatalf("state %v", b.State())
	}
}

func TestBreakerIgnoresClientFaults(t *testing.T) {
	b := NewBreaker(BreakerConfig{Name: "x"})
	for i := 0; i < 20; i++ {
		_ = b.Do(func() error { return errx.NewNotFound("a.b", "missing") })
	}
	if b.State() != gobreaker.StateClosed {
		t.Fatalf("state %v", b.State())
	}
}

func TestBreakerHalfOpenProbeClosesOnSuccess(t *testing.T) {
	var mu sync.Mutex
	var changes []string
	b := NewBreaker(BreakerConfig{Name: "disputes", OpenFor: 30 * time.Millisecond,
		OnStateChange: func(name string, from, to gobreaker.State) {
			mu.Lock()
			defer mu.Unlock()
			changes = append(changes, name+":"+from.String()+">"+to.String())
		}})
	fail(b, 6)
	time.Sleep(60 * time.Millisecond)
	if err := b.Do(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if b.State() != gobreaker.StateClosed {
		t.Fatalf("state %v", b.State())
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"disputes:closed>open", "disputes:open>half-open", "disputes:half-open>closed"}
	if len(changes) != 3 || changes[0] != want[0] || changes[1] != want[1] || changes[2] != want[2] {
		t.Fatalf("%v", changes)
	}
}

func TestBreakerHalfOpenFailureReopens(t *testing.T) {
	b := NewBreaker(BreakerConfig{Name: "x", OpenFor: 30 * time.Millisecond})
	fail(b, 6)
	time.Sleep(60 * time.Millisecond)
	fail(b, 1)
	if b.State() != gobreaker.StateOpen {
		t.Fatalf("state %v", b.State())
	}
}

func TestBulkheadRejectsWhenFull(t *testing.T) {
	bh := NewBulkhead("disputes", 1)
	enter, release := make(chan struct{}), make(chan struct{})
	done := make(chan error)
	go func() {
		done <- bh.Do(context.Background(), func() error { close(enter); <-release; return nil })
	}()
	<-enter
	called := false
	err := bh.Do(context.Background(), func() error { called = true; return nil })
	if called || code(err) != "dependency.too_busy" || errx.KindOf(err) != errx.KindUnavailable {
		t.Fatalf("called=%v err=%v", called, err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := bh.Do(context.Background(), func() error { return nil }); err != nil {
		t.Fatalf("slot must be free again: %v", err)
	}
}

func TestBulkheadFreesSlotOnError(t *testing.T) {
	bh := NewBulkhead("x", 1)
	_ = bh.Do(context.Background(), func() error { return errDown })
	if err := bh.Do(context.Background(), func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}
