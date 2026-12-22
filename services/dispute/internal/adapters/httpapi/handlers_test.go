package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/contracttest"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/idempotency"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app/fakes"
)

type rig struct {
	t       *testing.T
	handler http.Handler
}

func newRig(t *testing.T) *rig {
	t.Helper()
	mem := fakes.NewMemory()
	clk := clock.NewFake(at)
	svc := app.New(app.Deps{Repo: mem, Audit: mem, Events: mem, UoW: mem, Clock: clk, IDs: mem})
	router := NewRouter(svc, idempotency.NewMemory(clk))
	return &rig{t: t, handler: httpx.RequestContext(authx.Authenticate(authx.TrustedHeaderAuthenticator{Enabled: true})(router))}
}

// call sends one request as the given roles ("" = not signed in) and checks the response
// against the OpenAPI contract before returning it.
func (g *rig) call(method, path, roles, body string, hdr ...string) (*http.Response, []byte) {
	g.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if roles != "" {
		req.Header.Set("X-Principal-User", "usr_1")
		req.Header.Set("X-Principal-Tenant", "ten_1")
		req.Header.Set("X-Principal-Roles", roles)
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	g.handler.ServeHTTP(rec, req)
	resp := rec.Result()
	contracttest.AssertResponse(g.t, contracttest.LoadSpec(g.t, specPath), req, resp)
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		g.t.Fatal(err)
	}
	return resp, raw
}

func (g *rig) want(resp *http.Response, status int) {
	g.t.Helper()
	if resp.StatusCode != status {
		g.t.Fatalf("status = %d, want %d", resp.StatusCode, status)
	}
}

func decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return v
}

type problem struct {
	Status int    `json:"status"`
	Code   string `json:"code"`
}

const openBody = `{"reason":"damaged goods","amount":{"amount":5000,"currency":"USD"}}`

func (g *rig) openOne(invoice string) DisputeResponse {
	g.t.Helper()
	resp, raw := g.call("POST", "/v1/invoices/"+invoice+"/disputes", "finance", openBody)
	g.want(resp, http.StatusCreated)
	return decode[DisputeResponse](g.t, raw)
}

func TestOpenGetNoteReviewResolveFlow(t *testing.T) {
	g := newRig(t)
	d := g.openOne("inv_1")
	if d.State != "open" || d.InvoiceID != "inv_1" || d.OpenedBy != "usr_1" || len(d.Notes) != 0 {
		t.Fatalf("opened = %+v", d)
	}

	resp, raw := g.call("POST", "/v1/invoices/inv_2/disputes", "admin", openBody)
	g.want(resp, http.StatusCreated)
	if loc := resp.Header.Get("Location"); loc != "/v1/disputes/"+decode[DisputeResponse](t, raw).ID {
		t.Fatalf("Location = %q", loc)
	}
	if resp.Header.Get("ETag") == "" {
		t.Fatal("open response has no ETag")
	}

	resp, raw = g.call("GET", "/v1/disputes/"+d.ID, "viewer", "")
	g.want(resp, http.StatusOK)
	if resp.Header.Get("ETag") != `"1"` || decode[DisputeResponse](t, raw).ID != d.ID {
		t.Fatalf("get: etag %q body %s", resp.Header.Get("ETag"), raw)
	}

	resp, raw = g.call("POST", "/v1/disputes/"+d.ID+"/notes", "finance", `{"text":"called the customer"}`)
	g.want(resp, http.StatusCreated)
	if n := decode[DisputeResponse](t, raw).Notes; len(n) != 1 || n[0].Text != "called the customer" {
		t.Fatalf("notes = %+v", n)
	}

	resp, raw = g.call("POST", "/v1/disputes/"+d.ID+"/review", "finance", "")
	g.want(resp, http.StatusOK)
	if decode[DisputeResponse](t, raw).State != "under_review" || resp.Header.Get("ETag") == "" {
		t.Fatalf("review: %s", raw)
	}

	resp, raw = g.call("POST", "/v1/disputes/"+d.ID+"/resolve", "finance",
		`{"outcome":"settled","credit":{"amount":2000,"currency":"USD"}}`)
	g.want(resp, http.StatusOK)
	got := decode[DisputeResponse](t, raw)
	if got.State != "resolved" || got.Outcome != "settled" || got.Credit == nil || got.Credit.Amount != 2000 || got.ResolvedBy != "usr_1" {
		t.Fatalf("resolved = %+v", got)
	}
	if resp.Header.Get("ETag") == "" {
		t.Fatal("resolve response has no ETag")
	}
}

func TestStatusLookup(t *testing.T) {
	g := newRig(t)

	resp, raw := g.call("GET", "/v1/invoices/inv_9/dispute-status", "viewer", "")
	g.want(resp, http.StatusOK)
	if s := decode[StatusResponse](t, raw); s.State != "none" || s.DisputeID != "" || s.InvoiceID != "inv_9" {
		t.Fatalf("status without dispute = %+v (%s)", s, raw)
	}

	d := g.openOne("inv_9")
	resp, raw = g.call("GET", "/v1/invoices/inv_9/dispute-status", "collections_agent", "")
	g.want(resp, http.StatusOK)
	if s := decode[StatusResponse](t, raw); s.State != "open" || s.DisputeID != d.ID {
		t.Fatalf("status of open dispute = %+v", s)
	}

	g.call("POST", "/v1/disputes/"+d.ID+"/review", "finance", "")
	g.call("POST", "/v1/disputes/"+d.ID+"/resolve", "finance", `{"outcome":"rejected"}`)
	resp, raw = g.call("GET", "/v1/invoices/inv_9/dispute-status", "viewer", "")
	g.want(resp, http.StatusOK)
	if s := decode[StatusResponse](t, raw); s.State != "resolved" || s.DisputeID != d.ID {
		t.Fatalf("status of resolved dispute = %+v", s)
	}
}

// emptyStatus stands in for a service that reports no state at all; the handler must still say "none".
type emptyStatus struct{ *app.Service }

func (emptyStatus) StatusOf(_ context.Context, id string) (app.Status, error) {
	return app.Status{InvoiceID: id}, nil
}

func TestStatusDefaultsToNone(t *testing.T) {
	g := &rig{t: t, handler: httpx.RequestContext(authx.Authenticate(authx.TrustedHeaderAuthenticator{Enabled: true})(
		newRouter(emptyStatus{}, idempotency.NewMemory(clock.NewFake(at)))))}
	resp, raw := g.call("GET", "/v1/invoices/inv_3/dispute-status", "viewer", "")
	g.want(resp, http.StatusOK)
	if s := decode[StatusResponse](t, raw); s.State != "none" {
		t.Fatalf("state = %q, want none", s.State)
	}
}

func TestErrorPaths(t *testing.T) {
	g := newRig(t)
	d := g.openOne("inv_1")
	path := "/v1/disputes/" + d.ID

	cases := []struct {
		name, method, path, roles, body string
		status                          int
		code                            string
	}{
		{"unknown field", "POST", "/v1/invoices/inv_2/disputes", "finance",
			`{"reason":"x","amount":{"amount":1,"currency":"USD"},"extra":1}`, 400, "request.unknown_field"},
		{"not json", "POST", path + "/notes", "finance", `{`, 400, "request.invalid_json"},
		{"validation: empty reason", "POST", "/v1/invoices/inv_2/disputes", "finance",
			`{"reason":"","amount":{"amount":1,"currency":"USD"}}`, 422, "dispute.invalid_input"},
		{"validation: bad outcome", "POST", path + "/resolve", "finance", `{"outcome":"maybe"}`, 422, "dispute.invalid_input"},
		{"validation: settled without credit", "POST", path + "/resolve", "finance", `{"outcome":"settled"}`, 422, "dispute.invalid_input"},
		{"second dispute on the invoice", "POST", "/v1/invoices/inv_1/disputes", "finance", openBody, 409, "dispute.already_open"},
		{"unknown dispute", "GET", "/v1/disputes/dsp_nope", "viewer", "", 404, "dispute.not_found"},
		{"note on unknown dispute", "POST", "/v1/disputes/dsp_nope/notes", "finance", `{"text":"a"}`, 404, "dispute.not_found"},
		{"viewer cannot open", "POST", "/v1/invoices/inv_2/disputes", "viewer", openBody, 403, "auth.forbidden"},
		{"collections agent cannot resolve", "POST", path + "/resolve", "collections_agent", `{"outcome":"rejected"}`, 403, "auth.forbidden"},
		{"viewer cannot review", "POST", path + "/review", "viewer", "", 403, "auth.forbidden"},
		{"viewer cannot note", "POST", path + "/notes", "viewer", `{"text":"a"}`, 403, "auth.forbidden"},
		{"unknown role cannot read", "GET", path, "intern", "", 403, "auth.forbidden"},
		{"unauthenticated open", "POST", "/v1/invoices/inv_2/disputes", "", openBody, 401, "auth.unauthenticated"},
		{"unauthenticated read", "GET", path, "", "", 401, "auth.unauthenticated"},
		{"unauthenticated status", "GET", "/v1/invoices/inv_1/dispute-status", "", "", 401, "auth.unauthenticated"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g.t = t
			resp, raw := g.call(c.method, c.path, c.roles, c.body)
			g.want(resp, c.status)
			if p := decode[problem](t, raw); p.Code != c.code || p.Status != c.status {
				t.Fatalf("problem = %+v, want code %s", p, c.code)
			}
			if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/problem+json") {
				t.Fatalf("content type = %q", ct)
			}
		})
	}
}

func TestResolvedTwiceIsConflict(t *testing.T) {
	g := newRig(t)
	d := g.openOne("inv_1")
	path := "/v1/disputes/" + d.ID
	g.call("POST", path+"/review", "finance", "")
	resp, _ := g.call("POST", path+"/resolve", "finance", `{"outcome":"upheld"}`)
	g.want(resp, http.StatusOK)

	resp, raw := g.call("POST", path+"/resolve", "finance", `{"outcome":"upheld"}`)
	g.want(resp, http.StatusConflict)
	if p := decode[problem](t, raw); p.Code != "dispute.already_resolved" {
		t.Fatalf("code = %q", p.Code)
	}
	for _, step := range []struct{ path, body string }{{"/notes", `{"text":"late"}`}, {"/review", ""}} {
		resp, _ = g.call("POST", path+step.path, "finance", step.body)
		g.want(resp, http.StatusConflict)
	}
}

func TestReviewTwiceIsConflict(t *testing.T) {
	g := newRig(t)
	d := g.openOne("inv_1")
	g.call("POST", "/v1/disputes/"+d.ID+"/review", "finance", "")
	resp, raw := g.call("POST", "/v1/disputes/"+d.ID+"/review", "finance", "")
	g.want(resp, http.StatusConflict)
	if p := decode[problem](t, raw); p.Code != "dispute.invalid_transition" {
		t.Fatalf("code = %q", p.Code)
	}
}

func TestIdempotentOpen(t *testing.T) {
	g := newRig(t)
	resp, raw := g.call("POST", "/v1/invoices/inv_1/disputes", "finance", openBody, "Idempotency-Key", "k1")
	g.want(resp, http.StatusCreated)
	first := decode[DisputeResponse](t, raw)

	// Without the key this repeat would be 409 dispute.already_open.
	resp, raw = g.call("POST", "/v1/invoices/inv_1/disputes", "finance", openBody, "Idempotency-Key", "k1")
	g.want(resp, http.StatusCreated)
	if resp.Header.Get(idempotency.HeaderReplayed) != "true" || decode[DisputeResponse](t, raw).ID != first.ID {
		t.Fatalf("replay: header %q body %s", resp.Header.Get(idempotency.HeaderReplayed), raw)
	}

	resp, raw = g.call("POST", "/v1/invoices/inv_1/disputes", "finance", `{"reason":"other","amount":{"amount":1,"currency":"USD"}}`, "Idempotency-Key", "k1")
	g.want(resp, http.StatusUnprocessableEntity)
	if p := decode[problem](t, raw); p.Code != idempotency.CodeKeyReuse {
		t.Fatalf("code = %q", p.Code)
	}
}

func TestForbiddenCallerDoesNotReserveKey(t *testing.T) {
	g := newRig(t)
	resp, _ := g.call("POST", "/v1/invoices/inv_1/disputes", "viewer", openBody, "Idempotency-Key", "k2")
	g.want(resp, http.StatusForbidden)
	resp, _ = g.call("POST", "/v1/invoices/inv_1/disputes", "finance", openBody, "Idempotency-Key", "k2")
	g.want(resp, http.StatusCreated)
}

func (g *rig) list(query, roles string) (*http.Response, DisputeListResponse) {
	g.t.Helper()
	resp, raw := g.call("GET", "/v1/disputes"+query, roles, "")
	g.want(resp, http.StatusOK)
	return resp, decode[DisputeListResponse](g.t, raw)
}

func TestListDisputesPagingAndOrder(t *testing.T) {
	g := newRig(t)
	a, b, c := g.openOne("inv_1"), g.openOne("inv_2"), g.openOne("inv_3")
	_, p1 := g.list("?limit=2", "viewer")
	if len(p1.Items) != 2 || p1.Items[0].ID != c.ID || p1.Items[1].ID != b.ID || p1.NextCursor == "" {
		t.Fatalf("page 1 = %+v", p1)
	}
	if p1.Items[0].Notes == nil {
		t.Fatal("items must carry notes as an array")
	}
	_, p2 := g.list("?limit=2&cursor="+p1.NextCursor, "viewer")
	if len(p2.Items) != 1 || p2.Items[0].ID != a.ID || p2.NextCursor != "" {
		t.Fatalf("page 2 = %+v", p2)
	}
}

func TestListDisputesEmptyIsAnArray(t *testing.T) {
	g := newRig(t)
	resp, raw := g.call("GET", "/v1/disputes", "viewer", "")
	g.want(resp, http.StatusOK)
	if !strings.Contains(string(raw), `"items":[]`) {
		t.Fatalf("body = %s, want an empty items array", raw)
	}
}

func TestListDisputesStateFilter(t *testing.T) {
	g := newRig(t)
	a := g.openOne("inv_1")
	g.openOne("inv_2")
	g.call("POST", "/v1/disputes/"+a.ID+"/review", "finance", "")
	_, l := g.list("?state=under_review", "finance")
	if len(l.Items) != 1 || l.Items[0].ID != a.ID {
		t.Fatalf("under_review = %+v", l)
	}
	_, l = g.list("?state=open", "admin")
	if len(l.Items) != 1 || l.Items[0].ID == a.ID {
		t.Fatalf("open = %+v", l)
	}
	_, l = g.list("?state=resolved", "collections_agent")
	if len(l.Items) != 0 {
		t.Fatalf("resolved = %+v", l)
	}
}

func TestListDisputesQueryAndRoleErrors(t *testing.T) {
	g := newRig(t)
	cases := []struct {
		name, query, roles string
		status             int
		code               string
	}{
		{"bad state", "?state=closed", "viewer", 400, "dispute.invalid_input"},
		{"bad limit", "?limit=0", "viewer", 422, CodeInvalidLimit},
		{"limit too big", "?limit=201", "viewer", 422, CodeInvalidLimit},
		{"limit not a number", "?limit=x", "viewer", 422, CodeInvalidLimit},
		{"bad cursor", "?cursor=not-a-cursor", "viewer", 422, CodeInvalidCursor},
		{"unknown role", "", "intern", 403, "auth.forbidden"},
		{"no principal", "", "", 401, "auth.unauthenticated"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			g.t = t
			resp, raw := g.call("GET", "/v1/disputes"+c.query, c.roles, "")
			g.want(resp, c.status)
			if p := decode[problem](t, raw); p.Code != c.code || p.Status != c.status {
				t.Fatalf("problem = %+v, want code %s", p, c.code)
			}
		})
	}
}
