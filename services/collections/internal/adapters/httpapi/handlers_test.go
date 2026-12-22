package httpapi_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/contracttest"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/adapters/httpapi"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app/fakes"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

const (
	specPath = "../../../../../api/openapi/collections.yaml"
	invID    = "inv_01J9ZQ3V8K2M4N5P6R7S8T9W0X"
	otherInv = "inv_01J9ZQ3V8K2M4N5P6R7S8T9W1Y"
)

var day0 = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

// allowAll is a policy that lets every reminder through.
type allowAll struct{}

func (allowAll) Evaluate(context.Context, domain.Reminder) (domain.Decision, error) {
	return domain.Allow{}, nil
}

type env struct {
	srv  *httptest.Server
	spec *openapi3.T
	clk  *clock.Fake
	mem  *fakes.Memory
}

func newEnv(t *testing.T, settable bool) *env {
	t.Helper()
	e := &env{
		spec: contracttest.LoadSpec(t, specPath),
		clk:  clock.NewFake(day0.Add(2 * 24 * time.Hour)), // two days overdue: step 1 is due
		mem:  fakes.NewMemory(),
	}
	inv := fakes.NewInvoices(policy.InvoiceInfo{
		ID: invID, Number: "INV-1", CustomerID: "cus_1", CustomerName: "Acme Ltd", CustomerEmail: "ap@acme.test",
		Status: policy.InvoiceOpen, Balance: policy.Money{Amount: 5000, Currency: "USD"}, DueDate: day0,
	})
	svc, err := app.New(app.Deps{Plans: e.mem, UoW: e.mem, Invoices: inv, Policy: allowAll{}, Clock: e.clk}, app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	var ctl httpapi.ClockControl
	if settable {
		ctl = e.clk
	}
	h := httpapi.NewRouter(httpapi.Deps{
		Service: svc, Clock: ctl, Auth: authx.TrustedHeaderAuthenticator{Enabled: true},
	})
	e.srv = httptest.NewServer(h)
	t.Cleanup(e.srv.Close)
	return e
}

// do sends a request as the given roles (none = no principal headers) and checks the response
// against the OpenAPI file.
func (e *env) do(t *testing.T, method, path, roles, body string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if roles != "" {
		req.Header.Set("X-Principal-User", "usr_1")
		req.Header.Set("X-Principal-Tenant", "ten_1")
		req.Header.Set("X-Principal-Roles", roles)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	// Validate against the spec using the server-relative URL the spec's router understands.
	vreq := req.Clone(context.Background())
	vreq.URL.Host, vreq.URL.Scheme = "localhost:8083", "http"
	vreq.Host = "localhost:8083"
	contracttest.AssertResponse(t, e.spec, vreq, resp)
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, b
}

// run starts a run as admin and stops the test when it does not succeed.
func (e *env) run(t *testing.T) {
	t.Helper()
	if resp, body := e.do(t, http.MethodPost, "/v1/admin/reminder-runs", "admin", ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("run: status %d: %s", resp.StatusCode, body)
	}
}

func decode(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("body %q: %v", b, err)
	}
}

type runBody struct{ Planned, Allowed, Suppressed, Deferred int }

func TestRunRequiresAdmin(t *testing.T) {
	e := newEnv(t, false)
	for roles, want := range map[string]int{
		"": http.StatusUnauthorized, "viewer": http.StatusForbidden, "finance": http.StatusForbidden,
		"collections_agent": http.StatusForbidden, "admin": http.StatusOK,
	} {
		resp, body := e.do(t, http.MethodPost, "/v1/admin/reminder-runs", roles, "")
		if resp.StatusCode != want {
			t.Errorf("roles %q: status %d, want %d (%s)", roles, resp.StatusCode, want, body)
		}
	}
}

func TestRunPlansThenSendsAndCounts(t *testing.T) {
	e := newEnv(t, false)
	resp, body := e.do(t, http.MethodPost, "/v1/admin/reminder-runs", "admin", "")
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var got struct {
		Planned, Allowed, Suppressed, Deferred *int
	}
	decode(t, body, &got)
	for name, p := range map[string]*int{"planned": got.Planned, "allowed": got.Allowed, "suppressed": got.Suppressed, "deferred": got.Deferred} {
		if p == nil {
			t.Fatalf("field %s missing in %s", name, body)
		}
	}
	if *got.Planned != 1 || *got.Allowed != 1 || *got.Suppressed != 0 || *got.Deferred != 0 {
		t.Fatalf("counts = %s, want planned 1 allowed 1", body)
	}
	if n := len(e.mem.Sent()); n != 1 {
		t.Fatalf("send commands = %d, want 1", n)
	}
	// A second run plans nothing new.
	_, body = e.do(t, http.MethodPost, "/v1/admin/reminder-runs", "admin", "")
	decode(t, body, &got)
	if *got.Planned != 0 || *got.Allowed != 0 {
		t.Fatalf("second run = %s, want all zero", body)
	}
}

func TestInvoiceRemindersTimeline(t *testing.T) {
	e := newEnv(t, false)
	for _, roles := range []string{"viewer", "finance", "collections_agent", "admin"} {
		resp, body := e.do(t, http.MethodGet, "/v1/invoices/"+invID+"/reminders", roles, "")
		if resp.StatusCode != 200 {
			t.Fatalf("%s: status %d: %s", roles, resp.StatusCode, body)
		}
	}
	e.run(t)
	_, body := e.do(t, http.MethodGet, "/v1/invoices/"+invID+"/reminders", "viewer", "")
	var got struct {
		InvoiceID string `json:"invoice_id"`
		Items     []struct {
			Step  int    `json:"step"`
			State string `json:"state"`
			DueAt string `json:"due_at"`
		} `json:"items"`
	}
	decode(t, body, &got)
	if got.InvoiceID != invID || len(got.Items) != 3 {
		t.Fatalf("timeline = %s, want 3 steps for %s", body, invID)
	}
	if got.Items[0].Step != 1 || got.Items[0].State != "sending" || got.Items[1].State != "scheduled" {
		t.Fatalf("states = %s", body)
	}
	if _, err := time.Parse(time.RFC3339, got.Items[0].DueAt); err != nil {
		t.Fatalf("due_at %q is not RFC 3339: %v", got.Items[0].DueAt, err)
	}
}

func TestInvoiceWithoutPlanGivesEmptyList(t *testing.T) {
	e := newEnv(t, false)
	_, body := e.do(t, http.MethodGet, "/v1/invoices/"+otherInv+"/reminders", "viewer", "")
	if !strings.Contains(string(body), `"items":[]`) {
		t.Fatalf("want an empty items list, got %s", body)
	}
}

func TestInvoiceRemindersShowSuppression(t *testing.T) {
	e := newEnv(t, false)
	e.run(t)
	// Park step 2 the way the policy chain does, then read it back through the API.
	ctx := tenantCtx()
	rs, err := e.mem.ListForInvoice(ctx, invID)
	if err != nil {
		t.Fatal(err)
	}
	r := rs[1]
	resume := day0.Add(9 * 24 * time.Hour)
	if err := r.Suppress("outside_business_hours", resume); err != nil {
		t.Fatal(err)
	}
	if err := e.mem.Save(ctx, r); err != nil {
		t.Fatal(err)
	}
	_, body := e.do(t, http.MethodGet, "/v1/invoices/"+invID+"/reminders", "viewer", "")
	var got struct {
		Items []map[string]any `json:"items"`
	}
	decode(t, body, &got)
	it := got.Items[1]
	if it["state"] != "suppressed" || it["suppression_reason"] != "outside_business_hours" || it["resume_at"] != resume.Format(time.RFC3339) {
		t.Fatalf("suppressed item = %v", it)
	}
	if _, has := got.Items[0]["suppression_reason"]; has {
		t.Fatalf("a reminder that is not suppressed must not carry a reason: %v", got.Items[0])
	}
}

func TestInvoiceIDMustLookRight(t *testing.T) {
	e := newEnv(t, false)
	resp, body := e.do(t, http.MethodGet, "/v1/invoices/not-an-id/reminders", "viewer", "")
	_ = body
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d, want 400", resp.StatusCode)
	}
}

func TestPlansListAndFilter(t *testing.T) {
	e := newEnv(t, false)
	if resp, body := e.do(t, http.MethodGet, "/v1/reminder-plans", "finance", ""); resp.StatusCode != 200 || !strings.Contains(string(body), `"items":[]`) {
		t.Fatalf("empty list: %d %s", resp.StatusCode, body)
	}
	e.run(t)
	_, body := e.do(t, http.MethodGet, "/v1/reminder-plans?status=active", "viewer", "")
	var got struct {
		Items []struct {
			ID         string `json:"id"`
			InvoiceID  string `json:"invoice_id"`
			Status     string `json:"status"`
			NextStep   int    `json:"next_step"`
			NextSendAt string `json:"next_send_at"`
		} `json:"items"`
		NextCursor *string `json:"next_cursor"`
	}
	decode(t, body, &got)
	if len(got.Items) != 1 || got.Items[0].InvoiceID != invID || got.Items[0].Status != "active" || got.Items[0].NextStep != 2 || got.Items[0].NextSendAt == "" {
		t.Fatalf("plans = %s", body)
	}
	if got.NextCursor != nil {
		t.Fatalf("one page: next_cursor should be absent, got %s", body)
	}
	_, body = e.do(t, http.MethodGet, "/v1/reminder-plans?status=completed", "viewer", "")
	if !strings.Contains(string(body), `"items":[]`) {
		t.Fatalf("completed filter: %s", body)
	}
	if resp, _ := e.do(t, http.MethodGet, "/v1/reminder-plans?status=bogus", "viewer", ""); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad status filter: %d, want 400", resp.StatusCode)
	}
	if resp, _ := e.do(t, http.MethodGet, "/v1/reminder-plans?limit=0", "viewer", ""); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("limit 0: %d, want 400", resp.StatusCode)
	}
	if resp, _ := e.do(t, http.MethodGet, "/v1/reminder-plans?cursor=%21%21", "viewer", ""); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad cursor: %d, want 400", resp.StatusCode)
	}
	if resp, _ := e.do(t, http.MethodGet, "/v1/reminder-plans", "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no principal: %d, want 401", resp.StatusCode)
	}
}

func TestPlansPaging(t *testing.T) {
	e2 := newPagingEnv(t) // three invoices, so three plans
	_, body := e2.do(t, http.MethodGet, "/v1/reminder-plans?limit=2", "viewer", "")
	var p1 struct {
		Items []struct {
			InvoiceID string `json:"invoice_id"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	decode(t, body, &p1)
	if len(p1.Items) != 2 || p1.NextCursor == "" {
		t.Fatalf("page 1 = %s", body)
	}
	_, body = e2.do(t, http.MethodGet, "/v1/reminder-plans?limit=2&cursor="+p1.NextCursor, "viewer", "")
	var p2 struct {
		Items []struct {
			InvoiceID string `json:"invoice_id"`
		} `json:"items"`
		NextCursor string `json:"next_cursor"`
	}
	decode(t, body, &p2)
	if len(p2.Items) != 1 || p2.NextCursor != "" || p2.Items[0].InvoiceID == p1.Items[0].InvoiceID || p2.Items[0].InvoiceID == p1.Items[1].InvoiceID {
		t.Fatalf("page 2 = %s", body)
	}
}

func newPagingEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, false)
	// Rebuild with three invoices.
	e.srv.Close()
	mem := fakes.NewMemory()
	e.mem = mem
	var infos []policy.InvoiceInfo
	for _, id := range []string{invID, otherInv, "inv_01J9ZQ3V8K2M4N5P6R7S8T9W2Z"} {
		infos = append(infos, policy.InvoiceInfo{
			ID: id, Number: "N-" + id, CustomerID: "cus_1", CustomerName: "Acme", Status: policy.InvoiceOpen,
			Balance: policy.Money{Amount: 100, Currency: "USD"}, DueDate: day0,
		})
	}
	svc, err := app.New(app.Deps{Plans: mem, UoW: mem, Invoices: fakes.NewInvoices(infos...), Policy: allowAll{}, Clock: e.clk}, app.Options{})
	if err != nil {
		t.Fatal(err)
	}
	e.srv = httptest.NewServer(httpapi.NewRouter(httpapi.Deps{Service: svc, Auth: authx.TrustedHeaderAuthenticator{Enabled: true}}))
	t.Cleanup(e.srv.Close)
	e.run(t)
	return e
}

func TestClockRouteNotSettableInSystemMode(t *testing.T) {
	e := newEnv(t, false)
	resp, body := e.do(t, http.MethodPut, "/v1/admin/clock", "admin", `{"now":"2026-12-30T10:00:00Z"}`)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(string(body), `"code":"clock.not_settable"`) {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
}

func TestClockSetsFakeAndMovesDueReminders(t *testing.T) {
	e := newEnv(t, true)
	if resp, _ := e.do(t, http.MethodPut, "/v1/admin/clock", "viewer", `{"now":"2026-12-30T10:00:00Z"}`); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer: %d, want 403", resp.StatusCode)
	}
	if resp, _ := e.do(t, http.MethodPut, "/v1/admin/clock", "", `{"now":"2026-12-30T10:00:00Z"}`); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d, want 401", resp.StatusCode)
	}
	resp, body := e.do(t, http.MethodPut, "/v1/admin/clock", "admin", `{"now":"2026-12-30T10:00:00Z"}`)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	var echo struct{ Now string }
	decode(t, body, &echo)
	want := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	if echo.Now != want.Format(time.RFC3339) || !e.clk.Now().Equal(want) {
		t.Fatalf("echo %q, clock %v, want %v", echo.Now, e.clk.Now(), want)
	}
	// 29 days overdue: all three steps are due, so one reminder goes out and two are superseded.
	_, body = e.do(t, http.MethodPost, "/v1/admin/reminder-runs", "admin", "")
	var run runBody
	decode(t, body, &run)
	if run.Planned != 1 || run.Allowed != 1 {
		t.Fatalf("run after clock move = %s", body)
	}
}

func TestClockRejectsBadBodies(t *testing.T) {
	e := newEnv(t, true)
	cases := map[string]struct {
		body string
		want int
	}{
		"not json":      {`{`, 400},
		"unknown field": {`{"now":"2026-12-30T10:00:00Z","x":1}`, 400},
		"bad time":      {`{"now":"yesterday"}`, 400},
		"missing now":   {`{}`, 422},
	}
	for name, c := range cases {
		resp, body := e.do(t, http.MethodPut, "/v1/admin/clock", "admin", c.body)
		if resp.StatusCode != c.want {
			t.Errorf("%s: status %d, want %d (%s)", name, resp.StatusCode, c.want, body)
		}
	}
	req, _ := http.NewRequest(http.MethodPut, e.srv.URL+"/v1/admin/clock", strings.NewReader(`{"now":"2026-12-30T10:00:00Z"}`))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("X-Principal-User", "u")
	req.Header.Set("X-Principal-Tenant", "t")
	req.Header.Set("X-Principal-Roles", "admin")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("text/plain: %d, want 415", resp.StatusCode)
	}
}

func tenantCtx() context.Context { return reqctx.WithTenantID(context.Background(), "ten_1") }

type reminderItem struct {
	ID        string `json:"id"`
	InvoiceID string `json:"invoice_id"`
	Step      int    `json:"step"`
	DueAt     string `json:"due_at"`
	State     string `json:"state"`
}

type reminderPage struct {
	Items      []reminderItem `json:"items"`
	NextCursor string         `json:"next_cursor"`
}

func TestRemindersListIsEmptyBeforeAnyPlan(t *testing.T) {
	e := newEnv(t, false)
	resp, body := e.do(t, http.MethodGet, "/v1/reminders", "viewer", "")
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"items":[]`) || strings.Contains(string(body), "next_cursor") {
		t.Fatalf("empty list: %d %s", resp.StatusCode, body)
	}
}

func TestRemindersListPagesLatestDueFirst(t *testing.T) {
	e := newPagingEnv(t) // three invoices, three reminders each, step 1 of each is sending
	var all []reminderItem
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 5 {
			t.Fatal("paging never ended")
		}
		path := "/v1/reminders?limit=4"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		resp, body := e.do(t, http.MethodGet, path, "collections_agent", "")
		if resp.StatusCode != 200 {
			t.Fatalf("status %d: %s", resp.StatusCode, body)
		}
		var p reminderPage
		decode(t, body, &p)
		all = append(all, p.Items...)
		if p.NextCursor == "" {
			break
		}
		if len(p.Items) != 4 {
			t.Fatalf("a page with a next_cursor held %d items, want 4", len(p.Items))
		}
		cursor = p.NextCursor
	}
	if len(all) != 9 {
		t.Fatalf("got %d reminders over all pages, want 9", len(all))
	}
	seen := map[string]bool{}
	for i, r := range all {
		if seen[r.ID] || r.InvoiceID == "" {
			t.Fatalf("item %d = %+v: repeated or without an invoice_id", i, r)
		}
		seen[r.ID] = true
		if i > 0 {
			prev := all[i-1]
			if r.DueAt > prev.DueAt || (r.DueAt == prev.DueAt && r.ID >= prev.ID) {
				t.Fatalf("order broken between %+v and %+v", prev, r)
			}
		}
	}
	if all[0].Step != 3 || all[8].Step != 1 {
		t.Fatalf("first %+v, last %+v: want step 3 first and step 1 last", all[0], all[8])
	}
}

func TestRemindersListStateFilterAndRoles(t *testing.T) {
	e := newPagingEnv(t)
	for state, want := range map[string]int{"sending": 3, "scheduled": 6, "sent": 0, "failed": 0, "suppressed": 0} {
		resp, body := e.do(t, http.MethodGet, "/v1/reminders?state="+state, "viewer", "")
		var p reminderPage
		decode(t, body, &p)
		if resp.StatusCode != 200 || len(p.Items) != want {
			t.Errorf("state %s: status %d, %d items, want %d (%s)", state, resp.StatusCode, len(p.Items), want, body)
		}
		for _, it := range p.Items {
			if it.State != state {
				t.Errorf("state %s returned %+v", state, it)
			}
		}
	}
	for _, roles := range []string{"viewer", "finance", "collections_agent", "admin"} {
		if resp, body := e.do(t, http.MethodGet, "/v1/reminders", roles, ""); resp.StatusCode != 200 {
			t.Errorf("%s: %d %s", roles, resp.StatusCode, body)
		}
	}
	if resp, _ := e.do(t, http.MethodGet, "/v1/reminders", "intern", ""); resp.StatusCode != http.StatusForbidden {
		t.Errorf("unknown role: %d, want 403", resp.StatusCode)
	}
	if resp, _ := e.do(t, http.MethodGet, "/v1/reminders", "", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("no principal: %d, want 401", resp.StatusCode)
	}
}

func TestRemindersListQueryErrors(t *testing.T) {
	e := newEnv(t, false)
	for name, q := range map[string]string{
		"bad state": "state=bogus", "limit 0": "limit=0", "limit 201": "limit=201", "limit text": "limit=x",
		"cursor garbage": "cursor=%21%21", "cursor not ours": "cursor=MQ",
	} {
		resp, body := e.do(t, http.MethodGet, "/v1/reminders?"+q, "viewer", "")
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400 (%s)", name, resp.StatusCode, body)
		}
	}
}
