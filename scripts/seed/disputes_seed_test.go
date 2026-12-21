package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeDisputeAPI stands in for the dispute service. It routes only the documented paths.
type fakeDisputeAPI struct {
	mu       sync.Mutex
	disputes map[string]map[string]any // invoice id -> dispute
	opens    int
	reviews  int
	bad      string
}

func newFakeDisputeAPI() *fakeDisputeAPI {
	return &fakeDisputeAPI{disputes: map[string]map[string]any{}}
}

func (f *fakeDisputeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method == http.MethodPost && r.Header.Get("Idempotency-Key") == "" {
		f.bad = "no Idempotency-Key on " + r.URL.Path
	}
	if r.Header.Get("X-Principal-Roles") != "admin" {
		f.bad = "role header missing on " + r.URL.Path
	}
	p := r.URL.Path
	switch {
	case r.Method == http.MethodPost && strings.HasPrefix(p, "/v1/invoices/") && strings.HasSuffix(p, "/disputes"):
		invID := strings.TrimSuffix(strings.TrimPrefix(p, "/v1/invoices/"), "/disputes")
		if _, ok := f.disputes[invID]; ok {
			problem(w, 409, "dispute.already_open")
			return
		}
		var body struct {
			Reason string `json:"reason"`
			Amount struct {
				Amount   int64  `json:"amount"`
				Currency string `json:"currency"`
			} `json:"amount"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.opens++
		d := map[string]any{"id": "dsp_1", "invoice_id": invID, "reason": body.Reason, "amount": body.Amount, "state": "open"}
		f.disputes[invID] = d
		writeJSON(w, 201, d)
	case r.Method == http.MethodPost && strings.HasPrefix(p, "/v1/disputes/") && strings.HasSuffix(p, "/review"):
		for _, d := range f.disputes {
			if d["id"] == strings.TrimSuffix(strings.TrimPrefix(p, "/v1/disputes/"), "/review") {
				if d["state"] != "open" {
					problem(w, 409, "dispute.invalid_state")
					return
				}
				d["state"] = "under_review"
				f.reviews++
				writeJSON(w, 200, d)
				return
			}
		}
		problem(w, 404, "dispute.not_found")
	default:
		problem(w, 404, "route.not_found")
	}
}

func runAll(t *testing.T, inv *fakeInvoiceAPI, dsp *fakeDisputeAPI) error {
	t.Helper()
	is, ds := httptest.NewServer(inv), httptest.NewServer(dsp)
	t.Cleanup(is.Close)
	t.Cleanup(ds.Close)
	return Run(context.Background(), newTestEnv(t, is.URL, ds.URL))
}

func TestDisputeStepOpensAndReviewsWholeAmount(t *testing.T) {
	inv, dsp := newFakeInvoiceAPI(), newFakeDisputeAPI()
	if err := runAll(t, inv, dsp); err != nil {
		t.Fatal(err)
	}
	if dsp.bad != "" || inv.badHeader != "" {
		t.Fatal(dsp.bad, inv.badHeader)
	}
	id := inv.byNumber("INV-1042")["id"].(string)
	d := dsp.disputes[id]
	if d == nil {
		t.Fatal("no dispute on INV-1042")
	}
	if d["reason"] != "Customer says the goods arrived damaged" || d["state"] != "under_review" {
		t.Fatalf("dispute = %v", d)
	}
	if got := d["amount"].(struct {
		Amount   int64  `json:"amount"`
		Currency string `json:"currency"`
	}); got.Amount != 87550 || got.Currency != "USD" {
		t.Fatalf("amount = %+v", got)
	}
	if len(dsp.disputes) != 1 {
		t.Fatalf("disputes = %d", len(dsp.disputes))
	}
}

func TestSeedTwiceChangesNothing(t *testing.T) {
	inv, dsp := newFakeInvoiceAPI(), newFakeDisputeAPI()
	if err := runAll(t, inv, dsp); err != nil {
		t.Fatal(err)
	}
	cust, invs, opens, reviews := len(inv.customers), len(inv.invoices), dsp.opens, dsp.reviews
	if err := runAll(t, inv, dsp); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if len(inv.customers) != cust || len(inv.invoices) != invs || dsp.opens != opens || dsp.reviews != reviews || len(dsp.disputes) != 1 {
		t.Fatalf("second run changed data: cust=%d invs=%d opens=%d reviews=%d", len(inv.customers), len(inv.invoices), dsp.opens, dsp.reviews)
	}
}

func TestDisputeStepFailsWhenInvoiceMissing(t *testing.T) {
	is, ds := httptest.NewServer(newFakeInvoiceAPI()), httptest.NewServer(newFakeDisputeAPI())
	defer is.Close()
	defer ds.Close()
	err := disputeStep(context.Background(), newTestEnv(t, is.URL, ds.URL))
	if err == nil || !strings.Contains(err.Error(), "INV-1042") {
		t.Fatalf("err = %v", err)
	}
}
