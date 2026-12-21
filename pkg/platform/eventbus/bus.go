package eventbus

import "context"

// Handler processes one event. ctx already carries the restored trace context, baggage and
// correlation id. Return nil to acknowledge, an error to ask for redelivery, or an error
// wrapping ErrTerminal to send the message straight to the dead letters.
type Handler func(ctx context.Context, env Envelope) error

// Publisher sends an event. It returns once the bus has accepted it.
type Publisher interface {
	Publish(ctx context.Context, env Envelope) error
}

// Subscriber registers a durable consumer. subject may use NATS wildcards (a.* one token,
// a.> the whole tail). The subscription ends when ctx is cancelled.
type Subscriber interface {
	Subscribe(ctx context.Context, subject, durable string, h Handler) error
}
