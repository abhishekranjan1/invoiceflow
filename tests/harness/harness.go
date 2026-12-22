package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Money is whole minor units plus a currency code, as the services speak it.
type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// Invoice is the part of an invoice the scenarios need.
type Invoice struct {
	ID      string `json:"id"`
	Number  string `json:"number"`
	Status  string `json:"status"`
	Total   Money  `json:"total"`
	Balance Money  `json:"balance"`
}

// Dispute is the part of a dispute the scenarios need.
type Dispute struct {
	ID    string `json:"id"`
	State string `json:"state"`
}

// RunResult is what a reminder run reports.
type RunResult struct {
	Planned    int `json:"planned"`
	Allowed    int `json:"allowed"`
	Suppressed int `json:"suppressed"`
	Deferred   int `json:"deferred"`
}

// Harness talks to one stack. Settle and Poll tune WaitForMail.
type Harness struct {
	stack  Stack
	client *http.Client
	Settle time.Duration
	Poll   time.Duration
}

// New builds a Harness for a stack.
func New(s Stack) *Harness {
	return &Harness{stack: s, client: &http.Client{Timeout: 30 * time.Second}, Settle: 2 * time.Second, Poll: 500 * time.Millisecond}
}

// send builds and sends one request. Calls to the services carry the trusted principal headers
// as role admin; the mail catcher takes none.
func (h *Harness) send(ctx context.Context, method, u string, body any, principal bool) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if principal {
		req.Header.Set("X-Principal-User", h.stack.User)
		req.Header.Set("X-Principal-Tenant", h.stack.Tenant)
		req.Header.Set("X-Principal-Roles", "admin")
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("harness: %s %s: %w", method, u, err)
	}
	return resp, nil
}

func statusError(resp *http.Response) error {
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	return fmt.Errorf("harness: %s %s answered %d: %s", resp.Request.Method, resp.Request.URL.Path, resp.StatusCode, b)
}

// call sends to a service and decodes the JSON answer into out when out is not nil.
func (h *Harness) call(ctx context.Context, method, u string, body, out any) error {
	resp, err := h.send(ctx, method, u, body, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := statusError(resp); err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("harness: %s %s: read answer: %w", method, resp.Request.URL.Path, err)
	}
	return nil
}

// SetClock moves the collections clock (PUT /v1/admin/clock) to the given instant, sent as UTC.
func (h *Harness) SetClock(ctx context.Context, now time.Time) error {
	body := map[string]string{"now": now.UTC().Format(time.RFC3339)}
	return h.call(ctx, http.MethodPut, h.stack.CollectionsURL+"/v1/admin/clock", body, nil)
}

// RunReminders plans and sends the due reminders now (POST /v1/admin/reminder-runs).
func (h *Harness) RunReminders(ctx context.Context) (RunResult, error) {
	var r RunResult
	err := h.call(ctx, http.MethodPost, h.stack.CollectionsURL+"/v1/admin/reminder-runs", nil, &r)
	return r, err
}

// Invoice finds an invoice by its number.
func (h *Harness) Invoice(ctx context.Context, number string) (Invoice, error) {
	var list struct {
		Items []Invoice `json:"items"`
	}
	u := h.stack.InvoiceURL + "/v1/invoices?number=" + url.QueryEscape(number)
	if err := h.call(ctx, http.MethodGet, u, nil, &list); err != nil {
		return Invoice{}, err
	}
	for _, inv := range list.Items {
		if inv.Number == number {
			return inv, nil
		}
	}
	return Invoice{}, fmt.Errorf("harness: invoice %s not found (is the demo data seeded?)", number)
}

// OpenDispute opens a dispute on an invoice.
func (h *Harness) OpenDispute(ctx context.Context, invoiceID, reason string, amount Money) (Dispute, error) {
	var d Dispute
	body := map[string]any{"reason": reason, "amount": amount}
	err := h.call(ctx, http.MethodPost, h.stack.DisputeURL+"/v1/invoices/"+url.PathEscape(invoiceID)+"/disputes", body, &d)
	return d, err
}

// ResolveDispute resolves the active dispute of an invoice with an outcome (upheld, rejected or
// settled; settled needs a credit and is not supported here). The dispute must be under review.
func (h *Harness) ResolveDispute(ctx context.Context, invoiceID, outcome string) error {
	var st struct {
		State     string `json:"state"`
		DisputeID string `json:"dispute_id"`
	}
	if err := h.call(ctx, http.MethodGet, h.stack.DisputeURL+"/v1/invoices/"+url.PathEscape(invoiceID)+"/dispute-status", nil, &st); err != nil {
		return err
	}
	if st.DisputeID == "" || st.State == "none" {
		return fmt.Errorf("harness: invoice %s has no dispute to resolve", invoiceID)
	}
	return h.call(ctx, http.MethodPost, h.stack.DisputeURL+"/v1/disputes/"+url.PathEscape(st.DisputeID)+"/resolve", map[string]string{"outcome": outcome}, nil)
}

// PayInvoice records a payment on an invoice.
func (h *Harness) PayInvoice(ctx context.Context, invoiceID string, amount Money) error {
	return h.call(ctx, http.MethodPost, h.stack.InvoiceURL+"/v1/invoices/"+url.PathEscape(invoiceID)+"/payments", map[string]any{"amount": amount}, nil)
}

// Reset puts the data back to the demo start (scripts/demo-reset.sh, which also reseeds) and
// empties the mail catcher, so every scenario starts from the same place.
func (h *Harness) Reset(ctx context.Context) error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	script := os.Getenv(EnvResetScript)
	if script == "" {
		script = filepath.Join(root, "scripts", "demo-reset.sh")
	}
	cmd := exec.CommandContext(ctx, "bash", script) // #nosec G204 G702 -- test harness; the script path comes from the test environment
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("harness: demo reset failed: %w\n%s", err, out)
	}
	return h.ClearMail(ctx)
}

// repoRoot walks up from the working directory to the folder that holds go.mod.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("harness: no go.mod above the working directory")
		}
		dir = parent
	}
}
