package resilience

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

func testPolicy(sleeps *[]time.Duration) Policy {
	p := DefaultPolicy()
	p.Rand = func() float64 { return 1 } // top of the jitter range, so delays are predictable
	p.Sleep = func(_ context.Context, d time.Duration) error { *sleeps = append(*sleeps, d); return nil }
	return p
}

func TestDefaultPolicy(t *testing.T) {
	p := DefaultPolicy()
	if p.MaxAttempts != 3 || p.Base != 100*time.Millisecond || p.Max != 2*time.Second {
		t.Fatalf("%+v", p)
	}
}

func TestRetryStopsAfterSuccess(t *testing.T) {
	var sleeps []time.Duration
	calls := 0
	err := Retry(context.Background(), testPolicy(&sleeps), func(context.Context) error {
		calls++
		if calls < 3 {
			return errx.NewUnavailable("x.down", "down")
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("err=%v calls=%d", err, calls)
	}
	if len(sleeps) != 2 || sleeps[0] != 100*time.Millisecond || sleeps[1] != 200*time.Millisecond {
		t.Fatalf("sleeps %v", sleeps)
	}
}

func TestRetryGivesUpAtMaxAttempts(t *testing.T) {
	var sleeps []time.Duration
	calls := 0
	last := errx.NewUnavailable("x.down", "down")
	err := Retry(context.Background(), testPolicy(&sleeps), func(context.Context) error { calls++; return last })
	if calls != 3 || !errors.Is(err, last) {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestRetrySkipsNonRetryable(t *testing.T) {
	var sleeps []time.Duration
	for _, e := range []error{errx.NewInvalid("a.b", "bad"), errors.New("plain")} {
		calls := 0
		err := Retry(context.Background(), testPolicy(&sleeps), func(context.Context) error { calls++; return e })
		if calls != 1 || err != e {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	}
}

func TestRetryCapsDelay(t *testing.T) {
	var sleeps []time.Duration
	p := testPolicy(&sleeps)
	p.MaxAttempts = 8
	_ = Retry(context.Background(), p, func(context.Context) error { return errx.NewUnavailable("x.down", "down") })
	for _, d := range sleeps {
		if d > p.Max {
			t.Fatalf("delay %v over cap", d)
		}
	}
	if sleeps[len(sleeps)-1] != p.Max {
		t.Fatalf("last delay %v, want cap", sleeps[len(sleeps)-1])
	}
}

func TestRetryJitterIsFull(t *testing.T) {
	var sleeps []time.Duration
	p := testPolicy(&sleeps)
	p.Rand = func() float64 { return 0 }
	_ = Retry(context.Background(), p, func(context.Context) error { return errx.NewUnavailable("x.down", "down") })
	if len(sleeps) != 2 || sleeps[0] != 0 || sleeps[1] != 0 {
		t.Fatalf("full jitter must reach zero: %v", sleeps)
	}
}

func TestRetryHonoursRetryAfter(t *testing.T) {
	var sleeps []time.Duration
	calls := 0
	_ = Retry(context.Background(), testPolicy(&sleeps), func(context.Context) error {
		calls++
		if calls == 1 {
			return WithRetryAfter(errx.NewUnavailable("x.slow", "slow"), 1500*time.Millisecond)
		}
		return nil
	})
	if len(sleeps) != 1 || sleeps[0] != 1500*time.Millisecond {
		t.Fatalf("sleeps %v", sleeps)
	}
}

func TestRetryStopsWhenDeadlineTooNear(t *testing.T) {
	var sleeps []time.Duration
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	calls := 0
	err := Retry(ctx, testPolicy(&sleeps), func(context.Context) error {
		calls++
		return WithRetryAfter(errx.NewUnavailable("x.slow", "slow"), time.Minute)
	})
	if calls != 1 || len(sleeps) != 0 || err == nil {
		t.Fatalf("calls=%d sleeps=%v err=%v", calls, sleeps, err)
	}
}

func TestRetryStopsOnCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	err := Retry(ctx, DefaultPolicy(), func(context.Context) error { calls++; return nil })
	if calls != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestRetryReportsEachRetry(t *testing.T) {
	var sleeps []time.Duration
	p := testPolicy(&sleeps)
	var attempts []int
	p.OnRetry = func(attempt int, _ error, _ time.Duration) { attempts = append(attempts, attempt) }
	_ = Retry(context.Background(), p, func(context.Context) error { return errx.NewUnavailable("x.down", "down") })
	if len(attempts) != 2 || attempts[0] != 1 || attempts[1] != 2 {
		t.Fatalf("%v", attempts)
	}
}
