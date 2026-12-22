package outbox

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

// Relay defaults.
const (
	DefaultBatchSize    = 50
	DefaultPollInterval = time.Second
	DefaultBackoffBase  = time.Second
	DefaultBackoffMax   = 30 * time.Second
)

// TxRunner runs fn in one transaction; *db.TxManager satisfies it. Without one the relay calls
// the store directly (the in-memory store needs no transaction).
type TxRunner interface {
	WithTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Option configures a Relay.
type Option func(*Relay)

// WithBatchSize sets how many rows one poll takes (values below 1 are ignored).
func WithBatchSize(n int) Option {
	return func(r *Relay) {
		if n > 0 {
			r.batch = n
		}
	}
}

// WithPollInterval sets the wait when nothing is pending.
func WithPollInterval(d time.Duration) Option {
	return func(r *Relay) {
		if d > 0 {
			r.poll = d
		}
	}
}

// WithBackoff sets the exponential delay after a failure: base, doubling, capped at max.
func WithBackoff(base, max time.Duration) Option {
	return func(r *Relay) {
		if base > 0 && max >= base {
			r.base, r.max = base, max
		}
	}
}

// WithSleep replaces the wait (tests). It must return ctx's error when ctx ends.
func WithSleep(f func(ctx context.Context, d time.Duration) error) Option {
	return func(r *Relay) { r.sleep = f }
}

// WithRand replaces the jitter source, a number in [0,1) (tests).
func WithRand(f func() float64) Option { return func(r *Relay) { r.rand = f } }

// WithTx makes every batch run in one transaction, which is what keeps FOR UPDATE SKIP LOCKED locks.
func WithTx(tx TxRunner) Option { return func(r *Relay) { r.tx = tx } }

// MetricPending is the name of the pending-rows gauge services register for the relay.
const MetricPending = "invoiceflow_outbox_pending"

// WithGauge sets the function that receives the pending count after each poll
// (the invoiceflow_outbox_pending metric).
func WithGauge(f func(pending int)) Option { return func(r *Relay) { r.gauge = f } }

// Relay publishes outbox rows to the bus in id order, at least once.
type Relay struct {
	store Store
	pub   eventbus.Publisher
	tx    TxRunner
	gauge func(int)
	sleep func(ctx context.Context, d time.Duration) error
	rand  func() float64

	batch     int
	poll      time.Duration
	base, max time.Duration
	log       *slog.Logger
}

// NewRelay returns a relay that reads store and publishes through pub.
func NewRelay(store Store, pub eventbus.Publisher, opts ...Option) *Relay {
	r := &Relay{
		store: store, pub: pub, batch: DefaultBatchSize, poll: DefaultPollInterval,
		base: DefaultBackoffBase, max: DefaultBackoffMax, sleep: sleepCtx, rand: rand.Float64,
		log: slog.Default(),
	}
	for _, o := range opts {
		o(r)
	}
	return r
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

// Pending returns the number of unpublished rows, or 0 when the store cannot count or fails.
func (r *Relay) Pending(ctx context.Context) int {
	c, ok := r.store.(PendingCounter)
	if !ok {
		return 0
	}
	n, err := c.CountPending(ctx)
	if err != nil {
		return 0
	}
	return n
}

// RunOnce publishes one batch and returns how many rows were published. When a publish fails it
// records the attempt, stops the batch (later rows must not pass the failed one) and returns
// that error. Rows published before the failure stay published.
func (r *Relay) RunOnce(ctx context.Context) (int, error) {
	var published int
	var pubErr error
	work := func(ctx context.Context) error {
		published, pubErr = 0, nil
		rows, err := r.store.LockPending(ctx, r.batch)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := r.pub.Publish(ctx, row.Envelope); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				pubErr = err
				// Not returned: the failure record and the earlier marks must commit.
				return r.store.RecordFailure(ctx, row.ID, err)
			}
			if err := r.store.MarkPublished(ctx, row.ID); err != nil {
				return err // roll back; the event may be published again, which consumers tolerate
			}
			published++
		}
		return nil
	}
	var err error
	if r.tx != nil {
		err = r.tx.WithTx(ctx, work)
	} else {
		err = work(ctx)
	}
	if err != nil {
		return published, err
	}
	return published, pubErr
}

// delay is the full-jitter exponential wait after n consecutive failures (n >= 1).
func (r *Relay) delay(n int) time.Duration {
	ceiling := r.base
	for i := 1; i < n && ceiling < r.max; i++ {
		ceiling *= 2
	}
	if ceiling > r.max || ceiling <= 0 {
		ceiling = r.max
	}
	return time.Duration(r.rand() * float64(ceiling))
}

// Run polls until ctx ends and then returns nil. It never gives up: a failing row is retried
// with growing delays, and nothing behind it is published meanwhile.
func (r *Relay) Run(ctx context.Context) error {
	failures := 0
	for ctx.Err() == nil {
		n, err := r.RunOnce(ctx)
		if r.gauge != nil && ctx.Err() == nil {
			r.gauge(r.Pending(ctx))
		}
		if ctx.Err() != nil {
			break
		}
		var wait time.Duration
		switch {
		case err != nil:
			failures++
			wait = r.delay(failures)
			r.log.WarnContext(ctx, "outbox relay failed", "attempt", failures, "delay", wait, "error", err)
		case n > 0:
			failures = 0
			continue // more may be waiting
		default:
			failures = 0
			wait = r.poll
		}
		if err := r.sleep(ctx, wait); err != nil {
			break
		}
	}
	if err := ctx.Err(); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}
