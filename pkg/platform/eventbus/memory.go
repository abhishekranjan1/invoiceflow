package eventbus

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// DefaultMaxDeliver is the number of delivery attempts before a message is dead-lettered.
const DefaultMaxDeliver = 5

// DefaultBackoff mirrors the JetStream consumer backoff; the delay before attempt n+1 is Backoff[n-1]
// (the last value repeats).
var DefaultBackoff = []time.Duration{time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}

// DeadLetter is a message the bus gave up on.
type DeadLetter struct {
	Durable  string
	Envelope Envelope
	Attempts int
	Err      error
	Terminal bool
}

// MemoryOption configures a MemoryBus.
type MemoryOption func(*MemoryBus)

// WithMaxDeliver sets the delivery attempts (values below 1 are ignored).
func WithMaxDeliver(n int) MemoryOption {
	return func(b *MemoryBus) {
		if n > 0 {
			b.maxDeliver = n
		}
	}
}

// WithBackoff sets the delay between attempts. Pass nothing (or zero durations) for tests.
func WithBackoff(d ...time.Duration) MemoryOption { return func(b *MemoryBus) { b.backoff = d } }

type subscription struct {
	pattern string
	durable string
	handler Handler
	ctx     context.Context

	mu      sync.Mutex
	queue   []Envelope
	running bool
}

// MemoryBus is an in-process Publisher and Subscriber with at-least-once redelivery and dead
// letters, so every consumer can be tested without NATS.
type MemoryBus struct {
	maxDeliver int
	backoff    []time.Duration

	mu       sync.Mutex
	subs     []*subscription
	dead     []DeadLetter
	pending  int
	waiters  []chan struct{}
	closed   bool
	closedCh chan struct{}
}

// NewMemoryBus returns a bus with MaxDeliver 5 and the default backoff.
func NewMemoryBus(opts ...MemoryOption) *MemoryBus {
	b := &MemoryBus{maxDeliver: DefaultMaxDeliver, backoff: DefaultBackoff, closedCh: make(chan struct{})}
	for _, o := range opts {
		o(b)
	}
	return b
}

var (
	_ Publisher  = (*MemoryBus)(nil)
	_ Subscriber = (*MemoryBus)(nil)
)

// SubjectMatches reports whether subject matches a NATS-style pattern.
func SubjectMatches(pattern, subject string) bool {
	p, s := strings.Split(pattern, "."), strings.Split(subject, ".")
	for i, tok := range p {
		if tok == ">" {
			return i == len(p)-1 && len(s) > i
		}
		if i >= len(s) || (tok != "*" && tok != s[i]) {
			return false
		}
	}
	return len(p) == len(s)
}

func validPattern(p string) bool {
	toks := strings.Split(p, ".")
	for i, t := range toks {
		if t == "" || (t == ">" && i != len(toks)-1) {
			return false
		}
		if t != "*" && t != ">" && strings.ContainsAny(t, "*>") {
			return false
		}
	}
	return true
}

// Subscribe registers a durable consumer. A durable name may be used once per bus.
func (b *MemoryBus) Subscribe(ctx context.Context, subject, durable string, h Handler) error {
	if durable == "" || h == nil || !validPattern(subject) {
		return errx.NewInvalid("subscription_invalid", "subscription needs a valid subject, a durable name and a handler")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return errx.NewUnavailable("bus_closed", "event bus is closed")
	}
	for _, s := range b.subs {
		if s.durable == durable {
			return errx.NewConflict("durable_exists", "durable consumer already exists: "+durable)
		}
	}
	b.subs = append(b.subs, &subscription{pattern: subject, durable: durable, handler: h, ctx: ctx})
	return nil
}

// Publish queues env for every matching subscriber and returns at once; delivery is asynchronous.
func (b *MemoryBus) Publish(ctx context.Context, env Envelope) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := env.Validate(); err != nil {
		return err
	}
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errx.NewUnavailable("bus_closed", "event bus is closed")
	}
	var targets []*subscription
	for _, s := range b.subs {
		if SubjectMatches(s.pattern, env.Subject) {
			targets = append(targets, s)
		}
	}
	b.pending += len(targets)
	b.mu.Unlock()

	for _, s := range targets {
		c := env
		c.Data = append([]byte(nil), env.Data...)
		s.mu.Lock()
		s.queue = append(s.queue, c)
		start := !s.running
		s.running = true
		s.mu.Unlock()
		if start {
			go b.work(s)
		}
	}
	return nil
}

// work delivers one subscription's messages in order.
func (b *MemoryBus) work(s *subscription) {
	for {
		s.mu.Lock()
		if len(s.queue) == 0 {
			s.running = false
			s.mu.Unlock()
			return
		}
		env := s.queue[0]
		s.queue = s.queue[1:]
		s.mu.Unlock()
		b.deliver(s, env)
		b.done()
	}
}

func (b *MemoryBus) deliver(s *subscription, env Envelope) {
	var err error
	for attempt := 1; ; attempt++ {
		if s.ctx.Err() != nil {
			return // subscription cancelled: drop
		}
		err = safeCall(s.handler, Context(s.ctx, env), env)
		if err == nil {
			return
		}
		terminal := errors.Is(err, ErrTerminal)
		if terminal || attempt >= b.maxDeliver {
			b.mu.Lock()
			b.dead = append(b.dead, DeadLetter{Durable: s.durable, Envelope: env, Attempts: attempt, Err: err, Terminal: terminal})
			b.mu.Unlock()
			return
		}
		if !b.sleep(s.ctx, b.delay(attempt)) {
			return
		}
	}
}

func (b *MemoryBus) delay(attempt int) time.Duration {
	if len(b.backoff) == 0 {
		return 0
	}
	if attempt > len(b.backoff) {
		return b.backoff[len(b.backoff)-1]
	}
	return b.backoff[attempt-1]
}

func (b *MemoryBus) sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	case <-b.closedCh:
		return false
	}
}

func safeCall(h Handler, ctx context.Context, env Envelope) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("eventbus: handler panic: %v", r)
		}
	}()
	return h(ctx, env)
}

func (b *MemoryBus) done() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.pending--
	if b.pending == 0 {
		for _, w := range b.waiters {
			close(w)
		}
		b.waiters = nil
	}
}

// Drain blocks until every queued message has been delivered, retried to exhaustion or
// dead-lettered, or ctx ends (then it returns ctx's error). Messages published by handlers
// while draining are waited for too.
func (b *MemoryBus) Drain(ctx context.Context) error {
	b.mu.Lock()
	if b.pending == 0 {
		b.mu.Unlock()
		return nil
	}
	w := make(chan struct{})
	b.waiters = append(b.waiters, w)
	b.mu.Unlock()
	select {
	case <-w:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Wait is Drain under another name, kept for readability in tests.
func (b *MemoryBus) Wait(ctx context.Context) error { return b.Drain(ctx) }

// DeadLetters returns a copy of the messages the bus gave up on.
func (b *MemoryBus) DeadLetters() []DeadLetter {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]DeadLetter(nil), b.dead...)
}

// Close stops redelivery waits and rejects new publishes and subscriptions.
func (b *MemoryBus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.closed {
		b.closed = true
		close(b.closedCh)
	}
}
