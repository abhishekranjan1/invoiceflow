package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

// fakeInvoiceAPI stands in for the invoice service: it keeps state, honours Idempotency-Key
// replays and answers a taken number with 409 invoice.duplicate_number.
type fakeInvoiceAPI struct {
	mu        sync.Mutex
	customers map[string]map[string]any // id -> customer
	invoices  map[string]map[string]any // id -> invoice
	replays   map[string]string         // idempotency key -> response body
	posts     int
	badHeader string // set when a request lacks principal headers or a POST lacks a key
}

func newFakeInvoiceAPI() *fakeInvoiceAPI {
	return &fakeInvoiceAPI{customers: map[string]map[string]any{}, invoices: map[string]map[string]any{}, replays: map[string]string{}}
}

func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "x", "title": code, "status": status, "code": code})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeInvoiceAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("X-Principal-Roles") != "admin" || r.Header.Get("X-Principal-Tenant") != "acme" || r.Header.Get("X-Principal-User") == "" {
		f.badHeader = "principal headers: " + r.Method + " " + r.URL.Path
	}
	key := r.Header.Get("Idempotency-Key")
	if r.Method == http.MethodPost {
		f.posts++
		if key == "" {
			f.badHeader = "no Idempotency-Key: " + r.URL.Path
		}
		if prev, ok := f.replays[key]; ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, prev)
			return
		}
	}
	reply := func(status int, v any) {
		b, _ := json.Marshal(v)
		f.replays[key] = string(b)
		writeJSON(w, status, v)
	}
	var body map[string]any
	if r.Method == http.MethodPost {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/v1/customers":
		c := map[string]any{"id": "cus_" + string(rune('A'+len(f.customers))), "name": body["name"], "email": body["email"]}
		f.customers[c["id"].(string)] = c
		reply(201, c)
	case r.Method == http.MethodGet && path == "/v1/customers":
		items := []any{}
		for _, c := range f.customers {
			if strings.Contains(c["name"].(string), r.URL.Query().Get("query")) {
				items = append(items, c)
			}
		}
		writeJSON(w, 200, map[string]any{"items": items})
	case r.Method == http.MethodPost && path == "/v1/invoices":
		for _, inv := range f.invoices {
			if inv["number"] == body["number"] {
				problem(w, 409, "invoice.duplicate_number")
				return
			}
		}
		total := int64(0)
		for _, l := range body["lines"].([]any) {
			lm := l.(map[string]any)
			total += int64(lm["quantity"].(float64)) * int64(lm["unit_price"].(map[string]any)["amount"].(float64))
		}
		inv := map[string]any{"id": "inv_" + body["number"].(string), "customer_id": body["customer_id"], "number": body["number"],
			"status": "open", "issue_date": body["issue_date"], "due_date": body["due_date"], "currency": body["currency"],
			"lines": body["lines"], "total": map[string]any{"amount": total, "currency": body["currency"]},
			"balance": map[string]any{"amount": total, "currency": body["currency"]}}
		f.invoices[inv["id"].(string)] = inv
		reply(201, inv)
	case r.Method == http.MethodGet && path == "/v1/invoices":
		items := []any{}
		for _, inv := range f.invoices {
			if inv["number"] == r.URL.Query().Get("number") {
				items = append(items, inv)
			}
		}
		writeJSON(w, 200, map[string]any{"items": items})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/payments"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "/v1/invoices/"), "/payments")
		inv, ok := f.invoices[id]
		if !ok {
			problem(w, 404, "invoice.not_found")
			return
		}
		if inv["status"] == "paid" {
			problem(w, 409, "invoice.not_payable")
			return
		}
		inv["status"] = "paid"
		inv["balance"] = map[string]any{"amount": 0, "currency": inv["currency"]}
		inv["payments"] = []any{body}
		reply(201, inv)
	default:
		problem(w, 404, "route.not_found")
	}
}

// newTestEnv wires both fake servers into a real Env built the way main builds it.
func newTestEnv(t *testing.T, invoiceURL, disputeURL string) *Env {
	t.Helper()
	return newEnv(invoiceURL, disputeURL, "acme", func() time.Time { return testNow }, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func (f *fakeInvoiceAPI) byNumber(n string) map[string]any {
	for _, inv := range f.invoices {
		if inv["number"] == n {
			return inv
		}
	}
	return nil
}

func TestRegistryRunsStepsInOrder(t *testing.T) {
	saved := steps
	defer func() { steps = saved }()
	steps = nil
	var got []string
	mk := func(n string) Step {
		return func(context.Context, *Env) error { got = append(got, n); return nil }
	}
	Register("c", 30, mk("c"))
	Register("a", 10, mk("a"))
	Register("b", 20, mk("b"))
	if err := Run(context.Background(), &Env{Log: slog.Default()}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, "") != "abc" {
		t.Fatalf("order = %v", got)
	}
}

func TestRegistryStopsAndNamesFailingStep(t *testing.T) {
	saved := steps
	defer func() { steps = saved }()
	steps = nil
	Register("boom", 1, func(context.Context, *Env) error { return io.ErrUnexpectedEOF })
	ran := false
	Register("after", 2, func(context.Context, *Env) error { ran = true; return nil })
	err := Run(context.Background(), &Env{Log: slog.Default()})
	if err == nil || !strings.Contains(err.Error(), "boom") || ran {
		t.Fatalf("err=%v ran=%v", err, ran)
	}
}

func TestInvoicesStepCreatesAtlasData(t *testing.T) {
	api := newFakeInvoiceAPI()
	srv := httptest.NewServer(api)
	defer srv.Close()
	env := newTestEnv(t, srv.URL, srv.URL)
	if err := invoicesStep(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	if api.badHeader != "" {
		t.Fatal(api.badHeader)
	}
	if len(api.customers) != 1 {
		t.Fatalf("customers = %d", len(api.customers))
	}
	for _, c := range api.customers {
		if c["name"] != "Atlas Supply" || c["email"] != "billing@atlas-supply.example" {
			t.Fatalf("customer = %v", c)
		}
	}
	cases := []struct {
		number string
		total  float64
		due    string
		status string
	}{
		{"INV-1039", 64000, "2026-11-11", "paid"},
		{"INV-1041", 125000, "2026-12-01", "open"},
		{"INV-1042", 87550, "2026-12-11", "open"},
	}
	for _, c := range cases {
		inv := api.byNumber(c.number)
		if inv == nil {
			t.Fatalf("%s missing", c.number)
		}
		if got := float64(inv["total"].(map[string]any)["amount"].(int64)); got != c.total {
			t.Errorf("%s total = %v, want %v", c.number, got, c.total)
		}
		if inv["currency"] != "USD" || inv["due_date"] != c.due || inv["status"] != c.status {
			t.Errorf("%s = %v", c.number, inv)
		}
		if env.IDs["invoice:"+c.number] != inv["id"] {
			t.Errorf("%s id not shared: %q", c.number, env.IDs["invoice:"+c.number])
		}
	}
	if env.IDs["customer"] == "" {
		t.Error("customer id not shared")
	}
}

func TestInvoicesStepTwiceChangesNothing(t *testing.T) {
	api := newFakeInvoiceAPI()
	srv := httptest.NewServer(api)
	defer srv.Close()
	for i := 0; i < 2; i++ {
		if err := invoicesStep(context.Background(), newTestEnv(t, srv.URL, srv.URL)); err != nil {
			t.Fatalf("run %d: %v", i+1, err)
		}
	}
	if len(api.customers) != 1 || len(api.invoices) != 3 {
		t.Fatalf("customers=%d invoices=%d", len(api.customers), len(api.invoices))
	}
}

// A replay with a fresh key space (the 409 path) must find the invoice by number and carry on.
func TestInvoicesStepRecoversFromDuplicateNumber(t *testing.T) {
	api := newFakeInvoiceAPI()
	srv := httptest.NewServer(api)
	defer srv.Close()
	if err := invoicesStep(context.Background(), newTestEnv(t, srv.URL, srv.URL)); err != nil {
		t.Fatal(err)
	}
	api.replays = map[string]string{} // the server forgot its keys
	env := newTestEnv(t, srv.URL, srv.URL)
	if err := invoicesStep(context.Background(), env); err != nil {
		t.Fatal(err)
	}
	if len(api.invoices) != 3 || env.IDs["invoice:INV-1042"] == "" {
		t.Fatalf("invoices=%d ids=%v", len(api.invoices), env.IDs)
	}
}

func TestInvoicesStepReportsServerFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { problem(w, 403, "auth.forbidden") }))
	defer srv.Close()
	err := invoicesStep(context.Background(), newTestEnv(t, srv.URL, srv.URL))
	if err == nil || !strings.Contains(err.Error(), "auth.forbidden") {
		t.Fatalf("err = %v", err)
	}
}
