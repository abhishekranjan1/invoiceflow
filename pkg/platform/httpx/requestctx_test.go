package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/baggage"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/logx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

func TestRequestContextGeneratesIDs(t *testing.T) {
	var gotReq, gotCorr string
	h := RequestContext(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReq, gotCorr = reqctx.RequestID(r.Context()), reqctx.CorrelationID(r.Context())
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if !strings.HasPrefix(gotReq, "req_") || gotCorr != gotReq {
		t.Fatalf("req=%q corr=%q", gotReq, gotCorr)
	}
	if rec.Header().Get("X-Request-Id") != gotReq {
		t.Fatalf("response header = %q", rec.Header().Get("X-Request-Id"))
	}
}

func TestRequestContextKeepsIncomingIDs(t *testing.T) {
	var gotReq, gotCorr string
	var bag baggage.Baggage
	h := RequestContext(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReq, gotCorr = reqctx.RequestID(r.Context()), reqctx.CorrelationID(r.Context())
		bag = baggage.FromContext(r.Context())
	}))
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("X-Request-Id", "req_in")
	req.Header.Set("X-Correlation-Id", "corr_in")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if gotReq != "req_in" || gotCorr != "corr_in" {
		t.Fatalf("req=%q corr=%q", gotReq, gotCorr)
	}
	if bag.Member("request.id").Value() != "req_in" || bag.Member("correlation.id").Value() != "corr_in" {
		t.Fatalf("baggage = %s", bag)
	}
}

func TestRequestContextDropsUnknownBaggage(t *testing.T) {
	var bag baggage.Baggage
	h := RequestContext(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bag = baggage.FromContext(r.Context())
	}))
	// The telemetry middleware (before this one) would have put the parsed header here.
	in, _ := baggage.Parse("evil.key=1,tenant.id=t1")
	req := httptest.NewRequest("GET", "/x", nil).WithContext(baggage.ContextWithBaggage(context.Background(), in))
	h.ServeHTTP(httptest.NewRecorder(), req)
	if bag.Member("evil.key").Key() != "" || bag.Member("tenant.id").Value() != "t1" {
		t.Fatalf("baggage = %s", bag)
	}
}

func TestRequestContextRejectsUnsafeIncomingID(t *testing.T) {
	var gotReq string
	h := RequestContext(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { gotReq = reqctx.RequestID(r.Context()) }))
	req := httptest.NewRequest("GET", "/x", nil)
	req.Header.Set("X-Request-Id", strings.Repeat("a", 300))
	h.ServeHTTP(httptest.NewRecorder(), req)
	if !strings.HasPrefix(gotReq, "req_") || len(gotReq) > 64 {
		t.Fatalf("req = %q", gotReq)
	}
}

func TestRequestContextSetsTraceHeader(t *testing.T) {
	h := RequestContext(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	req := httptest.NewRequest("GET", "/x", nil).WithContext(ctxWithIDs(context.Background()))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("X-Trace-Id"); got != testTraceID {
		t.Fatalf("X-Trace-Id = %q", got)
	}
}

func TestRequestContextNoTraceNoHeader(t *testing.T) {
	h := RequestContext(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if _, ok := rec.Header()["X-Trace-Id"]; ok {
		t.Fatal("header set without a span")
	}
}

func TestRequestContextPutsRequestLoggerInContext(t *testing.T) {
	var buf bytes.Buffer
	base := logx.New(logx.Config{Service: "t", Writer: &buf})
	h := RequestContext(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logx.FromContext(r.Context()).InfoContext(r.Context(), "hello")
	}))
	req := httptest.NewRequest("GET", "/x?secret=1", nil).WithContext(logx.WithLogger(context.Background(), base))
	h.ServeHTTP(httptest.NewRecorder(), req)
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("%v: %s", err, buf.String())
	}
	if m["method"] != "GET" || m["path"] != "/x" || m["request_id"] == nil {
		t.Fatalf("line = %s", buf.String())
	}
	if strings.Contains(buf.String(), "secret=1") {
		t.Fatal("query leaked into logger fields")
	}
}

func accessLine(t *testing.T, h http.Handler, target string) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	l := logx.New(logx.Config{Service: "t", Writer: &buf, Level: slog.LevelInfo})
	AccessLog(l)(h).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", target, nil))
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one line, got %d: %s", len(lines), buf.String())
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAccessLogFields(t *testing.T) {
	m := accessLine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(201)
		_, _ = w.Write([]byte("hello"))
	}), "/v1/invoices?email=a@b.com&token=zzz")
	if m["level"] != "INFO" || m["method"] != "POST" || m["path"] != "/v1/invoices" || m["status"] != float64(201) || m["bytes"] != float64(5) {
		t.Fatalf("line = %v", m)
	}
	if _, ok := m["duration_ms"]; !ok {
		t.Fatalf("no duration_ms: %v", m)
	}
	for _, v := range m {
		if s, ok := v.(string); ok && (strings.Contains(s, "zzz") || strings.Contains(s, "a@b.com")) {
			t.Fatalf("query logged: %v", m)
		}
	}
}

func TestAccessLogDefaultStatus200(t *testing.T) {
	m := accessLine(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), "/x")
	if m["status"] != float64(200) || m["bytes"] != float64(0) {
		t.Fatalf("line = %v", m)
	}
}

func TestAccessLogLogsPanicAs500AndRepanics(t *testing.T) {
	var buf bytes.Buffer
	l := logx.New(logx.Config{Service: "t", Writer: &buf})
	h := AccessLog(l)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic("x") }))
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("panic swallowed")
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
	}()
	if !strings.Contains(buf.String(), `"status":500`) {
		t.Fatalf("log = %s", buf.String())
	}
}

func TestPipelineRecoverRequestContextAccessLog(t *testing.T) {
	var buf bytes.Buffer
	l := logx.New(logx.Config{Service: "t", Writer: &buf})
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic("x") }),
		Recover, RequestContext, AccessLog(l))
	req := httptest.NewRequest("GET", "/x", nil).WithContext(logx.WithLogger(context.Background(), l))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), rec.Header().Get("X-Request-Id")) {
		t.Fatalf("code=%d hdr=%q body=%s", rec.Code, rec.Header().Get("X-Request-Id"), rec.Body.String())
	}
}
