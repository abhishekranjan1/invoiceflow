package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/routes"
)

var invoiceID = regexp.MustCompile(`^inv_[0-9A-Za-z]+$`)

type section struct {
	State string          `json:"state"`
	Data  json.RawMessage `json:"data,omitempty"`
}

var unavailable = section{State: "unavailable"}

type invoiceView struct {
	Invoice   json.RawMessage `json:"invoice"`
	Customer  section         `json:"customer"`
	Dispute   section         `json:"dispute"`
	Reminders section         `json:"reminders"`
}

// get fetches one upstream document within the section timeout.
func (u upstream) get(ctx context.Context, timeout time.Duration, owner, path string) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := u.newRequest(ctx, http.MethodGet, owner, path, "", nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client.Do(ctx, req)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(resp.Body), nil
}

func (u upstream) getSection(ctx context.Context, timeout time.Duration, owner, path string) section {
	data, err := u.get(ctx, timeout, owner, path)
	if err != nil || !json.Valid(data) {
		return unavailable
	}
	return section{State: "ok", Data: data}
}

// invoiceView assembles the invoice screen. The invoice is required; the customer (which needs
// the invoice's customer_id), the dispute status and the reminders are optional sections, and a
// failed one is reported as {"state":"unavailable"} (design 7.5).
func (u upstream) invoiceView(timeout time.Duration) httpx.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		id := r.PathValue("invoice_id")
		if !invoiceID.MatchString(id) {
			return errx.NewNotFound("invoice.not_found", "Invoice not found")
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()

		var (
			wg                   sync.WaitGroup
			view                 invoiceView
			invErr               error
			customerSec, dispute = unavailable, unavailable
			reminders            = unavailable
		)
		base := routes.UpstreamPrefix + "/invoices/" + escape(id)
		wg.Add(3)
		go func() {
			defer wg.Done()
			view.Invoice, invErr = u.get(ctx, timeout, routes.Invoice, base)
			if invErr != nil {
				cancel() // the page cannot be built; stop the other calls
				return
			}
			var inv struct {
				CustomerID string `json:"customer_id"`
			}
			if json.Unmarshal(view.Invoice, &inv) == nil && inv.CustomerID != "" {
				customerSec = u.getSection(ctx, timeout, routes.Invoice, routes.UpstreamPrefix+"/customers/"+escape(inv.CustomerID))
			}
		}()
		go func() {
			defer wg.Done()
			dispute = u.getSection(ctx, timeout, routes.Dispute, base+"/dispute-status")
		}()
		go func() {
			defer wg.Done()
			reminders = u.getSection(ctx, timeout, routes.Collections, base+"/reminders")
		}()
		wg.Wait()
		if invErr != nil {
			return invErr
		}
		view.Customer, view.Dispute, view.Reminders = customerSec, dispute, reminders
		return writeJSON(w, http.StatusOK, view)
	}
}

type me struct {
	UserID   string   `json:"user_id"`
	Name     string   `json:"name,omitempty"`
	Email    string   `json:"email,omitempty"`
	TenantID string   `json:"tenant_id"`
	Roles    []string `json:"roles"`
}

func whoAmI(w http.ResponseWriter, r *http.Request) error {
	p, ok := authx.FromContext(r.Context())
	if !ok {
		return errx.NewUnauthenticated("auth.unauthenticated", "Authentication is required")
	}
	id := identityFrom(r.Context())
	return writeJSON(w, http.StatusOK, me{UserID: p.UserID, Name: id.Name, Email: id.Email, TenantID: p.TenantID, Roles: p.Roles})
}

func writeJSON(w http.ResponseWriter, status int, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return errx.NewInternal("gateway.encode", "The response could not be built", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
	return nil
}
