package otelx

import (
	"context"
	"sync"
	"sync/atomic"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// meterName is the instrumentation scope of the business metrics.
const meterName = "invoiceflow"

// Metrics is a small helper over one meter: counters by name (instruments cached) and
// observable gauges. Setup installs the global meter provider; the global meter hands over to
// it even when instruments are made before Setup runs.
type Metrics struct {
	meter    metric.Meter
	mu       sync.Mutex
	counters map[string]metric.Int64Counter
}

// NewMetrics wraps a meter.
func NewMetrics(m metric.Meter) *Metrics {
	return &Metrics{meter: m, counters: map[string]metric.Int64Counter{}}
}

// GlobalMetrics wraps the global meter provider.
func GlobalMetrics() *Metrics { return NewMetrics(otel.Meter(meterName)) }

func (m *Metrics) counter(name string) (metric.Int64Counter, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.counters[name]; ok {
		return c, nil
	}
	c, err := m.meter.Int64Counter(name)
	if err != nil {
		return nil, err
	}
	m.counters[name] = c
	return c, nil
}

// Inc adds one to the named counter with the given labels. Telemetry never fails the caller:
// an instrument error drops the increment.
func (m *Metrics) Inc(name string, labels map[string]string) {
	c, err := m.counter(name)
	if err != nil {
		return
	}
	attrs := make([]attribute.KeyValue, 0, len(labels))
	for k, v := range labels {
		attrs = append(attrs, attribute.String(k, v))
	}
	c.Add(context.Background(), 1, metric.WithAttributes(attrs...))
}

// Gauge registers an observable gauge. On each collection read is called; when it returns
// false nothing is reported for that collection.
func (m *Metrics) Gauge(name string, read func(ctx context.Context) (int64, bool)) error {
	_, err := m.meter.Int64ObservableGauge(name, metric.WithInt64Callback(func(ctx context.Context, o metric.Int64Observer) error {
		if v, ok := read(ctx); ok {
			o.Observe(v)
		}
		return nil
	}))
	return err
}

// GaugeSetter registers an observable gauge and returns the function that sets its value;
// each collection reports the last value set (for example the outbox relay's pending count).
func (m *Metrics) GaugeSetter(name string) (func(int), error) {
	var last atomic.Int64
	err := m.Gauge(name, func(context.Context) (int64, bool) { return last.Load(), true })
	if err != nil {
		return nil, err
	}
	return func(n int) { last.Store(int64(n)) }, nil
}
