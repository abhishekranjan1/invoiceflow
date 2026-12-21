// Package otelx wires OpenTelemetry tracing, metrics and W3C propagation for a service.
package otelx

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// Config describes one service's telemetry. Callers fill it from their own settings.
type Config struct {
	Service  string
	Version  string
	Env      string
	Endpoint string // OTLP/HTTP base URL; empty means nothing is exported
}

// Setup installs the global tracer provider, meter provider and propagator, and returns a
// shutdown function that flushes. With no endpoint the providers still create real span
// ids (so logs carry trace ids) but export nothing and never touch the network.
func Setup(ctx context.Context, c Config) (func(context.Context) error, error) {
	res, err := resource.New(ctx, resource.WithAttributes(
		semconv.ServiceName(c.Service),
		semconv.ServiceVersion(c.Version),
		semconv.DeploymentEnvironment(c.Env),
	))
	if err != nil {
		return nil, err
	}
	tOpts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res), sdktrace.WithSpanProcessor(BaggageSpanProcessor())}
	var mOpts = []sdkmetric.Option{sdkmetric.WithResource(res)}
	if c.Endpoint != "" {
		te, err := otlptracehttp.New(ctx, otlptracehttp.WithEndpointURL(signalURL(c.Endpoint, "traces")))
		if err != nil {
			return nil, err
		}
		me, err := otlpmetrichttp.New(ctx, otlpmetrichttp.WithEndpointURL(signalURL(c.Endpoint, "metrics")))
		if err != nil {
			return nil, err
		}
		tOpts = append(tOpts, sdktrace.WithBatcher(te))
		mOpts = append(mOpts, sdkmetric.WithReader(sdkmetric.NewPeriodicReader(me, sdkmetric.WithInterval(15*time.Second))))
	}
	tp := sdktrace.NewTracerProvider(tOpts...)
	mp := sdkmetric.NewMeterProvider(mOpts...)
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagator)
	return func(ctx context.Context) error {
		return errors.Join(tp.Shutdown(ctx), mp.Shutdown(ctx))
	}, nil
}

// signalURL turns the OTLP/HTTP base URL (what OTEL_EXPORTER_OTLP_ENDPOINT holds) into the full
// URL of one signal: WithEndpointURL uses the path exactly as given, so without this every export
// would go to "/" and the collector would answer 404.
func signalURL(base, signal string) string {
	return strings.TrimRight(base, "/") + "/v1/" + signal
}
