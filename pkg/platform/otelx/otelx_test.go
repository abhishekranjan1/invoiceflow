package otelx

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/baggage"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

func bag(t *testing.T, kv ...string) context.Context {
	t.Helper()
	var ms []baggage.Member
	for i := 0; i < len(kv); i += 2 {
		m, err := baggage.NewMemberRaw(kv[i], kv[i+1])
		if err != nil {
			t.Fatal(err)
		}
		ms = append(ms, m)
	}
	b, err := baggage.New(ms...)
	if err != nil {
		t.Fatal(err)
	}
	return baggage.ContextWithBaggage(context.Background(), b)
}

func recorder() (*sdktrace.TracerProvider, *tracetest.SpanRecorder) {
	rec := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(BaggageSpanProcessor()), sdktrace.WithSpanProcessor(rec))
	return tp, rec
}

func TestAllowedKeys(t *testing.T) {
	want := []string{"tenant.id", "user.id", "request.id", "correlation.id", "feature.flag.set"}
	if strings.Join(AllowedBaggageKeys, ",") != strings.Join(want, ",") {
		t.Errorf("AllowedBaggageKeys = %v", AllowedBaggageKeys)
	}
}

func TestSanitizeDropsUnknownKeys(t *testing.T) {
	ctx := SanitizeBaggage(bag(t, "tenant.id", "t1", "evil", "x", "user.id", "u1"))
	b := baggage.FromContext(ctx)
	if b.Len() != 2 || b.Member("tenant.id").Value() != "t1" || b.Member("user.id").Value() != "u1" || b.Member("evil").Key() != "" {
		t.Errorf("got %s", b)
	}
}

func TestSanitizeLimits(t *testing.T) {
	// Nine members, all allowed keys are only five, so exceed with the size rule and the count rule separately.
	big := bag(t, "tenant.id", strings.Repeat("a", 600))
	if baggage.FromContext(SanitizeBaggage(big)).Len() != 0 {
		t.Error("over 512 bytes must be refused")
	}
	ok := bag(t, "tenant.id", strings.Repeat("a", 100))
	if baggage.FromContext(SanitizeBaggage(ok)).Len() != 1 {
		t.Error("small baggage must be kept")
	}
}

func TestSanitizeCountLimit(t *testing.T) {
	old := AllowedBaggageKeys
	defer func() { AllowedBaggageKeys = old }()
	AllowedBaggageKeys = []string{"a", "b", "c", "d", "e", "f", "g", "h", "i"}
	ctx := bag(t, "a", "1", "b", "1", "c", "1", "d", "1", "e", "1", "f", "1", "g", "1", "h", "1", "i", "1")
	if baggage.FromContext(SanitizeBaggage(ctx)).Len() != 0 {
		t.Error("more than 8 members must be refused")
	}
}

func TestSanitizeNoBaggage(t *testing.T) {
	if baggage.FromContext(SanitizeBaggage(context.Background())).Len() != 0 {
		t.Error("expected empty")
	}
}

func TestSpanProcessorCopiesBaggage(t *testing.T) {
	tp, rec := recorder()
	ctx := bag(t, "tenant.id", "t1", "user.id", "u1", "evil", "x")
	_, sp := tp.Tracer("t").Start(ctx, "op")
	sp.End()
	spans := rec.Ended()
	if len(spans) != 1 {
		t.Fatalf("spans = %d", len(spans))
	}
	got := map[string]string{}
	for _, a := range spans[0].Attributes() {
		got[string(a.Key)] = a.Value.AsString()
	}
	if got["tenant.id"] != "t1" || got["user.id"] != "u1" {
		t.Errorf("attrs = %v", got)
	}
	if _, ok := got["evil"]; ok {
		t.Error("non-allow-listed key copied")
	}
	_ = attribute.Key("")
}

func TestInjectExtractRoundTrip(t *testing.T) {
	tp, _ := recorder()
	ctx, sp := tp.Tracer("t").Start(bag(t, "tenant.id", "t1", "evil", "x"), "op")
	defer sp.End()
	carrier := map[string]string{}
	Inject(ctx, carrier)
	if carrier["traceparent"] == "" || carrier["baggage"] == "" {
		t.Fatalf("carrier = %v", carrier)
	}
	out := Extract(context.Background(), carrier)
	if TraceID(out) != TraceID(ctx) || TraceID(out) == "" {
		t.Errorf("trace id %q != %q", TraceID(out), TraceID(ctx))
	}
	b := baggage.FromContext(out)
	if b.Member("tenant.id").Value() != "t1" {
		t.Errorf("tenant lost: %s", b)
	}
	if b.Member("evil").Key() != "" {
		t.Error("unknown key survived Extract")
	}
}

func TestTraceIDEmptyWithoutSpan(t *testing.T) {
	if TraceID(context.Background()) != "" {
		t.Error("want empty")
	}
}

func TestSetupNoEndpointIsLocalOnly(t *testing.T) {
	shutdown, err := Setup(context.Background(), Config{Service: "svc", Version: "v", Env: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if err := shutdown(context.Background()); err != nil {
		t.Errorf("shutdown: %v", err)
	}
}

func TestSignalURLAddsTheSignalPath(t *testing.T) {
	cases := map[string]string{
		"http://otel-collector:4318":     "http://otel-collector:4318/v1/traces",
		"http://otel-collector:4318/":    "http://otel-collector:4318/v1/traces",
		"https://collector.example/otlp": "https://collector.example/otlp/v1/traces",
	}
	for base, want := range cases {
		if got := signalURL(base, "traces"); got != want {
			t.Errorf("signalURL(%q) = %q, want %q", base, got, want)
		}
	}
	if got := signalURL("http://c:4318", "metrics"); got != "http://c:4318/v1/metrics" {
		t.Errorf("metrics URL = %q", got)
	}
}
