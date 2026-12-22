package otelx

import (
	"context"
	"sync/atomic"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func collect(t *testing.T, r *sdkmetric.ManualReader) map[string]metricdata.Metrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := r.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	out := map[string]metricdata.Metrics{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			out[m.Name] = m
		}
	}
	return out
}

func newTestMetrics() (*Metrics, *sdkmetric.ManualReader) {
	r := sdkmetric.NewManualReader()
	return NewMetrics(sdkmetric.NewMeterProvider(sdkmetric.WithReader(r)).Meter("test")), r
}

func TestCounterIncrementsPerLabelSet(t *testing.T) {
	m, r := newTestMetrics()
	m.Inc("things_total", map[string]string{"reason": "a"})
	m.Inc("things_total", map[string]string{"reason": "a"})
	m.Inc("things_total", map[string]string{"reason": "b"})
	m.Inc("plain_total", nil)

	got := collect(t, r)
	sum := got["things_total"].Data.(metricdata.Sum[int64])
	byReason := map[string]int64{}
	for _, dp := range sum.DataPoints {
		v, _ := dp.Attributes.Value(attribute.Key("reason"))
		byReason[v.AsString()] = dp.Value
	}
	if byReason["a"] != 2 || byReason["b"] != 1 || len(byReason) != 2 {
		t.Fatalf("by reason = %v, want a=2 b=1", byReason)
	}
	plain := got["plain_total"].Data.(metricdata.Sum[int64])
	if len(plain.DataPoints) != 1 || plain.DataPoints[0].Value != 1 {
		t.Fatalf("plain = %+v", plain.DataPoints)
	}
}

func TestCounterInstrumentIsCached(t *testing.T) {
	m, _ := newTestMetrics()
	m.Inc("c_total", nil)
	m.Inc("c_total", nil)
	if n := len(m.counters); n != 1 {
		t.Fatalf("cached counters = %d, want 1", n)
	}
}

func TestGaugeReportsCallbackValueAndSkipsErrors(t *testing.T) {
	m, r := newTestMetrics()
	var v atomic.Int64
	v.Store(7)
	if err := m.Gauge("pending", func(context.Context) (int64, bool) { return v.Load(), true }); err != nil {
		t.Fatal(err)
	}
	g := collect(t, r)["pending"].Data.(metricdata.Gauge[int64])
	if len(g.DataPoints) != 1 || g.DataPoints[0].Value != 7 {
		t.Fatalf("gauge = %+v, want 7", g.DataPoints)
	}
	v.Store(0)
	g = collect(t, r)["pending"].Data.(metricdata.Gauge[int64])
	if g.DataPoints[0].Value != 0 {
		t.Fatalf("gauge = %+v, want 0", g.DataPoints)
	}

	if err := m.Gauge("flaky", func(context.Context) (int64, bool) { return 5, false }); err != nil {
		t.Fatal(err)
	}
	if f, ok := collect(t, r)["flaky"]; ok {
		if g := f.Data.(metricdata.Gauge[int64]); len(g.DataPoints) != 0 {
			t.Fatalf("a not-ok gauge must report nothing, got %+v", g.DataPoints)
		}
	}
}

func TestGaugeSetterReportsLastValue(t *testing.T) {
	m, r := newTestMetrics()
	set, err := m.GaugeSetter("outbox_pending")
	if err != nil {
		t.Fatal(err)
	}
	set(3)
	set(9)
	g := collect(t, r)["outbox_pending"].Data.(metricdata.Gauge[int64])
	if len(g.DataPoints) != 1 || g.DataPoints[0].Value != 9 {
		t.Fatalf("gauge = %+v, want last value 9", g.DataPoints)
	}
}
