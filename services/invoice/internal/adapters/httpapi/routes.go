package httpapi

import (
	"net/http"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/idempotency"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
)

// Paging bounds for list endpoints; the spec's Limit parameter says the same.
const defaultLimit = 50

const maxLimit = 200

// idempotencyTTL is how long a key and its response are kept (design 8.7).
const idempotencyTTL = 24 * time.Hour

// NewRouter builds the invoice API. It expects the request context and authx.Authenticate
// middleware to run outside it (the caller wires them), so a principal and tenant are already in
// the context. Per route the order is: role check, idempotency (POST only), handler.
func NewRouter(svc *app.Service, idem idempotency.Store, clk clock.Clock) http.Handler {
	h := &handlers{svc: svc, clk: clk}
	reads := authx.Require(authx.RoleViewer, authx.RoleFinance, authx.RoleCollectionsAgent, authx.RoleAdmin)
	writes := authx.Require(authx.RoleFinance, authx.RoleAdmin)
	once := idempotency.Middleware(idem, idempotencyTTL)

	mux := http.NewServeMux()
	read := func(pattern string, fn httpx.Handler) {
		mux.Handle(pattern, httpx.Chain(httpx.Wrap(fn), reads))
	}
	write := func(pattern string, fn httpx.Handler) {
		mux.Handle(pattern, httpx.Chain(httpx.Wrap(fn), writes, once))
	}
	read("GET /v1/customers", h.listCustomers)
	write("POST /v1/customers", h.createCustomer)
	read("GET /v1/customers/{customer_id}", h.getCustomer)
	read("GET /v1/invoices", h.listInvoices)
	write("POST /v1/invoices", h.createInvoice)
	read("GET /v1/invoices/{invoice_id}", h.getInvoice)
	write("POST /v1/invoices/{invoice_id}/payments", h.recordPayment)
	write("POST /v1/invoices/{invoice_id}/void", h.voidInvoice)
	return mux
}
