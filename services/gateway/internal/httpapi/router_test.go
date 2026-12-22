package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/contracttest"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/resilience"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/auth"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/auth/authtest"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/edge"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/routes"
)

const (
	specPath     = "../../../../api/openapi/gateway.yaml"
	specServer   = "http://localhost:8080"
	testIssuer   = "http://localhost:5556/dex"
	testAudience = "invoiceflow-spa"
	principals   = `
tenant: acme
users:
  fiona@example.test: { roles: [finance] }
  carl@example.test: { roles: [collections_agent] }
  vera@example.test: { roles: [viewer] }
  alex@example.test: { roles: [admin] }
`
)

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

// seen is the last request an upstream received.
type seen struct {
	mu     sync.Mutex
	method string
	uri    string
	header http.Header
	body   string
	calls  int
}

func (s *seen) record(r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.method, s.uri, s.header, s.body = r.Method, r.URL.RequestURI(), r.Header.Clone(), string(b)
	s.calls++
}

func (s *seen) get() (string, string, http.Header, string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.method, s.uri, s.header, s.body, s.calls
}

type upstreamFake struct {
	srv  *httptest.Server
	seen *seen
	fn   atomicHandler
}

type atomicHandler struct {
	mu sync.Mutex
	h  http.HandlerFunc
}

func (a *atomicHandler) set(h http.HandlerFunc) { a.mu.Lock(); a.h = h; a.mu.Unlock() }
func (a *atomicHandler) get() http.HandlerFunc  { a.mu.Lock(); defer a.mu.Unlock(); return a.h }

func newUpstream(t *testing.T, h http.HandlerFunc) *upstreamFake {
	t.Helper()
	u := &upstreamFake{seen: &seen{}}
	u.fn.set(h)
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u.seen.record(r)
		u.fn.get()(w, r)
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func jsonReply(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("ETag", `"v1"`)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func problemReply(status int, code, extra string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, `{"type":"x","title":"Upstream title","status":`+itoa(status)+`,"code":"`+code+`"`+extra+`}`)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

type env struct {
	t        *testing.T
	h        http.Handler
	iss      *authtest.Issuer
	invoice  *upstreamFake
	dispute  *upstreamFake
	collect  *upstreamFake
	userRate *edge.Limiter
}

const invoiceDoc = `{"id":"inv_01","customer_id":"cus_01","number":"INV-1"}`

func newEnv(t *testing.T) *env { return newEnvWith(t, nil) }

// newEnvWith lets a test replace the per-user limiter.
func newEnvWith(t *testing.T, userRate *edge.Limiter) *env {
	t.Helper()
	e := &env{t: t, iss: authtest.New(t, "k1")}
	e.invoice = newUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/v1/customers/"):
			jsonReply(200, `{"id":"cus_01","name":"Atlas Supply"}`)(w, r)
		case strings.HasPrefix(r.URL.Path, "/v1/invoices/"):
			jsonReply(200, invoiceDoc)(w, r)
		default:
			jsonReply(200, `{"items":[]}`)(w, r)
		}
	})
	e.dispute = newUpstream(t, jsonReply(200, `{"state":"none"}`))
	e.collect = newUpstream(t, jsonReply(200, `{"items":[]}`))

	jwks := e.iss.Server(t)
	clk := clock.NewFake(t0)
	ks := auth.NewKeySet(jwks.URL, jwks.Client(), clk, time.Minute)
	if err := ks.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir, err := auth.LoadDirectory(writeFile(t, principals), "default")
	if err != nil {
		t.Fatal(err)
	}
	e.userRate = userRate
	if e.userRate == nil {
		e.userRate = edge.NewLimiter(edge.LimiterConfig{PerMinute: 6000, Burst: 1000, MaxKeys: 100, Clock: clk})
	}
	router := NewRouter(Deps{
		Verifier:  &auth.Verifier{Keys: ks, Issuer: testIssuer, Audience: testAudience, Leeway: 30 * time.Second, Clock: clk},
		Directory: dir,
		Client: httpclient.New(httpclient.WithRetryPolicy(resilience.Policy{
			MaxAttempts: 2, Base: time.Millisecond, Max: time.Millisecond,
			Sleep: func(context.Context, time.Duration) error { return nil },
		})),
		Upstreams: map[string]string{
			routes.Invoice: e.invoice.srv.URL, routes.Dispute: e.dispute.srv.URL, routes.Collections: e.collect.srv.URL,
		},
		SectionTimeout: time.Second,
		CORSOrigins:    []string{"http://localhost:3000"},
		MaxBodyBytes:   1 << 10,
		IPLimiter:      edge.NewLimiter(edge.LimiterConfig{PerMinute: 6000, Burst: 1000, MaxKeys: 100, Clock: clk}),
		UserLimiter:    e.userRate,
	})
	e.h = httpx.RequestContext(router)
	return e
}

func writeFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "p.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// token signs a token for the demo user with that email.
func (e *env) token(email string) string {
	return e.iss.Sign(e.t, "k1", jwt.Claims{
		Issuer: testIssuer, Subject: "sub-" + strings.Split(email, "@")[0], Audience: jwt.Audience{testAudience},
		Expiry: jwt.NewNumericDate(t0.Add(time.Hour)),
	}, map[string]any{"email": email, "name": "Test " + email})
}

func (e *env) do(method, target, token string, hdr map[string]string, body string) *http.Response {
	e.t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, req)
	return rec.Result()
}

func read(t *testing.T, r *http.Response) []byte {
	t.Helper()
	b, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(strings.NewReader(string(b)))
	return b
}

func problem(t *testing.T, r *http.Response, status int, code string) errx.Problem {
	t.Helper()
	if r.StatusCode != status {
		t.Fatalf("status = %d, want %d (%s)", r.StatusCode, status, read(t, r))
	}
	if ct := r.Header.Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("content type = %q", ct)
	}
	var p errx.Problem
	if err := json.Unmarshal(read(t, r), &p); err != nil {
		t.Fatal(err)
	}
	if p.Code != code || p.RequestID == "" {
		t.Fatalf("problem = %+v, want code %s with a request id", p, code)
	}
	return p
}

func contract(t *testing.T, method, target string, r *http.Response) {
	t.Helper()
	contracttest.AssertResponse(t, contracttest.LoadSpec(t, specPath), httptest.NewRequest(method, specServer+target, nil), r)
}

func TestNoTokenIs401WithChallenge(t *testing.T) {
	e := newEnv(t)
	for _, tok := range []string{"", "garbage"} {
		r := e.do("GET", "/api/v1/invoices", tok, nil, "")
		problem(t, r, 401, map[string]string{"": "auth.unauthenticated", "garbage": "auth.invalid_token"}[tok])
		if !strings.HasPrefix(r.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("WWW-Authenticate = %q", r.Header.Get("WWW-Authenticate"))
		}
		contract(t, "GET", "/api/v1/me", r)
	}
	if _, _, _, _, calls := e.invoice.seen.get(); calls != 0 {
		t.Fatal("an unauthenticated request reached the service")
	}
}

func TestUnknownUserIs403(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/api/v1/me", e.token("stranger@example.test"), nil, "")
	problem(t, r, 403, "auth.no_access")
	contract(t, "GET", "/api/v1/me", r)
}

func TestProxyForwardsPrincipalAndIgnoresSpoofedHeaders(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/api/v1/invoices?status=open&limit=5", e.token("fiona@example.test"), map[string]string{
		"X-Principal-Roles": "admin", "X-Principal-User": "evil", "X-Principal-Tenant": "other",
		"Cookie": "secret=1", "X-Request-Id": "req-from-browser",
	}, "")
	if r.StatusCode != 200 || r.Header.Get("ETag") != `"v1"` || r.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("response = %d %v", r.StatusCode, r.Header)
	}
	if got := string(read(t, r)); got != `{"items":[]}` {
		t.Fatalf("body = %s", got)
	}
	_, uri, h, _, _ := e.invoice.seen.get()
	if uri != "/v1/invoices?status=open&limit=5" {
		t.Errorf("upstream uri = %q", uri)
	}
	if h.Get("X-Principal-User") != "sub-fiona" || h.Get("X-Principal-Tenant") != "acme" || h.Get("X-Principal-Roles") != "finance" {
		t.Errorf("principal headers = %v", h)
	}
	if h.Get("Cookie") != "" || h.Get("Authorization") != "" {
		t.Error("cookie or bearer token leaked to the service")
	}
	if h.Get("X-Request-Id") != "req-from-browser" {
		t.Errorf("request id = %q", h.Get("X-Request-Id"))
	}
}

func TestProxyPassesWriteHeadersAndBody(t *testing.T) {
	e := newEnv(t)
	e.invoice.fn.set(jsonReply(201, `{"id":"inv_02"}`))
	r := e.do("POST", "/api/v1/invoices", e.token("fiona@example.test"), map[string]string{
		"Content-Type": "application/json", "Idempotency-Key": "key-1", "If-Match": `"v0"`,
	}, `{"a":1}`)
	if r.StatusCode != 201 {
		t.Fatalf("status = %d", r.StatusCode)
	}
	m, uri, h, body, _ := e.invoice.seen.get()
	if m != "POST" || uri != "/v1/invoices" || body != `{"a":1}` || h.Get("Idempotency-Key") != "key-1" || h.Get("If-Match") != `"v0"` || h.Get("Content-Type") != "application/json" {
		t.Fatalf("upstream got %s %s %q %v", m, uri, body, h)
	}
}

func TestOversizeBodyIs413(t *testing.T) {
	e := newEnv(t)
	r := e.do("POST", "/api/v1/invoices", e.token("fiona@example.test"), map[string]string{"Content-Type": "application/json"}, strings.Repeat("x", 2000))
	problem(t, r, 413, "request.too_large")
}

func TestUpstreamProblemsKeepStatusAndGainRequestID(t *testing.T) {
	e := newEnv(t)
	e.invoice.fn.set(problemReply(422, "invoice.invalid", `,"errors":[{"field":"lines","code":"required","message":"needed"}]`))
	r := e.do("POST", "/api/v1/invoices", e.token("fiona@example.test"), nil, `{}`)
	p := problem(t, r, 422, "invoice.invalid")
	if len(p.Errors) != 1 || p.Errors[0].Field != "lines" {
		t.Fatalf("errors lost: %+v", p)
	}
	e.invoice.fn.set(problemReply(412, "invoice.stale", ""))
	problem(t, e.do("POST", "/api/v1/invoices/inv_01/void", e.token("fiona@example.test"), nil, ""), 412, "invoice.stale")
}

func TestUpstreamDownIs503Problem(t *testing.T) {
	e := newEnv(t)
	e.collect.srv.Close()
	r := e.do("GET", "/api/v1/reminders", e.token("vera@example.test"), nil, "")
	if r.StatusCode != 503 {
		t.Fatalf("status = %d", r.StatusCode)
	}
	problem(t, r, 503, "dependency.unreachable")
	if strings.Contains(string(read(t, r)), "127.0.0.1") {
		t.Error("upstream address leaked")
	}
}

// Every route, every role: the policy table is enforced end to end, and a refused call never
// reaches the service.
func TestRolePolicyEndToEnd(t *testing.T) {
	users := map[string]string{"finance": "fiona", "collections_agent": "carl", "viewer": "vera", "admin": "alex"}
	e := newEnv(t) // one environment: making signing keys is the slow part
	for _, rt := range routes.Table() {
		method := rt.Method
		if method == "" {
			method = "POST"
		}
		path := strings.NewReplacer("{rest...}", "reminder-runs", "{invoice_id}", "inv_01", "{customer_id}", "cus_01", "{dispute_id}", "dsp_01").Replace(rt.Path)
		for role, user := range users {
			before := e.totalCalls()
			r := e.do(method, routes.PublicPrefix+path, e.token(user+"@example.test"), nil, "")
			want403 := !contains(rt.Roles, role)
			if (r.StatusCode == 403) != want403 {
				t.Errorf("%s %s as %s: status %d, want 403=%v", method, path, role, r.StatusCode, want403)
			}
			if want403 && e.totalCalls() != before {
				t.Errorf("%s %s as %s: refused request reached a service", method, path, role)
			}
		}
	}
}

func (e *env) totalCalls() int {
	n := 0
	for _, u := range []*upstreamFake{e.invoice, e.dispute, e.collect} {
		_, _, _, _, c := u.seen.get()
		n += c
	}
	return n
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestViewerCannotPostInvoice(t *testing.T) {
	e := newEnv(t)
	problem(t, e.do("POST", "/api/v1/invoices", e.token("vera@example.test"), nil, `{}`), 403, "auth.forbidden")
}

func TestMe(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/api/v1/me", e.token("carl@example.test"), nil, "")
	if r.StatusCode != 200 {
		t.Fatalf("status %d %s", r.StatusCode, read(t, r))
	}
	var m me
	if err := json.Unmarshal(read(t, r), &m); err != nil {
		t.Fatal(err)
	}
	if m.UserID != "sub-carl" || m.TenantID != "acme" || len(m.Roles) != 1 || m.Roles[0] != "collections_agent" || m.Email != "carl@example.test" {
		t.Fatalf("me = %+v", m)
	}
	contract(t, "GET", "/api/v1/me", r)
}

func TestInvoiceViewAllSections(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/api/v1/invoice-view/inv_01", e.token("vera@example.test"), nil, "")
	if r.StatusCode != 200 {
		t.Fatalf("status %d %s", r.StatusCode, read(t, r))
	}
	contract(t, "GET", "/api/v1/invoice-view/inv_01", r)
	var v struct {
		Invoice                      map[string]any
		Customer, Dispute, Reminders struct {
			State string
			Data  map[string]any
		}
	}
	if err := json.Unmarshal(read(t, r), &v); err != nil {
		t.Fatal(err)
	}
	if v.Invoice["id"] != "inv_01" || v.Customer.State != "ok" || v.Customer.Data["name"] != "Atlas Supply" || v.Dispute.State != "ok" || v.Reminders.State != "ok" {
		t.Fatalf("view = %+v", v)
	}
	_, _, h, _, _ := e.dispute.seen.get()
	if h.Get("X-Principal-Roles") != "viewer" {
		t.Error("section calls must carry the principal")
	}
}

func TestInvoiceViewPartialResults(t *testing.T) {
	e := newEnv(t)
	e.dispute.fn.set(problemReply(500, "boom", ""))
	e.collect.fn.set(func(w http.ResponseWriter, r *http.Request) { time.Sleep(1500 * time.Millisecond) }) // beyond the section timeout
	r := e.do("GET", "/api/v1/invoice-view/inv_01", e.token("vera@example.test"), nil, "")
	if r.StatusCode != 200 {
		t.Fatalf("status %d %s", r.StatusCode, read(t, r))
	}
	contract(t, "GET", "/api/v1/invoice-view/inv_01", r)
	var v map[string]map[string]any
	_ = json.Unmarshal(read(t, r), &v)
	if v["dispute"]["state"] != "unavailable" || v["reminders"]["state"] != "unavailable" || v["customer"]["state"] != "ok" {
		t.Fatalf("view = %v", v)
	}
	if _, has := v["dispute"]["data"]; has {
		t.Error("an unavailable section must not carry data")
	}
}

func TestInvoiceViewCustomerUnavailableWhenCustomerCallFails(t *testing.T) {
	e := newEnv(t)
	e.invoice.fn.set(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/customers/") {
			problemReply(500, "boom", "")(w, r)
			return
		}
		jsonReply(200, invoiceDoc)(w, r)
	})
	r := e.do("GET", "/api/v1/invoice-view/inv_01", e.token("vera@example.test"), nil, "")
	var v map[string]map[string]any
	_ = json.Unmarshal(read(t, r), &v)
	if r.StatusCode != 200 || v["customer"]["state"] != "unavailable" {
		t.Fatalf("status %d view %v", r.StatusCode, v)
	}
}

func TestInvoiceViewRequiresInvoice(t *testing.T) {
	e := newEnv(t)
	e.invoice.fn.set(problemReply(404, "invoice.not_found", ""))
	r := e.do("GET", "/api/v1/invoice-view/inv_99", e.token("vera@example.test"), nil, "")
	problem(t, r, 404, "invoice.not_found")
	contract(t, "GET", "/api/v1/invoice-view/inv_99", r)

	r = e.do("GET", "/api/v1/invoice-view/not-an-id", e.token("vera@example.test"), nil, "")
	problem(t, r, 404, "invoice.not_found")
}

func TestListEndpointsAreProxied(t *testing.T) {
	e := newEnv(t)
	e.dispute.fn.set(jsonReply(200, `{"items":[{"id":"dsp_1"}],"next_cursor":"c"}`))
	r := e.do("GET", "/api/v1/disputes?state=open&limit=10", e.token("vera@example.test"), nil, "")
	if r.StatusCode != 200 {
		t.Fatalf("status %d", r.StatusCode)
	}
	contract(t, "GET", "/api/v1/disputes?state=open&limit=10", r)
	if _, uri, _, _, _ := e.dispute.seen.get(); uri != "/v1/disputes?state=open&limit=10" {
		t.Errorf("uri = %q", uri)
	}
	r = e.do("GET", "/api/v1/reminders", e.token("vera@example.test"), nil, "")
	contract(t, "GET", "/api/v1/reminders", r)
	if _, uri, _, _, _ := e.collect.seen.get(); uri != "/v1/reminders" {
		t.Errorf("uri = %q", uri)
	}
}

func TestUnknownRouteAndWrongMethod(t *testing.T) {
	e := newEnv(t)
	tok := e.token("alex@example.test")
	problem(t, e.do("GET", "/api/v1/nope", tok, nil, ""), 404, "route.not_found")
	r := e.do("DELETE", "/api/v1/invoices", tok, nil, "")
	problem(t, r, 405, "request.method_not_allowed")
	if !strings.Contains(r.Header.Get("Allow"), "GET") {
		t.Errorf("Allow = %q", r.Header.Get("Allow"))
	}
}

func TestRateLimitPerUser(t *testing.T) {
	small := edge.NewLimiter(edge.LimiterConfig{PerMinute: 60, Burst: 2, MaxKeys: 10, Clock: clock.NewFake(t0)})
	e2 := newEnvWith(t, small)
	tok := e2.token("vera@example.test")
	for i := 0; i < 2; i++ {
		if r := e2.do("GET", "/api/v1/me", tok, nil, ""); r.StatusCode != 200 {
			t.Fatalf("request %d = %d", i, r.StatusCode)
		}
	}
	r := e2.do("GET", "/api/v1/me", tok, nil, "")
	problem(t, r, 429, "rate.limited")
	if r.Header.Get("Retry-After") == "" {
		t.Error("Retry-After missing")
	}
	// Another user is unaffected.
	if r := e2.do("GET", "/api/v1/me", e2.token("alex@example.test"), nil, ""); r.StatusCode != 200 {
		t.Fatalf("other user = %d", r.StatusCode)
	}
}

func TestCORSPreflightDoesNotNeedToken(t *testing.T) {
	e := newEnv(t)
	r := e.do("OPTIONS", "/api/v1/invoices", "", map[string]string{"Origin": "http://localhost:3000", "Access-Control-Request-Method": "POST"}, "")
	if r.StatusCode != 204 || r.Header.Get("Access-Control-Allow-Origin") != "http://localhost:3000" {
		t.Fatalf("preflight = %d %v", r.StatusCode, r.Header)
	}
}

func TestSecurityHeadersOnProblems(t *testing.T) {
	e := newEnv(t)
	r := e.do("GET", "/api/v1/me", "", nil, "")
	if r.Header.Get("Content-Security-Policy") == "" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers = %v", r.Header)
	}
}

func TestTraceAndBaggageReachTheService(t *testing.T) {
	prev := otel.GetTextMapPropagator()
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}))
	tp := sdktrace.NewTracerProvider()
	prevTP := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	t.Cleanup(func() { otel.SetTextMapPropagator(prev); otel.SetTracerProvider(prevTP) })

	e := newEnv(t)
	h := otelhttp.NewHandler(e.h, "gw")
	req := httptest.NewRequest("GET", "/api/v1/invoices", nil)
	req.Header.Set("Authorization", "Bearer "+e.token("fiona@example.test"))
	req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
	req.Header.Set("baggage", "tenant.id=forged,secret=1")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	_, _, hdr, _, _ := e.invoice.seen.get()
	if tp := hdr.Get("Traceparent"); !strings.Contains(tp, "4bf92f3577b34da6a3ce929d0e0e4736") {
		t.Fatalf("traceparent = %q", tp)
	}
	bag := hdr.Get("Baggage")
	if !strings.Contains(bag, "tenant.id=acme") || !strings.Contains(bag, "user.id=sub-fiona") || strings.Contains(bag, "forged") || strings.Contains(bag, "secret") {
		t.Fatalf("baggage = %q", bag)
	}
}
