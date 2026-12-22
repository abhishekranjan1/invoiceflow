package httpapi

import (
	"net/http"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/idempotency"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app"
)

// idempotencyTTL is how long a key and its response are kept (design 8.7).
const idempotencyTTL = 24 * time.Hour

// NewRouter registers the routes of api/openapi/dispute.yaml. The caller wraps it with
// authx.Authenticate (the principal and tenant must be in the context before the roles are
// checked) and with request-id, logging and the other shared middleware.
func NewRouter(svc *app.Service, idem idempotency.Store) http.Handler {
	return newRouter(svc, idem)
}

func newRouter(svc service, idem idempotency.Store) http.Handler {
	h := &handlers{svc: svc}
	mux := http.NewServeMux()
	writers := authx.Require(authx.RoleFinance, authx.RoleAdmin)
	readers := authx.Require(authx.RoleViewer, authx.RoleFinance, authx.RoleCollectionsAgent, authx.RoleAdmin)
	anyone := authx.Require()
	once := idempotency.Middleware(idem, idempotencyTTL)

	// Role check first, so a caller without the role never reserves an idempotency key.
	mux.Handle("POST /v1/invoices/{invoice_id}/disputes", httpx.Chain(httpx.Wrap(h.open), writers, once))
	mux.Handle("GET /v1/disputes", httpx.Chain(httpx.Wrap(h.list), readers))
	mux.Handle("GET /v1/disputes/{dispute_id}", httpx.Chain(httpx.Wrap(h.get), readers))
	mux.Handle("POST /v1/disputes/{dispute_id}/notes", httpx.Chain(httpx.Wrap(h.addNote), writers, once))
	mux.Handle("POST /v1/disputes/{dispute_id}/review", httpx.Chain(httpx.Wrap(h.review), writers, once))
	mux.Handle("POST /v1/disputes/{dispute_id}/resolve", httpx.Chain(httpx.Wrap(h.resolve), writers, once))
	mux.Handle("GET /v1/invoices/{invoice_id}/dispute-status", httpx.Chain(httpx.Wrap(h.status), anyone))
	return mux
}
