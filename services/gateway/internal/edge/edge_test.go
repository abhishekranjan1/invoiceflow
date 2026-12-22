package edge

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
)

var ok = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
})

func do(h http.Handler, method, target string, hdr map[string]string, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	httpx.RequestContext(h).ServeHTTP(rec, req)
	return rec
}

func TestSecurityHeaders(t *testing.T) {
	rec := do(SecurityHeaders(false)(ok), "GET", "/x", nil, "")
	want := map[string]string{
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'",
		"X-Content-Type-Options":  "nosniff",
		"Referrer-Policy":         "no-referrer",
		"X-Frame-Options":         "DENY",
	}
	for k, v := range want {
		if got := rec.Header().Get(k); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
	if rec.Header().Get("Strict-Transport-Security") != "" {
		t.Error("HSTS set although the flag is off and the request is not TLS")
	}
	rec = do(SecurityHeaders(true)(ok), "GET", "/x", nil, "")
	if !strings.Contains(rec.Header().Get("Strict-Transport-Security"), "max-age=") {
		t.Error("HSTS missing with the flag on")
	}
}

func TestStripPrincipalHeaders(t *testing.T) {
	var seen http.Header
	h := StripPrincipalHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen = r.Header.Clone() }))
	do(h, "GET", "/x", map[string]string{"X-Principal-Roles": "admin", "x-principal-user": "evil", "X-Principal-Tenant": "t", "X-Principal-Extra": "1", "Accept": "a"}, "")
	for k := range seen {
		if strings.HasPrefix(strings.ToLower(k), "x-principal-") {
			t.Errorf("header %s survived", k)
		}
	}
	if seen.Get("Accept") != "a" {
		t.Error("other headers must stay")
	}
}

func TestCORS(t *testing.T) {
	h := CORS([]string{"http://localhost:3000"})(ok)
	rec := do(h, "OPTIONS", "/api/v1/invoices", map[string]string{"Origin": "http://localhost:3000", "Access-Control-Request-Method": "POST", "Access-Control-Request-Headers": "authorization,content-type"}, "")
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
		t.Fatalf("preflight = %d %v", rec.Code, rec.Header())
	}
	if !strings.Contains(strings.ToLower(rec.Header().Get("Access-Control-Allow-Headers")), "idempotency-key") {
		t.Error("Idempotency-Key must be allowed")
	}
	if rec.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Error("credentials must not be allowed")
	}

	rec = do(h, "OPTIONS", "/api/v1/invoices", map[string]string{"Origin": "http://evil.test", "Access-Control-Request-Method": "POST"}, "")
	if rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("foreign preflight = %d %v", rec.Code, rec.Header())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("content type = %q", ct)
	}

	rec = do(h, "GET", "/api/v1/invoices", map[string]string{"Origin": "http://evil.test"}, "")
	if rec.Code != 200 || rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("foreign simple request: %d %v", rec.Code, rec.Header())
	}
	rec = do(h, "GET", "/api/v1/invoices", map[string]string{"Origin": "http://localhost:3000"}, "")
	if rec.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" || !strings.Contains(rec.Header().Get("Access-Control-Expose-Headers"), "ETag") {
		t.Fatalf("allowed origin headers = %v", rec.Header())
	}
	if rec.Header().Get("Vary") == "" {
		t.Error("Vary: Origin missing")
	}
}

func TestCORSWildcardIsNeverHonoured(t *testing.T) {
	h := CORS([]string{"*"})(ok)
	rec := do(h, "GET", "/x", map[string]string{"Origin": "http://anything.test"}, "")
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("a wildcard in the allow-list must not open every origin")
	}
}

func TestBodyLimit(t *testing.T) {
	h := BodyLimit(10)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := readAll(r); err != nil {
			httpx.Wrap(func(http.ResponseWriter, *http.Request) error { return MapBodyError(err) }).ServeHTTP(w, r)
			return
		}
		w.WriteHeader(200)
	}))
	if rec := do(h, "POST", "/x", nil, "0123456789"); rec.Code != 200 {
		t.Fatalf("small body = %d", rec.Code)
	}
	rec := do(h, "POST", "/x", nil, "0123456789ABC")
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("large body = %d, want 413", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "request_id") {
		t.Error("problem has no request id")
	}
}

func TestLimiterBlocksAfterBurstAndRefills(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))
	l := NewLimiter(LimiterConfig{PerMinute: 60, Burst: 2, MaxKeys: 10, Clock: clk})
	for i := 0; i < 2; i++ {
		if ok, _ := l.Allow("a"); !ok {
			t.Fatalf("request %d refused inside the burst", i)
		}
	}
	allowed, retry := l.Allow("a")
	if allowed || retry < time.Second {
		t.Fatalf("third request: allowed=%v retry=%v", allowed, retry)
	}
	if ok, _ := l.Allow("b"); !ok {
		t.Fatal("another key must have its own bucket")
	}
	clk.Advance(1100 * time.Millisecond)
	if ok, _ := l.Allow("a"); !ok {
		t.Fatal("bucket did not refill")
	}
}

func TestLimiterMapIsBounded(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))
	l := NewLimiter(LimiterConfig{PerMinute: 60, Burst: 1, MaxKeys: 3, Clock: clk})
	for _, k := range []string{"a", "b", "c", "d", "e"} {
		l.Allow(k)
	}
	if n := l.Len(); n != 3 {
		t.Fatalf("keys = %d, want 3", n)
	}
}

func TestLimitMiddlewareAnswers429WithRetryAfter(t *testing.T) {
	clk := clock.NewFake(time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC))
	l := NewLimiter(LimiterConfig{PerMinute: 60, Burst: 1, MaxKeys: 10, Clock: clk})
	h := Limit(l, func(r *http.Request) string { return "k" })(ok)
	if rec := do(h, "GET", "/x", nil, ""); rec.Code != 200 {
		t.Fatalf("first = %d", rec.Code)
	}
	rec := do(h, "GET", "/x", nil, "")
	if rec.Code != 429 || rec.Header().Get("Retry-After") == "" || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("second = %d %v", rec.Code, rec.Header())
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.9:5555"
	r.Header.Set("X-Forwarded-For", "10.0.0.1")
	if got := ClientIP(r); got != "203.0.113.9" {
		t.Fatalf("ClientIP = %q; X-Forwarded-For must not be trusted", got)
	}
}
