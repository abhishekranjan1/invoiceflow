package nats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
)

// Config is the connection setting, loaded with the config package.
type Config struct {
	URL  string `env:"NATS_URL" required:"true"`
	Name string `env:"NATS_CLIENT_NAME" default:"invoiceflow"`
}

// Connect opens the connection with unlimited reconnects (also for the first connect), builds
// the JetStream handle and drains the connection when ctx ends. The caller owns ctx's lifetime.
func Connect(ctx context.Context, cfg Config) (*natsgo.Conn, jetstream.JetStream, error) {
	nc, err := natsgo.Connect(cfg.URL,
		natsgo.Name(cfg.Name),
		natsgo.RetryOnFailedConnect(true),
		natsgo.MaxReconnects(-1),
		natsgo.ReconnectWait(time.Second),
		natsgo.DisconnectErrHandler(func(_ *natsgo.Conn, err error) {
			slog.Warn("nats disconnected", "error", err)
		}),
		natsgo.ReconnectHandler(func(c *natsgo.Conn) { slog.Info("nats reconnected", "url", c.ConnectedUrl()) }),
	)
	if err != nil {
		return nil, nil, fmt.Errorf("nats: connect: %w", err)
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, nil, fmt.Errorf("nats: jetstream: %w", err)
	}
	go func() {
		<-ctx.Done()
		if err := nc.Drain(); err != nil {
			nc.Close()
		}
	}()
	return nc, js, nil
}

// publishJS is the part of JetStream the publisher needs.
type publishJS interface {
	PublishMsg(ctx context.Context, msg *natsgo.Msg, opts ...jetstream.PublishOpt) (*jetstream.PubAck, error)
}

// Bus implements eventbus.Publisher and eventbus.Subscriber over JetStream.
type Bus struct {
	js  jetstream.JetStream
	pub publishJS
	log *slog.Logger
}

var (
	_ eventbus.Publisher  = (*Bus)(nil)
	_ eventbus.Subscriber = (*Bus)(nil)
)

// New returns a Bus. Call EnsureStreams first (a service start-up step).
func New(js jetstream.JetStream) *Bus { return &Bus{js: js, pub: js, log: slog.Default()} }

// Message builds the broker message for env: the envelope JSON on env.Subject, with the
// envelope id as Nats-Msg-Id so a retried publish is dropped by the broker.
func Message(env eventbus.Envelope) (*natsgo.Msg, error) {
	body, err := json.Marshal(env)
	if err != nil {
		return nil, errx.NewInvalid("event_invalid", "event cannot be marshalled").WithCause(err)
	}
	m := natsgo.NewMsg(env.Subject)
	m.Data = body
	m.Header.Set(jetstream.MsgIDHeader, env.ID)
	return m, nil
}

// Publish implements eventbus.Publisher and returns after the JetStream acknowledgement.
func (b *Bus) Publish(ctx context.Context, env eventbus.Envelope) error {
	if err := env.Validate(); err != nil {
		return err
	}
	m, err := Message(env)
	if err != nil {
		return err
	}
	if _, err := b.pub.PublishMsg(ctx, m); err != nil {
		return errx.NewUnavailable("event_publish_failed", "event bus did not accept the event").WithCause(err)
	}
	return nil
}

// Subscribe implements eventbus.Subscriber with a durable pull consumer on the stream that owns
// subject. It returns once the consumer runs; the subscription ends when ctx ends.
func (b *Bus) Subscribe(ctx context.Context, subject, durable string, h eventbus.Handler) error {
	if subject == "" || durable == "" || h == nil {
		return errx.NewInvalid("subscription_invalid", "subscription needs a subject, a durable name and a handler")
	}
	stream, ok := StreamForSubject(subject)
	if !ok {
		return errx.NewInvalid("subscription_invalid", "no stream stores subject "+subject)
	}
	cfg := ConsumerConfig(durable, subject)
	cons, err := b.js.CreateOrUpdateConsumer(ctx, stream, cfg)
	if err != nil {
		return fmt.Errorf("nats: consumer %s on %s: %w", durable, stream, err)
	}
	d := &delivery{ctx: ctx, pub: b.pub, durable: durable, handler: h, cfg: cfg, log: b.log}
	cc, err := cons.Consume(func(m jetstream.Msg) { d.handle(m) })
	if err != nil {
		return fmt.Errorf("nats: consume %s: %w", durable, err)
	}
	go func() {
		<-ctx.Done()
		cc.Stop()
	}()
	return nil
}

// delivery decides what to tell the broker about one message.
type delivery struct {
	ctx     context.Context
	pub     publishJS
	durable string
	handler eventbus.Handler
	cfg     jetstream.ConsumerConfig
	log     *slog.Logger
}

// toUint64 converts a count that is never meant to be negative; a negative value becomes 0.
func toUint64(n int) uint64 {
	if n < 0 {
		return 0
	}
	return uint64(n)
}

// backoffFor is the redelivery delay after delivery number n failed.
func backoffFor(bo []time.Duration, n uint64) time.Duration {
	if len(bo) == 0 || n == 0 {
		return 0
	}
	if n > toUint64(len(bo)) {
		return bo[len(bo)-1]
	}
	return bo[n-1]
}

// handle runs the handler and acknowledges: Ack on success; Nak with the backoff on error;
// copy to dlq.<subject> and Term on ErrTerminal, on an undecodable message, or when the
// delivery count reaches MaxDeliver.
func (d *delivery) handle(m jetstream.Msg) {
	var delivered uint64 = 1
	if md, err := m.Metadata(); err == nil {
		delivered = md.NumDelivered
	}
	var env eventbus.Envelope
	if err := json.Unmarshal(m.Data(), &env); err != nil {
		d.deadLetter(m, env, delivered, fmt.Errorf("decode envelope: %w", err))
		return
	}
	err := safeCall(d.handler, eventbus.Context(d.ctx, env), env)
	switch {
	case err == nil:
		if aerr := m.Ack(); aerr != nil {
			d.log.Warn("nats ack failed", "durable", d.durable, "event_id", env.ID, "error", aerr)
		}
	case errors.Is(err, eventbus.ErrTerminal), delivered >= toUint64(d.cfg.MaxDeliver):
		d.deadLetter(m, env, delivered, err)
	default:
		delay := backoffFor(d.cfg.BackOff, delivered)
		d.log.Warn("event handler failed, will retry", "durable", d.durable, "event_id", env.ID,
			"attempt", delivered, "delay", delay, "error", err)
		if nerr := m.NakWithDelay(delay); nerr != nil {
			d.log.Warn("nats nak failed", "durable", d.durable, "event_id", env.ID, "error", nerr)
		}
	}
}

// deadLetter copies the message to dlq.<subject> and terminates it. If the copy cannot be
// stored the message is nak'd instead, so it is never lost.
func (d *delivery) deadLetter(m jetstream.Msg, env eventbus.Envelope, delivered uint64, cause error) {
	subject := env.Subject
	if subject == "" {
		subject = m.Subject()
	}
	dm := natsgo.NewMsg(DLQSubject(subject))
	dm.Data = m.Data()
	dm.Header.Set("X-Original-Subject", subject)
	dm.Header.Set("X-Durable", d.durable)
	dm.Header.Set("X-Deliveries", strconv.FormatUint(delivered, 10))
	dm.Header.Set("X-Error", cause.Error())
	id := env.ID
	if id == "" {
		id = strconv.FormatUint(delivered, 10) + "-" + m.Subject()
	}
	dm.Header.Set(jetstream.MsgIDHeader, id+":"+d.durable)
	if _, err := d.pub.PublishMsg(d.ctx, dm); err != nil {
		d.log.Error("dead-letter publish failed, keeping the message", "durable", d.durable, "event_id", env.ID, "error", err)
		_ = m.NakWithDelay(backoffFor(d.cfg.BackOff, delivered))
		return
	}
	d.log.Error("event dead-lettered", "durable", d.durable, "event_id", env.ID, "attempts", delivered, "error", cause)
	if err := m.Term(); err != nil {
		d.log.Warn("nats term failed", "durable", d.durable, "event_id", env.ID, "error", err)
	}
}

func safeCall(h eventbus.Handler, ctx context.Context, env eventbus.Envelope) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("eventbus: handler panic: %v", r)
		}
	}()
	return h(ctx, env)
}
