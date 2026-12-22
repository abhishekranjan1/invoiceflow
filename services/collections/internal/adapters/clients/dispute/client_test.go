package dispute

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/resilience"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

func serve(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(Config{BaseURL: srv.URL + "/", UserID: "svc", TenantID: "t1"}, httpclient.WithRetryPolicy(resilience.Policy{MaxAttempts: 1}))
}

func TestStateReadsTheDisputeStatusRoute(t *testing.T) {
	var path, user, roles string
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		path, user, roles = r.URL.Path, r.Header.Get("X-Principal-User"), r.Header.Get("X-Principal-Roles")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"invoice_id":"inv_1","state":"under_review","dispute_id":"dsp_1"}`))
	})
	got, err := c.State(context.Background(), "inv_1")
	if err != nil {
		t.Fatal(err)
	}
	if got != policy.DisputeUnderReview || path != "/v1/invoices/inv_1/dispute-status" || user != "svc" || roles != "viewer" {
		t.Fatalf("got %q path %q user %q roles %q", got, path, user, roles)
	}
}

func TestStateErrors(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"service down":  func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "x", http.StatusServiceUnavailable) },
		"unknown state": func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{"state":"escalated"}`)) },
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			if got, err := serve(t, h).State(context.Background(), "inv_1"); err == nil {
				t.Fatalf("got %q and no error", got)
			}
		})
	}
}
