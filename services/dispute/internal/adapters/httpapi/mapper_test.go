package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/contracttest"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
)

var specPath = filepath.Join("..", "..", "..", "..", "..", "api", "openapi", "dispute.yaml")

var at = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

func openDispute() *domain.Dispute {
	return &domain.Dispute{ID: "dsp_1", TenantID: "t1", InvoiceID: "inv_1", Reason: "wrong total",
		Amount: domain.Money{Amount: 5000, Currency: "USD"}, State: domain.StateOpen, Notes: nil,
		OpenedBy: "usr_1", CreatedAt: at, UpdatedAt: at, Version: 1}
}

func settledDispute() *domain.Dispute {
	d := openDispute()
	rat := at.Add(time.Hour)
	d.Notes = []domain.Note{{ID: "nte_1", Author: "usr_1", Text: "see attached", CreatedAt: at.Add(time.Minute)}}
	d.State, d.Outcome = domain.StateResolved, domain.OutcomeSettled
	d.Credit = &domain.Money{Amount: 2000, Currency: "USD"}
	d.ResolvedBy, d.ResolvedAt, d.UpdatedAt, d.Version = "usr_2", &rat, rat, 3
	return d
}

// check marshals body as the response of req and validates it against the OpenAPI spec.
func check(t *testing.T, method, path string, status int, body any, headers map[string]string) []byte {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	for k, v := range headers {
		rec.Header().Set(k, v)
	}
	rec.WriteHeader(status)
	rec.Write(raw)
	req := httptest.NewRequest(method, path, bytes.NewReader(nil))
	contracttest.AssertResponse(t, contracttest.LoadSpec(t, specPath), req, rec.Result())
	return raw
}

func TestDisputeResponsesMatchTheContract(t *testing.T) {
	etag := map[string]string{"ETag": `"1"`}
	for name, tc := range map[string]struct {
		method, path string
		status       int
		d            *domain.Dispute
	}{
		"open, no notes": {http.MethodPost, "/v1/invoices/inv_1/disputes", 201, openDispute()},
		"get settled":    {http.MethodGet, "/v1/disputes/dsp_1", 200, settledDispute()},
		"notes":          {http.MethodPost, "/v1/disputes/dsp_1/notes", 201, settledDispute()},
		"review":         {http.MethodPost, "/v1/disputes/dsp_1/review", 200, openDispute()},
		"resolve":        {http.MethodPost, "/v1/disputes/dsp_1/resolve", 200, settledDispute()},
	} {
		t.Run(name, func(t *testing.T) {
			check(t, tc.method, tc.path, tc.status, ToDisputeResponse(tc.d), etag)
		})
	}
}

func TestStatusResponsesMatchTheContract(t *testing.T) {
	for _, s := range []app.Status{
		{InvoiceID: "inv_1", State: app.StateNone},
		{InvoiceID: "inv_1", State: "under_review", DisputeID: "dsp_1"},
	} {
		check(t, http.MethodGet, "/v1/invoices/inv_1/dispute-status", 200, ToStatusResponse(s), nil)
	}
}

func TestEmptyNotesMarshalAsArray(t *testing.T) {
	for _, d := range []*domain.Dispute{openDispute(), func() *domain.Dispute { d := openDispute(); d.Notes = []domain.Note{}; return d }()} {
		raw, _ := json.Marshal(ToDisputeResponse(d))
		if !strings.Contains(string(raw), `"notes":[]`) {
			t.Fatalf("notes not []: %s", raw)
		}
	}
}

func TestOptionalFieldsAreLeftOutWhenEmpty(t *testing.T) {
	raw, _ := json.Marshal(ToDisputeResponse(openDispute()))
	for _, f := range []string{"outcome", "credit", "resolved_by", "resolved_at"} {
		if strings.Contains(string(raw), `"`+f+`"`) {
			t.Errorf("%s present on an open dispute: %s", f, raw)
		}
	}
}

func TestStatusNoneHasNoDisputeID(t *testing.T) {
	raw, _ := json.Marshal(ToStatusResponse(app.Status{InvoiceID: "inv_1", State: app.StateNone}))
	if string(raw) != `{"invoice_id":"inv_1","state":"none"}` {
		t.Fatalf("got %s", raw)
	}
	raw, _ = json.Marshal(ToStatusResponse(app.Status{InvoiceID: "inv_1", State: "open", DisputeID: "dsp_9"}))
	if !strings.Contains(string(raw), `"dispute_id":"dsp_9"`) {
		t.Fatalf("got %s", raw)
	}
}

func TestSettledFieldsAndUTC(t *testing.T) {
	d := settledDispute()
	local := time.FixedZone("x", 3600)
	d.CreatedAt = d.CreatedAt.In(local)
	got := ToDisputeResponse(d)
	if got.Outcome != "settled" || got.Credit == nil || *got.Credit != (Money{2000, "USD"}) ||
		got.ResolvedBy != "usr_2" || got.ResolvedAt == nil || len(got.Notes) != 1 {
		t.Fatalf("got %+v", got)
	}
	if got.CreatedAt.Location() != time.UTC {
		t.Fatalf("created_at not UTC: %v", got.CreatedAt.Location())
	}
}

func TestRequestMappers(t *testing.T) {
	open := ToOpenInput("inv_1", OpenDisputeRequest{Reason: "r", Amount: Money{100, "EUR"}})
	if open.InvoiceID != "inv_1" || open.Reason != "r" || open.Amount != (domain.Money{Amount: 100, Currency: "EUR"}) {
		t.Fatalf("open = %+v", open)
	}
	res := ToResolveInput("dsp_1", ResolveRequest{Outcome: "settled", Credit: &Money{50, "EUR"}})
	if res.DisputeID != "dsp_1" || res.Outcome != domain.OutcomeSettled || res.Credit == nil || res.Credit.Amount != 50 {
		t.Fatalf("resolve = %+v", res)
	}
	if got := ToResolveInput("dsp_1", ResolveRequest{Outcome: "rejected"}); got.Credit != nil {
		t.Fatalf("no credit expected: %+v", got)
	}
}

func TestETagIsQuotedVersion(t *testing.T) {
	if got := ETag(settledDispute()); got != `"3"` {
		t.Fatalf("etag = %s", got)
	}
}

func TestRequestsDecodeToDTOs(t *testing.T) {
	var r ResolveRequest
	if err := json.Unmarshal([]byte(`{"outcome":"settled","credit":{"amount":10,"currency":"USD"}}`), &r); err != nil || r.Credit == nil || r.Credit.Amount != 10 {
		t.Fatalf("%+v %v", r, err)
	}
}
