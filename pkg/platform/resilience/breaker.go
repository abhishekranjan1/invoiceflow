package resilience

import (
	"errors"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/sony/gobreaker"
)

// BreakerConfig configures one breaker, which guards one downstream service.
type BreakerConfig struct {
	Name string
	// OpenFor is how long the breaker stays open before one probe is allowed; default 10 s.
	OpenFor time.Duration
	// OnStateChange lets a metric follow the state; it may be nil.
	OnStateChange func(name string, from, to gobreaker.State)
}

// Breaker stops calls to a downstream that keeps failing, so it can recover.
type Breaker struct {
	cb *gobreaker.CircuitBreaker
}

// NewBreaker builds a breaker that opens after more than 5 consecutive failures.
func NewBreaker(c BreakerConfig) *Breaker {
	if c.OpenFor <= 0 {
		c.OpenFor = 10 * time.Second
	}
	return &Breaker{cb: gobreaker.NewCircuitBreaker(gobreaker.Settings{
		Name:        c.Name,
		MaxRequests: 1, // one half-open probe
		Timeout:     c.OpenFor,
		ReadyToTrip: func(c gobreaker.Counts) bool { return c.ConsecutiveFailures > 5 },
		// A caller's own mistake (404, 422, 409...) says nothing about the downstream's health.
		IsSuccessful: func(err error) bool {
			if err == nil {
				return true
			}
			ae, ok := errx.As(err)
			if !ok {
				return false
			}
			switch ae.Kind {
			case errx.KindNotFound, errx.KindInvalid, errx.KindConflict, errx.KindUnauthenticated, errx.KindForbidden:
				return true
			}
			return false
		},
		OnStateChange: c.OnStateChange,
	})}
}

// Do runs fn unless the breaker is open, when it returns a "dependency.circuit_open" error.
func (b *Breaker) Do(fn func() error) error {
	_, err := b.cb.Execute(func() (any, error) { return nil, fn() })
	if errors.Is(err, gobreaker.ErrOpenState) || errors.Is(err, gobreaker.ErrTooManyRequests) {
		return errx.NewUnavailable("dependency.circuit_open", "A dependency is temporarily unavailable").WithCause(err)
	}
	return err
}

// State returns the current state (closed, half-open or open).
func (b *Breaker) State() gobreaker.State { return b.cb.State() }
