package httpclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/resilience"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/trace"
)

// fastPolicy retries without waiting and records the delays it was asked to wait.
func fastPolicy(delays *[]time.Duration) resilience.Policy {
	return resilience.Policy{
		MaxAttempts: 3, Base: time.Millisecond, Max: time.Millisecond,
		Sleep: func(ctx context.Context, d time.Duration) error { *delays = append(*delays, d); return nil },
		Rand:  func() float64 { return 0 },
	}
}

func problem(w http.ResponseWriter, status int, code, title string, extra string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	body := `{"type":"x","title":"` + title + `","status":` + itoa(status) + `,"code":"` + code + `","detail":"more"` + extra + `}`
	_, _ = io.WriteString(w, body)
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

func newClient(t *testing.T, opts ...Option) *Client {
	t.Helper()
	var d []time.Duration
	return New(append([]Option{WithRetryPolicy(fastPolicy(&d))}, opts...)...)
}

func TestHeadersFromContext(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()

	tid, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}))
	m1, _ := baggage.NewMemberRaw("tenant.id", "t1")
	m2, _ := baggage.NewMemberRaw("secret.key", "nope")
	b, _ := baggage.New(m1, m2)
	ctx = baggage.ContextWithBaggage(ctx, b)
	ctx = reqctx.WithRequestID(ctx, "req_A")
	ctx = reqctx.WithCorrelationID(ctx, "cor_B")

	var dst map[string]any
	if err := newClient(t, WithHeader("X-Principal-User", "u1")).GetJSON(ctx, srv.URL+"/x", &dst); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Request-Id") != "req_A" || got.Get("X-Correlation-Id") != "cor_B" {
		t.Errorf("ids: %v", got)
	}
	if !strings.Contains(got.Get("Traceparent"), "4bf92f3577b34da6a3ce929d0e0e4736") {
		t.Errorf("traceparent = %q", got.Get("Traceparent"))
	}
	bg := got.Get("Baggage")
	if !strings.Contains(bg, "tenant.id=t1") || strings.Contains(bg, "secret.key") {
		t.Errorf("baggage = %q", bg)
	}
	if got.Get("X-Principal-User") != "u1" {
		t.Errorf("WithHeader missing: %v", got)
	}
}

func TestSetPrincipal(t *testing.T) {
	h := http.Header{}
	SetPrincipal(h, "u1", "t1", []string{"admin", "viewer"})
	if h.Get("X-Principal-User") != "u1" || h.Get("X-Principal-Tenant") != "t1" || h.Get("X-Principal-Roles") != "admin,viewer" {
		t.Errorf("headers = %v", h)
	}
}

func TestGetJSONToleratesUnknownFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"d1","brand_new_field":42}`)
	}))
	defer srv.Close()
	var dst struct {
		ID string `json:"id"`
	}
	if err := newClient(t).GetJSON(context.Background(), srv.URL, &dst); err != nil || dst.ID != "d1" {
		t.Fatalf("dst=%+v err=%v", dst, err)
	}
}

func TestPostJSONSendsBody(t *testing.T) {
	var ct, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ct = r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()
	var out struct{ OK bool }
	err := newClient(t).PostJSON(context.Background(), srv.URL, map[string]int{"a": 1}, &out)
	if err != nil || !out.OK || ct != "application/json" || body != `{"a":1}` {
		t.Fatalf("err=%v out=%+v ct=%q body=%q", err, out, ct, body)
	}
}

func TestRetryGetOn503WithRetryAfter(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if n.Add(1) < 3 {
			w.Header().Set("Retry-After", "2")
			problem(w, 503, "x.down", "down", "")
			return
		}
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	var delays []time.Duration
	c := New(WithRetryPolicy(fastPolicy(&delays)), WithTimeout(time.Minute))
	var dst map[string]any
	if err := c.GetJSON(context.Background(), srv.URL, &dst); err != nil {
		t.Fatal(err)
	}
	if n.Load() != 3 {
		t.Errorf("calls = %d", n.Load())
	}
	if len(delays) != 2 || delays[0] != 2*time.Second {
		t.Errorf("Retry-After not honoured: %v", delays)
	}
}

func TestPostRetriedOnlyWithIdempotencyKey(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		problem(w, 502, "x.bad_gateway", "bad", "")
	}))
	defer srv.Close()
	c := newClient(t)

	req, _ := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{}`))
	if _, err := c.Do(context.Background(), req); err == nil {
		t.Fatal("want error")
	}
	if n.Load() != 1 {
		t.Errorf("POST without key made %d calls", n.Load())
	}

	n.Store(0)
	req, _ = http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(`{}`))
	req.Header.Set("Idempotency-Key", "k1")
	if _, err := c.Do(context.Background(), req); err == nil {
		t.Fatal("want error")
	}
	if n.Load() != 3 {
		t.Errorf("POST with key made %d calls, want 3", n.Load())
	}
}

func TestNoRetryOn4xx(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		problem(w, 404, "dispute.not_found", "Dispute not found", "")
	}))
	defer srv.Close()
	err := newClient(t).GetJSON(context.Background(), srv.URL, &struct{}{})
	if n.Load() != 1 {
		t.Errorf("calls = %d", n.Load())
	}
	ae, ok := errx.As(err)
	if !ok || ae.Kind != errx.KindNotFound || ae.Code != "dispute.not_found" || ae.Message != "Dispute not found" {
		t.Fatalf("err = %#v", err)
	}
}

func TestProblemKinds(t *testing.T) {
	cases := []struct {
		status    int
		kind      errx.Kind
		retryable bool
	}{
		{400, errx.KindInvalid, false},
		{401, errx.KindUnauthenticated, false},
		{403, errx.KindForbidden, false},
		{404, errx.KindNotFound, false},
		{409, errx.KindConflict, false},
		{422, errx.KindInvalid, false},
		{429, errx.KindUnavailable, true},
		{500, errx.KindInternal, false},
		{502, errx.KindUnavailable, true},
		{503, errx.KindUnavailable, true},
		{504, errx.KindUnavailable, true},
	}
	for _, tc := range cases {
		t.Run(itoa(tc.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				problem(w, tc.status, "svc.code", "A title", `,"errors":[{"field":"amount","code":"min","message":"too small"}]`)
			}))
			defer srv.Close()
			// One attempt, so retryable kinds are reported as they are.
			c := New(WithRetryPolicy(resilience.Policy{MaxAttempts: 1}))
			err := c.GetJSON(context.Background(), srv.URL, &struct{}{})
			ae, ok := errx.As(err)
			if !ok {
				t.Fatalf("not an AppError: %v", err)
			}
			if ae.Kind != tc.kind || ae.Retryable != tc.retryable || ae.Code != "svc.code" || ae.Message != "A title" {
				t.Errorf("got %+v", ae)
			}
			if tc.status == 422 && (len(ae.Details) != 1 || ae.Details[0].Field != "amount") {
				t.Errorf("details = %+v", ae.Details)
			}
		})
	}
}

func TestNonProblemErrorBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "<html>secret internals</html>")
	}))
	defer srv.Close()
	err := newClient(t).GetJSON(context.Background(), srv.URL, &struct{}{})
	ae, ok := errx.As(err)
	if !ok || ae.Kind != errx.KindNotFound || strings.Contains(ae.Error(), "secret internals") {
		t.Fatalf("err = %v", err)
	}
	if ae.Code == "" {
		t.Error("empty code")
	}
}

func TestBreakerPerHost(t *testing.T) {
	var bad, good atomic.Int32
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bad.Add(1)
		problem(w, 503, "x.down", "down", "")
	}))
	defer badSrv.Close()
	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		good.Add(1)
		_, _ = io.WriteString(w, `{}`)
	}))
	defer goodSrv.Close()

	c := New(WithRetryPolicy(resilience.Policy{MaxAttempts: 1}))
	for i := 0; i < 6; i++ {
		_ = c.GetJSON(context.Background(), badSrv.URL, &struct{}{})
	}
	before := bad.Load()
	err := c.GetJSON(context.Background(), badSrv.URL, &struct{}{})
	ae, ok := errx.As(err)
	if !ok || ae.Code != "dependency.circuit_open" || ae.Retryable {
		t.Fatalf("err = %#v", err)
	}
	if bad.Load() != before {
		t.Error("open breaker still reached the server")
	}
	if err := c.GetJSON(context.Background(), goodSrv.URL, &struct{}{}); err != nil {
		t.Errorf("other host affected: %v", err)
	}
}

func TestDefaultTimeoutAndCallerDeadline(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)

	c := New(WithRetryPolicy(resilience.Policy{MaxAttempts: 1}), WithTimeout(50*time.Millisecond))
	start := time.Now()
	err := c.GetJSON(context.Background(), srv.URL, &struct{}{})
	ae, ok := errx.As(err)
	if !ok || ae.Kind != errx.KindUnavailable || ae.Code != "dependency.timeout" {
		t.Fatalf("err = %#v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("default timeout not applied")
	}

	// The caller's own deadline wins over the default.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	c2 := New(WithRetryPolicy(resilience.Policy{MaxAttempts: 1}), WithTimeout(time.Minute))
	start = time.Now()
	if err := c2.GetJSON(ctx, srv.URL, &struct{}{}); err == nil || time.Since(start) > 2*time.Second {
		t.Fatalf("caller deadline ignored: %v", err)
	}
}

func TestNetworkErrorRetryable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	err := New(WithRetryPolicy(resilience.Policy{MaxAttempts: 1})).GetJSON(context.Background(), url, &struct{}{})
	ae, ok := errx.As(err)
	if !ok || ae.Kind != errx.KindUnavailable || !ae.Retryable {
		t.Fatalf("err = %#v", err)
	}
	if errors.Unwrap(ae) == nil {
		t.Error("cause lost")
	}
}

func TestBulkheadLimitsConcurrency(t *testing.T) {
	hold := make(chan struct{})
	in := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		in <- struct{}{}
		<-hold
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv.Close()
	c := New(WithRetryPolicy(resilience.Policy{MaxAttempts: 1}), WithBulkhead(1))
	done := make(chan error, 1)
	go func() { done <- c.GetJSON(context.Background(), srv.URL, &struct{}{}) }()
	<-in
	err := c.GetJSON(context.Background(), srv.URL, &struct{}{})
	if ae, ok := errx.As(err); !ok || ae.Code != "dependency.too_busy" {
		t.Errorf("err = %v", err)
	}
	close(hold)
	if err := <-done; err != nil {
		t.Error(err)
	}
}
