package harness

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// recorded is one request a fake server saw.
type recorded struct {
	Method, Path, RawQuery, Body string
	Header                       http.Header
}

type recorder struct {
	mu   sync.Mutex
	reqs []recorded
}

func (r *recorder) last(t *testing.T) recorded {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		t.Fatal("the fake server saw no request")
	}
	return r.reqs[len(r.reqs)-1]
}

// fake serves canned JSON for every path and records what it was asked.
func fake(t *testing.T, status int, body string) (*httptest.Server, *recorder) {
	t.Helper()
	rec := &recorder{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		rec.mu.Lock()
		rec.reqs = append(rec.reqs, recorded{r.Method, r.URL.Path, r.URL.RawQuery, string(b), r.Header.Clone()})
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, rec
}

func newTestHarness(inv, dis, col, mail string) *Harness {
	return New(Stack{InvoiceURL: inv, DisputeURL: dis, CollectionsURL: col, MailURL: mail, Tenant: "default", User: "scenario"})
}

func wantPrincipal(t *testing.T, r recorded) {
	t.Helper()
	if r.Header.Get("X-Principal-User") != "scenario" || r.Header.Get("X-Principal-Tenant") != "default" || r.Header.Get("X-Principal-Roles") != "admin" {
		t.Errorf("principal headers wrong: %v", r.Header)
	}
}

func TestParseMessages(t *testing.T) {
	const sample = `{"total":2,"messages":[
	 {"ID":"a1","Subject":"Friendly reminder: invoice INV-1041 is overdue","To":[{"Name":"Atlas Supply","Address":"billing@atlas-supply.example"}]},
	 {"ID":"b2","Subject":"Payment overdue: invoice INV-1042","To":[{"Name":"","Address":"x@y.example"},{"Name":"","Address":"z@y.example"}]}]}`
	got, err := ParseMessages(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d messages, want 2", len(got))
	}
	if got[0].Subject != "Friendly reminder: invoice INV-1041 is overdue" || got[0].To[0] != "billing@atlas-supply.example" {
		t.Errorf("first message wrong: %+v", got[0])
	}
	if len(got[1].To) != 2 || got[1].To[1] != "z@y.example" {
		t.Errorf("second message recipients wrong: %+v", got[1])
	}
	if _, err := ParseMessages(strings.NewReader("not json")); err == nil {
		t.Error("bad JSON must be an error")
	}
}

func TestMailRequestAndAbout(t *testing.T) {
	srv, rec := fake(t, 200, `{"messages":[{"ID":"a","Subject":"Payment overdue: invoice INV-1042","To":[{"Address":"b@x.example"}]}]}`)
	h := newTestHarness("", "", "", srv.URL)
	msgs, err := h.Mail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Method != http.MethodGet || r.Path != "/api/v1/messages" {
		t.Errorf("mail request = %s %s", r.Method, r.Path)
	}
	if len(msgs) != 1 || !msgs[0].About("INV-1042") || msgs[0].About("INV-1041") {
		t.Errorf("About wrong for %+v", msgs)
	}
}

func TestClearMailRequest(t *testing.T) {
	srv, rec := fake(t, 200, `OK`)
	if err := newTestHarness("", "", "", srv.URL).ClearMail(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r := rec.last(t); r.Method != http.MethodDelete || r.Path != "/api/v1/messages" {
		t.Errorf("clear request = %s %s", r.Method, r.Path)
	}
}

func TestSetClockRequest(t *testing.T) {
	srv, rec := fake(t, 200, `{"now":"2026-12-21T12:00:00Z"}`)
	h := newTestHarness("", "", srv.URL, "")
	at := time.Date(2026, 12, 21, 14, 0, 0, 0, time.FixedZone("x", 7200))
	if err := h.SetClock(context.Background(), at); err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Method != http.MethodPut || r.Path != "/v1/admin/clock" {
		t.Errorf("clock request = %s %s", r.Method, r.Path)
	}
	var b struct{ Now string }
	if err := json.Unmarshal([]byte(r.Body), &b); err != nil || b.Now != "2026-12-21T12:00:00Z" {
		t.Errorf("clock body %q must carry the UTC time (err %v)", r.Body, err)
	}
	wantPrincipal(t, r)
}

func TestRunRemindersRequest(t *testing.T) {
	srv, rec := fake(t, 200, `{"planned":2,"allowed":2,"suppressed":0,"deferred":0}`)
	res, err := newTestHarness("", "", srv.URL, "").RunReminders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Method != http.MethodPost || r.Path != "/v1/admin/reminder-runs" {
		t.Errorf("run request = %s %s", r.Method, r.Path)
	}
	wantPrincipal(t, r)
	if res.Planned != 2 || res.Allowed != 2 {
		t.Errorf("result = %+v", res)
	}
}

func TestErrorStatusIsReported(t *testing.T) {
	srv, _ := fake(t, 403, `{"code":"auth.forbidden"}`)
	_, err := newTestHarness("", "", srv.URL, "").RunReminders(context.Background())
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "auth.forbidden") {
		t.Errorf("err = %v, want status and body", err)
	}
}

func TestInvoiceLookup(t *testing.T) {
	srv, rec := fake(t, 200, `{"items":[{"id":"inv_1","number":"INV-1042","status":"open","total":{"amount":87550,"currency":"USD"},"balance":{"amount":87550,"currency":"USD"}}]}`)
	inv, err := newTestHarness(srv.URL, "", "", "").Invoice(context.Background(), "INV-1042")
	if err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Path != "/v1/invoices" || r.RawQuery != "number=INV-1042" {
		t.Errorf("lookup request = %s?%s", r.Path, r.RawQuery)
	}
	wantPrincipal(t, r)
	if inv.ID != "inv_1" || inv.Balance.Amount != 87550 {
		t.Errorf("invoice = %+v", inv)
	}
}

func TestInvoiceLookupNotFound(t *testing.T) {
	srv, _ := fake(t, 200, `{"items":[]}`)
	if _, err := newTestHarness(srv.URL, "", "", "").Invoice(context.Background(), "INV-9"); err == nil {
		t.Error("an unknown number must be an error")
	}
}

func TestOpenDisputeRequest(t *testing.T) {
	srv, rec := fake(t, 201, `{"id":"dsp_9","invoice_id":"inv_1","state":"open"}`)
	d, err := newTestHarness("", srv.URL, "", "").OpenDispute(context.Background(), "inv_1", "damaged", Money{Amount: 500, Currency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Method != http.MethodPost || r.Path != "/v1/invoices/inv_1/disputes" {
		t.Errorf("open request = %s %s", r.Method, r.Path)
	}
	wantPrincipal(t, r)
	if !strings.Contains(r.Body, `"reason":"damaged"`) || !strings.Contains(r.Body, `"amount":{"amount":500,"currency":"USD"}`) {
		t.Errorf("open body = %s", r.Body)
	}
	if d.ID != "dsp_9" {
		t.Errorf("dispute = %+v", d)
	}
}

func TestResolveDisputeFindsDisputeThenResolves(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/dispute-status") {
			_, _ = io.WriteString(w, `{"invoice_id":"inv_1","state":"under_review","dispute_id":"dsp_7"}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"outcome":"rejected"`) {
			t.Errorf("resolve body = %s", b)
		}
		_, _ = io.WriteString(w, `{"id":"dsp_7","state":"resolved","outcome":"rejected"}`)
	}))
	defer srv.Close()
	if err := newTestHarness("", srv.URL, "", "").ResolveDispute(context.Background(), "inv_1", "rejected"); err != nil {
		t.Fatal(err)
	}
	want := []string{"GET /v1/invoices/inv_1/dispute-status", "POST /v1/disputes/dsp_7/resolve"}
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Errorf("requests = %v, want %v", seen, want)
	}
}

func TestResolveDisputeWithNoDispute(t *testing.T) {
	srv, _ := fake(t, 200, `{"invoice_id":"inv_1","state":"none"}`)
	if err := newTestHarness("", srv.URL, "", "").ResolveDispute(context.Background(), "inv_1", "rejected"); err == nil {
		t.Error("resolving an invoice with no dispute must fail")
	}
}

func TestPayInvoiceRequest(t *testing.T) {
	srv, rec := fake(t, 201, `{"id":"inv_1","balance":{"amount":0,"currency":"USD"}}`)
	err := newTestHarness(srv.URL, "", "", "").PayInvoice(context.Background(), "inv_1", Money{Amount: 87550, Currency: "USD"})
	if err != nil {
		t.Fatal(err)
	}
	r := rec.last(t)
	if r.Method != http.MethodPost || r.Path != "/v1/invoices/inv_1/payments" {
		t.Errorf("pay request = %s %s", r.Method, r.Path)
	}
	wantPrincipal(t, r)
	if !strings.Contains(r.Body, `"amount":{"amount":87550,"currency":"USD"}`) {
		t.Errorf("pay body = %s", r.Body)
	}
}

func TestStackFromEnvDefaultsAndOverrides(t *testing.T) {
	for _, k := range []string{EnvInvoiceURL, EnvDisputeURL, EnvCollectionsURL, EnvMailURL, EnvTenant, EnvUser} {
		t.Setenv(k, "")
	}
	s := StackFromEnv()
	if s.InvoiceURL != "http://127.0.0.1:8081" || s.DisputeURL != "http://127.0.0.1:8082" ||
		s.CollectionsURL != "http://127.0.0.1:8083" || s.MailURL != "http://127.0.0.1:8025" {
		t.Errorf("defaults wrong: %+v", s)
	}
	if s.Tenant != "default" {
		t.Errorf("tenant default = %q", s.Tenant)
	}
	t.Setenv(EnvMailURL, "http://mail.example:1/")
	if got := StackFromEnv().MailURL; got != "http://mail.example:1" {
		t.Errorf("override = %q (trailing slash must go)", got)
	}
}

func TestWaitForMailCountReturnsWhenEnoughAndStable(t *testing.T) {
	srv, _ := fake(t, 200, `{"messages":[{"ID":"a","Subject":"s1","To":[]},{"ID":"b","Subject":"s2","To":[]}]}`)
	h := newTestHarness("", "", "", srv.URL)
	h.Settle = 10 * time.Millisecond
	msgs, err := h.WaitForMail(context.Background(), 2, 2*time.Second)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("msgs=%d err=%v", len(msgs), err)
	}
}

func TestWaitForMailTimesOut(t *testing.T) {
	srv, _ := fake(t, 200, `{"messages":[]}`)
	h := newTestHarness("", "", "", srv.URL)
	h.Poll = 5 * time.Millisecond
	if _, err := h.WaitForMail(context.Background(), 1, 50*time.Millisecond); err == nil {
		t.Error("want a timeout error")
	}
}

func TestBusinessHourToday(t *testing.T) {
	now := time.Date(2026, 12, 21, 3, 4, 5, 0, time.FixedZone("x", 5*3600))
	got := BusinessHourToday(now)
	// 03:04 at +05:00 is 22:04 UTC on the 20th.
	if want := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("got %v want %v", got, want)
	}
}

func TestCountAboutAndSentTo(t *testing.T) {
	msgs := []Message{
		{Subject: "Friendly reminder: invoice INV-1041 is overdue", To: []string{"Billing@Atlas.example"}},
		{Subject: "Payment overdue: invoice INV-1042", To: []string{"other@x.example"}},
		{Subject: "Final notice: invoice INV-1042", To: []string{"other@x.example"}},
	}
	if CountAbout(msgs, "INV-1042") != 2 || CountAbout(msgs, "INV-1041") != 1 || CountAbout(msgs, "INV-1") != 3 {
		t.Error("CountAbout wrong")
	}
	if !msgs[0].SentTo("billing@atlas.example") || msgs[1].SentTo("billing@atlas.example") {
		t.Error("SentTo must match case-insensitively and only the recipient")
	}
}

func TestRunRemindersAndWaitCountsOnTopOfHeldMail(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/admin/reminder-runs", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"planned":1,"allowed":1,"suppressed":0,"deferred":0}`)
	})
	mux.HandleFunc("/api/v1/messages", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"messages":[{"ID":"a","Subject":"s1"},{"ID":"b","Subject":"s2"}]}`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	h := newTestHarness("", "", srv.URL, srv.URL)
	h.Settle = time.Millisecond
	res, msgs, err := h.RunRemindersAndWait(context.Background(), 1)
	if err != nil || res.Allowed != 1 || len(msgs) != 2 {
		t.Fatalf("res=%+v msgs=%d err=%v", res, len(msgs), err)
	}
}
