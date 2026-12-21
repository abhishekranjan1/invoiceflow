// Package resilience holds the retry, circuit breaker and bulkhead rules every client shares.
package resilience

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// Policy bounds the retries of one call. Zero Sleep, Rand and OnRetry use the real ones.
type Policy struct {
	MaxAttempts int           // total tries, including the first
	Base        time.Duration // first backoff ceiling; doubles each retry
	Max         time.Duration // ceiling for any single delay
	// Sleep waits for d or until ctx ends; tests replace it so they do not wait.
	Sleep func(ctx context.Context, d time.Duration) error
	// Rand returns a number in [0,1) used for full jitter; tests replace it.
	Rand func() float64
	// OnRetry is called before each wait, for a metric or a log line.
	OnRetry func(attempt int, err error, delay time.Duration)
}

// DefaultPolicy is the design rule: 3 attempts, base 100 ms, cap 2 s, full jitter.
func DefaultPolicy() Policy {
	return Policy{MaxAttempts: 3, Base: 100 * time.Millisecond, Max: 2 * time.Second}
}

// retryAfterError carries a delay the server asked for (Retry-After).
type retryAfterError struct {
	err   error
	delay time.Duration
}

func (e *retryAfterError) Error() string { return e.err.Error() }
func (e *retryAfterError) Unwrap() error { return e.err }

// WithRetryAfter marks err as one the server wants retried no sooner than delay.
func WithRetryAfter(err error, delay time.Duration) error {
	return &retryAfterError{err: err, delay: delay}
}

// RetryAfter returns the delay carried by err, if any.
func RetryAfter(err error) (time.Duration, bool) {
	var ra *retryAfterError
	if errors.As(err, &ra) {
		return ra.delay, true
	}
	return 0, false
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Retry runs fn, retrying only errors that errx.IsRetryable accepts. The wait is a full-jitter
// exponential delay, raised to the server's Retry-After when it asks for more. It stops, and
// returns the last error, when attempts run out or the next wait would pass ctx's deadline.
func Retry(ctx context.Context, p Policy, fn func(ctx context.Context) error) error {
	if p.MaxAttempts < 1 {
		p.MaxAttempts = 1
	}
	if p.Sleep == nil {
		p.Sleep = sleepCtx
	}
	if p.Rand == nil {
		p.Rand = rand.Float64
	}
	var err error
	for attempt := 1; attempt <= p.MaxAttempts; attempt++ {
		if cerr := ctx.Err(); cerr != nil {
			return cerr
		}
		if err = fn(ctx); err == nil || !errx.IsRetryable(err) || attempt == p.MaxAttempts {
			return err
		}
		ceiling := p.Base << (attempt - 1)
		if ceiling > p.Max || ceiling <= 0 {
			ceiling = p.Max
		}
		delay := time.Duration(p.Rand() * float64(ceiling))
		if ra, ok := RetryAfter(err); ok && ra > delay {
			delay = ra
		}
		// A retry must never outlive the caller's own deadline.
		if dl, ok := ctx.Deadline(); ok && time.Now().Add(delay).After(dl) {
			return err
		}
		slog.WarnContext(ctx, "retrying call", "attempt", attempt, "max_attempts", p.MaxAttempts, "delay", delay, "error", err)
		if p.OnRetry != nil {
			p.OnRetry(attempt, err, delay)
		}
		if serr := p.Sleep(ctx, delay); serr != nil {
			return err
		}
	}
	return err
}
