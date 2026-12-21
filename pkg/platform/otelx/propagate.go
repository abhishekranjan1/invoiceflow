package otelx

import (
	"context"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// propagator is W3C trace context plus baggage; Setup installs the same one globally.
var propagator = propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})

// Inject writes traceparent, tracestate and baggage from ctx into carrier (event headers,
// CloudEvents extension attributes, NATS headers).
func Inject(ctx context.Context, carrier map[string]string) {
	propagator.Inject(ctx, propagation.MapCarrier(carrier))
}

// Extract reads the trace context and baggage from carrier. Baggage is sanitized because a
// carrier comes from outside this process.
func Extract(ctx context.Context, carrier map[string]string) context.Context {
	return SanitizeBaggage(propagator.Extract(ctx, propagation.MapCarrier(carrier)))
}

// TraceID returns the current span's trace id, or "" when there is none.
func TraceID(ctx context.Context) string {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		return sc.TraceID().String()
	}
	return ""
}
