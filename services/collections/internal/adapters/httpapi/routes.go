package httpapi

import (
	"net/http"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
)

// Deps are what the router needs.
type Deps struct {
	Service Service
	// Clock is the settable clock, or nil in system mode (PUT /v1/admin/clock then answers 404).
	Clock ClockControl
	// Auth turns a request into a principal; its tenant and roles come from the gateway headers.
	Auth authx.Authenticator
}

// NewRouter registers the routes of api/openapi/collections.yaml. Request-id, logging and the
// other shared middleware are added around it by the service main.
func NewRouter(d Deps) http.Handler {
	h := &handlers{svc: d.Service, clock: d.Clock}
	mux := http.NewServeMux()
	readers := authx.Require(authx.RoleViewer, authx.RoleFinance, authx.RoleCollectionsAgent, authx.RoleAdmin)
	admin := authx.Require(authx.RoleAdmin)

	mux.Handle("POST /v1/admin/reminder-runs", httpx.Chain(httpx.Wrap(h.startRun), admin))
	mux.Handle("PUT /v1/admin/clock", httpx.Chain(httpx.Wrap(h.setClock), admin))
	mux.Handle("GET /v1/invoices/{invoice_id}/reminders", httpx.Chain(httpx.Wrap(h.listInvoiceReminders), readers))
	mux.Handle("GET /v1/reminders", httpx.Chain(httpx.Wrap(h.listReminders), readers))
	mux.Handle("GET /v1/reminder-plans", httpx.Chain(httpx.Wrap(h.listPlans), readers))

	return authx.Authenticate(d.Auth)(mux)
}
