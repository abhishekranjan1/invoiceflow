package invoice

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/resilience"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

// fake is a stand-in invoice service that records what it was asked.
type fake struct {
	mu        sync.Mutex
	queries   []string // raw query of each invoice list call
	customers map[string]int
	headers   []http.Header
	handler   http.HandlerFunc
}

func (f *fake) serve(t *testing.T) *Client {
	t.Helper()
	f.customers = map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.headers = append(f.headers, r.Header.Clone())
		f.mu.Unlock()
		f.handler(w, r)
	}))
	t.Cleanup(srv.Close)
	fast := resilience.Policy{MaxAttempts: 1}
	return New(Config{BaseURL: srv.URL + "/", UserID: "svc-collections", TenantID: "t1"}, httpclient.WithRetryPolicy(fast))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, fmt.Sprintf(`{"type":"x","title":"t","status":%d,"code":%q}`, status, code))
}

func inv(id, cust string) map[string]any {
	return map[string]any{
		"id": id, "customer_id": cust, "number": "INV-" + id, "status": "open",
		"due_date": "2026-11-01", "overdue": true,
		"balance": map[string]any{"amount": 12345, "currency": "EUR"},
	}
}

func (f *fake) route(pages func(r *http.Request) any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/invoices":
			f.mu.Lock()
			f.queries = append(f.queries, r.URL.RawQuery)
			f.mu.Unlock()
			writeJSON(w, pages(r))
		case len(r.URL.Path) > len("/v1/customers/") && r.URL.Path[:14] == "/v1/customers/":
			id := r.URL.Path[14:]
			f.mu.Lock()
			f.customers[id]++
			f.mu.Unlock()
			if id == "gone" {
				problem(w, 404, "customer.not_found")
				return
			}
			if id == "broken" {
				problem(w, 500, "internal")
				return
			}
			writeJSON(w, map[string]string{"id": id, "name": "Name " + id, "email": id + "@example.test"})
		default:
			http.NotFound(w, r)
		}
	}
}

func TestGetMapsInvoiceAndCustomer(t *testing.T) {
	f := &fake{}
	f.handler = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/invoices/i1" {
			writeJSON(w, inv("i1", "c1"))
			return
		}
		f.route(nil)(w, r)
	}
	c := f.serve(t)
	got, err := c.Get(context.Background(), "i1")
	if err != nil {
		t.Fatal(err)
	}
	want := policy.InvoiceInfo{
		ID: "i1", Number: "INV-i1", CustomerID: "c1", CustomerName: "Name c1", CustomerEmail: "c1@example.test",
		Status: policy.InvoiceOpen, Balance: policy.Money{Amount: 12345, Currency: "EUR"},
		DueDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
	}
	if got != want {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

func TestGetNotFoundPassesThrough(t *testing.T) {
	f := &fake{}
	f.handler = func(w http.ResponseWriter, r *http.Request) { problem(w, 404, "invoice.not_found") }
	c := f.serve(t)
	_, err := c.Get(context.Background(), "nope")
	ae, ok := errx.As(err)
	if !ok || ae.Kind != errx.KindNotFound || ae.Code != "invoice.not_found" {
		t.Fatalf("got %v", err)
	}
}

func TestUnavailableIsReturned(t *testing.T) {
	f := &fake{}
	f.handler = func(w http.ResponseWriter, r *http.Request) { problem(w, 503, "invoice.unavailable") }
	c := f.serve(t)
	_, err := c.ListOverdue(context.Background(), time.Now())
	if errx.KindOf(err) != errx.KindUnavailable || !errx.IsRetryable(err) {
		t.Fatalf("got %v", err)
	}
}

func TestListOverdueQueryAndPagination(t *testing.T) {
	f := &fake{}
	f.handler = f.route(func(r *http.Request) any {
		switch r.URL.Query().Get("cursor") {
		case "":
			return map[string]any{"items": []any{inv("1", "c1"), inv("2", "c2")}, "next_cursor": "p2"}
		case "p2":
			return map[string]any{"items": []any{inv("3", "c1")}, "next_cursor": ""}
		}
		t.Errorf("unexpected cursor %q", r.URL.Query().Get("cursor"))
		return map[string]any{"items": []any{}}
	})
	c := f.serve(t)
	got, err := c.ListOverdue(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].ID != "1" || got[2].ID != "3" {
		t.Fatalf("got %+v", got)
	}
	if len(f.queries) != 2 {
		t.Fatalf("list calls = %v", f.queries)
	}
	for _, q := range f.queries {
		v := mustParse(t, q)
		if v.Get("overdue") != "true" || v.Get("limit") != "200" {
			t.Errorf("query %q", q)
		}
	}
	if mustParse(t, f.queries[1]).Get("cursor") != "p2" {
		t.Errorf("second page query %q", f.queries[1])
	}
	// Customers are looked up once each per call, however many invoices share them.
	if f.customers["c1"] != 1 || f.customers["c2"] != 1 {
		t.Errorf("customer lookups = %v", f.customers)
	}
	if got[2].CustomerEmail != "c1@example.test" || got[1].CustomerName != "Name c2" {
		t.Errorf("customer fields not filled: %+v", got)
	}
}

func TestMissingCustomerLeavesFieldsEmpty(t *testing.T) {
	f := &fake{}
	f.handler = f.route(func(*http.Request) any {
		return map[string]any{"items": []any{inv("1", "gone")}, "next_cursor": ""}
	})
	c := f.serve(t)
	got, err := c.ListOverdue(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].CustomerName != "" || got[0].CustomerEmail != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestOtherCustomerErrorIsReturned(t *testing.T) {
	f := &fake{}
	f.handler = f.route(func(*http.Request) any {
		return map[string]any{"items": []any{inv("1", "broken")}, "next_cursor": ""}
	})
	c := f.serve(t)
	if _, err := c.ListOverdue(context.Background(), time.Now()); err == nil {
		t.Fatal("want an error")
	}
}

func TestSendsServicePrincipalOnEveryRequest(t *testing.T) {
	f := &fake{}
	f.handler = f.route(func(*http.Request) any {
		return map[string]any{"items": []any{inv("1", "c1")}, "next_cursor": ""}
	})
	c := f.serve(t)
	if _, err := c.ListOverdue(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(f.headers) != 2 { // the list and one customer
		t.Fatalf("requests = %d", len(f.headers))
	}
	for _, h := range f.headers {
		if h.Get(httpclient.HeaderPrincipalUser) != "svc-collections" ||
			h.Get(httpclient.HeaderPrincipalTenant) != "t1" ||
			h.Get(httpclient.HeaderPrincipalRoles) != "admin" {
			t.Errorf("principal headers: %v", h)
		}
	}
}

func TestBadDueDateIsAnError(t *testing.T) {
	f := &fake{}
	f.handler = f.route(func(*http.Request) any {
		i := inv("1", "c1")
		i["due_date"] = "tomorrow"
		return map[string]any{"items": []any{i}, "next_cursor": ""}
	})
	c := f.serve(t)
	if _, err := c.ListOverdue(context.Background(), time.Now()); err == nil {
		t.Fatal("want an error")
	}
}

func mustParse(t *testing.T, q string) url.Values {
	t.Helper()
	v, err := url.ParseQuery(q)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
