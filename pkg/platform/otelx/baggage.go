package otelx

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

const (
	maxBaggageMembers = 8
	maxBaggageBytes   = 512
)

// AllowedBaggageKeys is the documented allow-list; anything else is dropped. Baggage is
// context for searching traces, never an input to authorization.
var AllowedBaggageKeys = []string{"tenant.id", "user.id", "request.id", "correlation.id", "feature.flag.set"}

func allowed(key string) bool {
	for _, k := range AllowedBaggageKeys {
		if k == key {
			return true
		}
	}
	return false
}

// SanitizeBaggage returns ctx with only allow-listed members. Baggage over 8 members or
// 512 bytes is refused whole (emptied) rather than trimmed, so a hostile caller cannot
// choose which members survive.
func SanitizeBaggage(ctx context.Context) context.Context {
	in := baggage.FromContext(ctx)
	if in.Len() == 0 {
		return ctx
	}
	var keep []baggage.Member
	for _, m := range in.Members() {
		if allowed(m.Key()) {
			keep = append(keep, m)
		}
	}
	out, err := baggage.New(keep...)
	if err != nil || out.Len() > maxBaggageMembers || len(out.String()) > maxBaggageBytes {
		out = baggage.Baggage{}
	}
	return baggage.ContextWithBaggage(ctx, out)
}

type baggageProcessor struct{}

// BaggageSpanProcessor copies allow-listed baggage members onto each span as attributes
// at span start, so traces can be searched by tenant or user.
func BaggageSpanProcessor() sdktrace.SpanProcessor { return baggageProcessor{} }

func (baggageProcessor) OnStart(ctx context.Context, s sdktrace.ReadWriteSpan) {
	for _, m := range baggage.FromContext(ctx).Members() {
		if allowed(m.Key()) {
			s.SetAttributes(attribute.String(m.Key(), m.Value()))
		}
	}
}
func (baggageProcessor) OnEnd(sdktrace.ReadOnlySpan)      {}
func (baggageProcessor) Shutdown(context.Context) error   { return nil }
func (baggageProcessor) ForceFlush(context.Context) error { return nil }
