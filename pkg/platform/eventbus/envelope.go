// Package eventbus defines the event envelope, the publish/subscribe contracts and an in-memory bus.
package eventbus

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/oklog/ulid/v2"
	"go.opentelemetry.io/otel/baggage"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

// SpecVersion is the CloudEvents version every envelope carries.
const SpecVersion = "1.0"

// ContentType is the only payload type events use.
const ContentType = "application/json"

// BaggageCorrelationID is the allow-listed baggage key that carries the correlation id.
const BaggageCorrelationID = "correlation.id"

// ErrTerminal is wrapped by a handler to say "do not retry": the bus sends the message
// straight to the dead letters.
var ErrTerminal = errors.New("eventbus: terminal failure")

// Envelope is a CloudEvents 1.0 structured-mode event plus the W3C trace extension attributes.
type Envelope struct {
	ID              string          `json:"id"`
	Source          string          `json:"source"`
	SpecVersion     string          `json:"specversion"`
	Type            string          `json:"type"`
	Subject         string          `json:"subject"`
	Time            time.Time       `json:"time"`
	DataContentType string          `json:"datacontenttype"`
	Data            json.RawMessage `json:"data"`
	Traceparent     string          `json:"traceparent,omitempty"`
	Baggage         string          `json:"baggage,omitempty"`
}

// NewEnvelope builds an envelope. data is marshalled to JSON unless it is already a
// json.RawMessage or []byte. A nil clock means the system clock. The trace context and the
// sanitized baggage (plus the correlation id from reqctx) are copied from ctx.
func NewEnvelope(ctx context.Context, clk clock.Clock, eventType, source, subject string, data any) (Envelope, error) {
	if clk == nil {
		clk = clock.System{}
	}
	var raw json.RawMessage
	switch d := data.(type) {
	case nil:
		raw = json.RawMessage("null")
	case json.RawMessage:
		raw = append(json.RawMessage(nil), d...)
	case []byte:
		raw = append(json.RawMessage(nil), d...)
	default:
		b, err := json.Marshal(d)
		if err != nil {
			return Envelope{}, errx.NewInvalid("event_data_invalid", "event data cannot be marshalled to JSON").WithCause(err)
		}
		raw = b
	}
	if !json.Valid(raw) {
		return Envelope{}, errx.NewInvalid("event_data_invalid", "event data is not valid JSON")
	}

	// Carry the correlation id as baggage so it survives the broker hop.
	ctx = otelx.SanitizeBaggage(ctx)
	if id := reqctx.CorrelationID(ctx); id != "" {
		bag := baggage.FromContext(ctx)
		if m, err := baggage.NewMember(BaggageCorrelationID, id); err == nil {
			if bag, err = bag.SetMember(m); err == nil {
				ctx = baggage.ContextWithBaggage(ctx, bag)
			}
		}
	}
	carrier := map[string]string{}
	otelx.Inject(ctx, carrier)

	return Envelope{
		ID:              ulid.Make().String(),
		Source:          source,
		SpecVersion:     SpecVersion,
		Type:            eventType,
		Subject:         subject,
		Time:            clk.Now().UTC(),
		DataContentType: ContentType,
		Data:            raw,
		Traceparent:     carrier["traceparent"],
		Baggage:         carrier["baggage"],
	}, nil
}

// Context restores the trace context, the sanitized baggage and the correlation id from env.
func Context(ctx context.Context, env Envelope) context.Context {
	carrier := map[string]string{}
	if env.Traceparent != "" {
		carrier["traceparent"] = env.Traceparent
	}
	if env.Baggage != "" {
		carrier["baggage"] = env.Baggage
	}
	ctx = otelx.Extract(ctx, carrier)
	if m := baggage.FromContext(ctx).Member(BaggageCorrelationID); m.Key() != "" {
		ctx = reqctx.WithCorrelationID(ctx, m.Value())
	}
	return ctx
}

// Validate reports the first missing or wrong required attribute.
func (e Envelope) Validate() error {
	switch {
	case e.ID == "":
		return errx.NewInvalid("event_invalid", "event id is required")
	case e.Type == "":
		return errx.NewInvalid("event_invalid", "event type is required")
	case e.Source == "":
		return errx.NewInvalid("event_invalid", "event source is required")
	case e.Subject == "":
		return errx.NewInvalid("event_invalid", "event subject is required")
	case e.SpecVersion != SpecVersion:
		return errx.NewInvalid("event_invalid", "unsupported specversion")
	case !json.Valid(e.Data):
		return errx.NewInvalid("event_invalid", "event data is not valid JSON")
	}
	return nil
}
