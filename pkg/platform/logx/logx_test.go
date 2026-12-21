package logx

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

func newBuf(t *testing.T, level slog.Level) (*slog.Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	return New(Config{Service: "svc", Version: "v1", Env: "test", Level: level, Writer: &buf}), &buf
}

func decode(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	line := strings.TrimSpace(buf.String())
	if strings.Count(line, "\n") != 0 || line == "" {
		t.Fatalf("want exactly one line, got %q", buf.String())
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		t.Fatalf("not json: %v: %q", err, line)
	}
	return m
}

func TestFixedFieldsAndUTC(t *testing.T) {
	l, buf := newBuf(t, slog.LevelInfo)
	l.Info("hello", "invoice_id", "inv_1")
	m := decode(t, buf)
	for k, want := range map[string]string{"service": "svc", "version": "v1", "env": "test", "msg": "hello", "invoice_id": "inv_1"} {
		if m[k] != want {
			t.Errorf("%s = %v, want %s", k, m[k], want)
		}
	}
	ts, _ := m["time"].(string)
	if p, err := time.Parse(time.RFC3339Nano, ts); err != nil || p.Location() != time.UTC {
		t.Errorf("time %q not UTC RFC 3339 (err %v)", ts, err)
	}
}

func TestContextFields(t *testing.T) {
	l, buf := newBuf(t, slog.LevelInfo)
	ctx := reqctx.WithRequestID(context.Background(), "req_1")
	ctx = reqctx.WithCorrelationID(ctx, "cor_1")
	ctx = reqctx.WithTenantID(ctx, "ten_1")
	ctx = reqctx.WithUserID(ctx, "usr_1")
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1, 2, 3},
		SpanID:     trace.SpanID{4, 5, 6},
		TraceFlags: trace.FlagsSampled,
	})
	ctx = trace.ContextWithSpanContext(ctx, sc)
	l.InfoContext(ctx, "x")
	m := decode(t, buf)
	want := map[string]string{
		"request_id": "req_1", "correlation_id": "cor_1", "tenant_id": "ten_1", "user_id": "usr_1",
		"trace_id": sc.TraceID().String(), "span_id": sc.SpanID().String(),
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %v, want %s", k, m[k], v)
		}
	}
}

func TestAbsentContextFieldsOmitted(t *testing.T) {
	l, buf := newBuf(t, slog.LevelInfo)
	l.InfoContext(context.Background(), "x")
	m := decode(t, buf)
	for _, k := range []string{"request_id", "correlation_id", "tenant_id", "user_id", "trace_id", "span_id"} {
		if _, ok := m[k]; ok {
			t.Errorf("%s should be omitted", k)
		}
	}
}

func TestRedaction(t *testing.T) {
	l, buf := newBuf(t, slog.LevelInfo)
	l.Info("x", "Authorization", "Bearer abc", "password", "p", "TOKEN", "t", "secret", "s", "email", "a@b.com",
		slog.Group("req", slog.String("token", "nested")), "safe", "ok")
	out := buf.String()
	for _, leak := range []string{"Bearer abc", "a@b.com", "nested", `"p"`, `"t"`, `"s"`} {
		if strings.Contains(out, leak) {
			t.Errorf("output leaks %s: %s", leak, out)
		}
	}
	m := decode(t, buf)
	for _, k := range []string{"Authorization", "password", "TOKEN", "secret", "email"} {
		if m[k] != "***" {
			t.Errorf("%s = %v, want ***", k, m[k])
		}
	}
	if g, _ := m["req"].(map[string]any); g["token"] != "***" {
		t.Errorf("nested token not masked: %v", m["req"])
	}
	if m["safe"] != "ok" {
		t.Errorf("safe = %v", m["safe"])
	}
}

func TestRedactionViaWith(t *testing.T) {
	l, buf := newBuf(t, slog.LevelInfo)
	l.With("password", "hunter2").Info("x")
	if strings.Contains(buf.String(), "hunter2") {
		t.Errorf("With attr leaked: %s", buf.String())
	}
}

func TestLevelDefaultHidesDebug(t *testing.T) {
	l, buf := newBuf(t, slog.LevelInfo)
	l.Debug("hidden")
	if buf.Len() != 0 {
		t.Errorf("debug should be off: %s", buf.String())
	}
}

func TestMaskEmail(t *testing.T) {
	cases := map[string]string{
		"alice@example.com": "a***@example.com",
		"a@b.io":            "a***@b.io",
		"not-an-email":      "***",
		"":                  "***",
		"@x.com":            "***",
	}
	for in, want := range cases {
		if got := MaskEmail(in); got != want {
			t.Errorf("MaskEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestContextLogger(t *testing.T) {
	if FromContext(context.Background()) == nil {
		t.Fatal("FromContext must return a default logger")
	}
	l, buf := newBuf(t, slog.LevelInfo)
	ctx := WithLogger(context.Background(), l)
	FromContext(ctx).Info("via ctx")
	if decode(t, buf)["msg"] != "via ctx" {
		t.Error("logger from context not used")
	}
}
