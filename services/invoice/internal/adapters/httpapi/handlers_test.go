package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/contracttest"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/idempotency"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app/fakes"
)

// ids makes 26-character suffixes, which the spec's id patterns require (the fake generator's
// short ids would fail the contract check).
type ids struct {
	mu sync.Mutex
	n  int
}

func (g *ids) New(prefix string) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	return fmt.Sprintf("%s%026d", prefix, g.n)
}

type api struct {
	t *testing.T
	h http.Handler
}

func newAPI(t *testing.T) *api {
	t.Helper()
	mem := fakes.NewMemory()
	clk := clock.NewFake(now)
	svc := app.New(app.Deps{Invoices: mem, Customers: mem, UoW: mem, Clock: clk, IDs: &ids{}})
	router := NewRouter(svc, idempotency.NewMemory(clk), clk)
	h := authx.Authenticate(authx.TrustedHeaderAuthenticator{Enabled: true})(router)
	return &api{t: t, h: h}
}

type result struct {
	Status int
	Header http.Header
	Body   []byte
}

func (r result) json(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("body %s: %v", r.Body, err)
	}
}

// do sends one request as a principal with the given roles ("" sends no principal), checks the
// response against the OpenAPI file, and returns it.
func (a *api) do(method, target, roles, key, body string) result {
	a.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, specServer+target, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if roles != "" {
		req.Header.Set("X-Principal-User", "u1")
		req.Header.Set("X-Principal-Tenant", "t1")
		req.Header.Set("X-Principal-Roles", roles)
	}
	if key != "" {
		req.Header.Set(idempotency.HeaderKey, key)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	res := rec.Result()
	contracttest.AssertResponse(a.t, contracttest.LoadSpec(a.t, specPath), httptest.NewRequest(method, specServer+target, nil), res)
	b, _ := io.ReadAll(res.Body)
	return result{Status: res.StatusCode, Header: res.Header, Body: b}
}

func (a *api) wantProblem(r result, status int, code string) errx.Problem {
	a.t.Helper()
	var p errx.Problem
	r.json(a.t, &p)
	if r.Status != status || p.Code != code {
		a.t.Fatalf("want %d %s, got %d %s: %s", status, code, r.Status, p.Code, r.Body)
	}
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
		a.t.Fatalf("content type %q", ct)
	}
	return p
}

func (a *api) customer(name string) CustomerResponse {
	a.t.Helper()
	r := a.do("POST", "/v1/customers", "finance", "", `{"name":"`+name+`","email":"ap@atlas.test"}`)
	if r.Status != 201 {
		a.t.Fatalf("create customer: %d %s", r.Status, r.Body)
	}
	var c CustomerResponse
	r.json(a.t, &c)
	return c
}

func invoiceBody(cus, number, due string) string {
	return fmt.Sprintf(`{"customer_id":%q,"number":%q,"issue_date":"2026-12-01","due_date":%q,"currency":"USD",
	"lines":[{"description":"Widgets","quantity":2,"unit_price":{"amount":50000,"currency":"USD"}}]}`, cus, number, due)
}

func (a *api) invoice(cus, number, due string) InvoiceResponse {
	a.t.Helper()
	r := a.do("POST", "/v1/invoices", "finance", "", invoiceBody(cus, number, due))
	if r.Status != 201 {
		a.t.Fatalf("create invoice: %d %s", r.Status, r.Body)
	}
	var inv InvoiceResponse
	r.json(a.t, &inv)
	return inv
}

func TestCustomerFlow(t *testing.T) {
	a := newAPI(t)
	c := a.customer("Atlas Supply")
	if c.Name != "Atlas Supply" || !strings.HasPrefix(c.ID, "cus_") {
		t.Fatalf("%+v", c)
	}
	r := a.do("GET", "/v1/customers/"+c.ID, "viewer", "", "")
	var got CustomerResponse
	r.json(t, &got)
	if r.Status != 200 || got.ID != c.ID {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	r = a.do("GET", "/v1/customers?query=atlas", "collections_agent", "", "")
	var list CustomerListResponse
	r.json(t, &list)
	if r.Status != 200 || len(list.Items) != 1 || list.NextCursor != "" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	a.wantProblem(a.do("GET", "/v1/customers/cus_"+strings.Repeat("0", 26), "viewer", "", ""), 404, app.CodeCustomerNotFound)
}

func TestInvoiceFlow(t *testing.T) {
	a := newAPI(t)
	c := a.customer("Atlas Supply")
	inv := a.invoice(c.ID, "INV-1042", "2026-12-10") // 1000.00 USD, due before "today"
	if inv.Status != "open" || inv.Total.Amount != 100000 || !inv.Overdue || inv.Number != "INV-1042" {
		t.Fatalf("%+v", inv)
	}
	r := a.do("GET", "/v1/invoices/"+inv.ID, "viewer", "", "")
	var got InvoiceResponse
	r.json(t, &got)
	if r.Status != 200 || got.ID != inv.ID {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	r = a.do("POST", "/v1/invoices/"+inv.ID+"/payments", "finance", "", `{"amount":{"amount":40000,"currency":"USD"}}`)
	r.json(t, &got)
	if r.Status != 201 || got.Status != "partially_paid" || got.Balance.Amount != 60000 || len(got.Payments) != 1 {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// Paying more than is owed is a validation error with its own code.
	a.wantProblem(a.do("POST", "/v1/invoices/"+inv.ID+"/payments", "admin", "", `{"amount":{"amount":99999999,"currency":"USD"}}`), 422, app.CodeInvalidAmount)

	r = a.do("POST", "/v1/invoices/"+inv.ID+"/payments", "finance", "", `{"amount":{"amount":60000,"currency":"USD"}}`)
	r.json(t, &got)
	if r.Status != 201 || got.Status != "paid" || got.Overdue {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	// A paid invoice cannot be voided or paid again.
	a.wantProblem(a.do("POST", "/v1/invoices/"+inv.ID+"/void", "finance", "", ""), 409, app.CodeInvalidTransition)

	other := a.invoice(c.ID, "INV-1043", "2026-12-31")
	r = a.do("POST", "/v1/invoices/"+other.ID+"/void", "admin", "", "")
	r.json(t, &got)
	if r.Status != 200 || got.Status != "void" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	a.wantProblem(a.do("POST", "/v1/invoices/"+other.ID+"/void", "admin", "", ""), 409, app.CodeInvalidTransition)
	a.wantProblem(a.do("POST", "/v1/invoices/"+other.ID+"/payments", "admin", "", `{"amount":{"amount":100,"currency":"USD"}}`), 409, app.CodeInvalidTransition)
	a.wantProblem(a.do("GET", "/v1/invoices/inv_"+strings.Repeat("0", 26), "viewer", "", ""), 404, app.CodeInvoiceNotFound)
}

func TestInvoiceListFiltersAndPaging(t *testing.T) {
	a := newAPI(t)
	c := a.customer("Atlas Supply")
	late := a.invoice(c.ID, "INV-1", "2026-12-01")
	a.invoice(c.ID, "INV-2", "2026-12-31")
	a.invoice(c.ID, "INV-3", "2026-12-31")

	var page InvoiceListResponse
	r := a.do("GET", "/v1/invoices?limit=2", "viewer", "", "")
	r.json(t, &page)
	if r.Status != 200 || len(page.Items) != 2 || page.NextCursor == "" {
		t.Fatalf("%d %s", r.Status, r.Body)
	}
	first := page.Items[0].ID
	r = a.do("GET", "/v1/invoices?limit=2&cursor="+page.NextCursor, "viewer", "", "")
	page = InvoiceListResponse{}
	r.json(t, &page)
	if r.Status != 200 || len(page.Items) != 1 || page.NextCursor != "" || page.Items[0].ID == first {
		t.Fatalf("%d %s", r.Status, r.Body)
	}

	r = a.do("GET", "/v1/invoices?overdue=true", "viewer", "", "")
	page = InvoiceListResponse{}
	r.json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != late.ID {
		t.Fatalf("overdue filter: %s", r.Body)
	}
	r = a.do("GET", "/v1/invoices?status=open&number=INV-2&customer_id="+c.ID, "viewer", "", "")
	page = InvoiceListResponse{}
	r.json(t, &page)
	if len(page.Items) != 1 || page.Items[0].Number != "INV-2" {
		t.Fatalf("filters: %s", r.Body)
	}
	r = a.do("GET", "/v1/invoices?status=paid", "viewer", "", "")
	if !strings.Contains(string(r.Body), `"items":[]`) {
		t.Fatalf("an empty page must encode items as []: %s", r.Body)
	}
}

func TestListQueryErrors(t *testing.T) {
	a := newAPI(t)
	for _, target := range []string{"/v1/invoices?limit=500", "/v1/invoices?limit=0", "/v1/invoices?limit=abc", "/v1/customers?limit=500"} {
		a.wantProblem(a.do("GET", target, "viewer", "", ""), 422, CodeInvalidLimit)
	}
	if r := a.do("GET", "/v1/invoices?limit=200", "viewer", "", ""); r.Status != 200 {
		t.Fatalf("the largest allowed limit must work: %d %s", r.Status, r.Body)
	}
	a.wantProblem(a.do("GET", "/v1/invoices?status=bogus", "viewer", "", ""), 422, app.CodeInvalidInput)
	p := a.wantProblem(a.do("GET", "/v1/invoices?overdue=maybe", "viewer", "", ""), 422, app.CodeInvalidInput)
	if len(p.Errors) != 1 || p.Errors[0].Field != "overdue" {
		t.Fatalf("%+v", p.Errors)
	}
	a.wantProblem(a.do("GET", "/v1/invoices?cursor=not-a-cursor", "viewer", "", ""), 422, CodeInvalidCursor)
	a.wantProblem(a.do("GET", "/v1/customers?cursor=!!!", "viewer", "", ""), 422, CodeInvalidCursor)
}

func TestBadBodies(t *testing.T) {
	a := newAPI(t)
	c := a.customer("Atlas Supply")
	a.wantProblem(a.do("POST", "/v1/customers", "finance", "", `{"name":"X","colour":"red"}`), 400, "request.unknown_field")
	a.wantProblem(a.do("POST", "/v1/invoices", "finance", "", `{"nope":1}`), 400, "request.unknown_field")
	a.wantProblem(a.do("POST", "/v1/customers", "finance", "", `{"name":`), 400, "request.invalid_json")
	a.wantProblem(a.do("POST", "/v1/customers", "finance", "", `{"name":""}`), 422, app.CodeInvalidInput)
	a.wantProblem(a.do("POST", "/v1/invoices/inv_"+strings.Repeat("0", 26)+"/payments", "finance", "", `{"amount":{"amount":1,"currency":"USD"},"x":1}`), 400, "request.unknown_field")
	// Number is required by the contract; the use case rejects an empty one.
	a.wantProblem(a.do("POST", "/v1/invoices", "finance", "", invoiceBody(c.ID, "", "2026-12-31")), 422, app.CodeInvalidInput)
	bad := strings.Replace(invoiceBody(c.ID, "INV-9", "2026-12-31"), "2026-12-01", "01/12/2026", 1)
	p := a.wantProblem(a.do("POST", "/v1/invoices", "finance", "", bad), 422, app.CodeInvalidInput)
	if len(p.Errors) != 1 || p.Errors[0].Field != "issue_date" {
		t.Fatalf("%+v", p.Errors)
	}
	unknownCustomer := invoiceBody("cus_"+strings.Repeat("0", 26), "INV-9", "2026-12-31")
	a.wantProblem(a.do("POST", "/v1/invoices", "finance", "", unknownCustomer), 404, app.CodeCustomerNotFound)
}

func TestDuplicateNumber(t *testing.T) {
	a := newAPI(t)
	c := a.customer("Atlas Supply")
	a.invoice(c.ID, "INV-1042", "2026-12-31")
	a.wantProblem(a.do("POST", "/v1/invoices", "finance", "", invoiceBody(c.ID, "INV-1042", "2026-12-31")), 409, app.CodeDuplicateNumber)
}

func TestRoles(t *testing.T) {
	a := newAPI(t)
	c := a.customer("Atlas Supply")
	inv := a.invoice(c.ID, "INV-1", "2026-12-31")
	writes := []struct{ method, target, body string }{
		{"POST", "/v1/customers", `{"name":"Z"}`},
		{"POST", "/v1/invoices", invoiceBody(c.ID, "INV-2", "2026-12-31")},
		{"POST", "/v1/invoices/" + inv.ID + "/payments", `{"amount":{"amount":1,"currency":"USD"}}`},
		{"POST", "/v1/invoices/" + inv.ID + "/void", ""},
	}
	for _, w := range writes {
		for _, roles := range []string{"viewer", "collections_agent", "viewer,collections_agent"} {
			a.wantProblem(a.do(w.method, w.target, roles, "", w.body), 403, "auth.forbidden")
		}
		a.wantProblem(a.do(w.method, w.target, "", "", w.body), 401, "auth.unauthenticated")
	}
	reads := []string{"/v1/customers", "/v1/customers/" + c.ID, "/v1/invoices", "/v1/invoices/" + inv.ID}
	for _, target := range reads {
		for _, roles := range []string{"viewer", "finance", "collections_agent", "admin"} {
			if r := a.do("GET", target, roles, "", ""); r.Status != 200 {
				t.Fatalf("%s as %s: %d %s", target, roles, r.Status, r.Body)
			}
		}
		a.wantProblem(a.do("GET", target, "", "", ""), 401, "auth.unauthenticated")
		a.wantProblem(a.do("GET", target, "billing_intern", "", ""), 403, "auth.forbidden")
	}
	if r := a.do("POST", "/v1/customers", "admin", "", `{"name":"Z"}`); r.Status != 201 {
		t.Fatalf("admin may write: %d %s", r.Status, r.Body)
	}
}

func TestIdempotentReplay(t *testing.T) {
	a := newAPI(t)
	c := a.customer("Atlas Supply")
	body := invoiceBody(c.ID, "INV-7", "2026-12-31")
	first := a.do("POST", "/v1/invoices", "finance", "key-1", body)
	if first.Status != 201 || first.Header.Get(idempotency.HeaderReplayed) != "" {
		t.Fatalf("first: %d %v", first.Status, first.Header)
	}
	again := a.do("POST", "/v1/invoices", "finance", "key-1", body)
	if again.Status != 201 || again.Header.Get(idempotency.HeaderReplayed) != "true" || string(again.Body) != string(first.Body) {
		t.Fatalf("replay: %d %v %s", again.Status, again.Header, again.Body)
	}
	// Only one invoice exists; a second create would have been a duplicate number.
	var page InvoiceListResponse
	a.do("GET", "/v1/invoices", "viewer", "", "").json(t, &page)
	if len(page.Items) != 1 {
		t.Fatalf("want 1 invoice, got %d", len(page.Items))
	}
	// The same key with another body is refused, not replayed.
	a.wantProblem(a.do("POST", "/v1/invoices", "finance", "key-1", invoiceBody(c.ID, "INV-8", "2026-12-31")), 422, idempotency.CodeKeyReuse)

	// An error answer is replayed too.
	e1 := a.do("POST", "/v1/invoices", "finance", "key-2", body)
	e2 := a.do("POST", "/v1/invoices", "finance", "key-2", body)
	a.wantProblem(e1, 409, app.CodeDuplicateNumber)
	a.wantProblem(e2, 409, app.CodeDuplicateNumber)
	if e2.Header.Get(idempotency.HeaderReplayed) != "true" {
		t.Fatal("the replayed error must carry Idempotent-Replayed")
	}
	// A forbidden caller never reaches the store, so the key stays free for a real writer.
	a.wantProblem(a.do("POST", "/v1/customers", "viewer", "key-3", `{"name":"Q"}`), 403, "auth.forbidden")
	if r := a.do("POST", "/v1/customers", "finance", "key-3", `{"name":"Q"}`); r.Status != 201 || r.Header.Get(idempotency.HeaderReplayed) != "" {
		t.Fatalf("%d %v", r.Status, r.Header)
	}
}
