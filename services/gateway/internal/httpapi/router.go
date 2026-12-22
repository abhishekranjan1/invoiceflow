// Package httpapi is the gateway's HTTP surface: authentication, the declared proxy routes, the
// invoice view and /me.
package httpapi

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/auth"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/edge"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/routes"
)

// Deps are everything the router needs; main builds them from configuration.
type Deps struct {
	Verifier       *auth.Verifier
	Directory      *auth.Directory
	Client         *httpclient.Client
	Upstreams      map[string]string // service name -> base URL
	SectionTimeout time.Duration
	CORSOrigins    []string
	HSTS           bool
	MaxBodyBytes   int64
	IPLimiter      *edge.Limiter
	UserLimiter    *edge.Limiter
}

// NewRouter builds the gateway handler. server.Run adds recover, tracing, request context and
// the access log around it. Order here, outermost first: strip principal headers, security
// headers, CORS, per-IP limit, body limit, authentication, per-user limit, route policy, handler.
func NewRouter(d Deps) http.Handler {
	up := upstream{client: d.Client, bases: d.Upstreams}
	mux := http.NewServeMux()
	public := func(method, path string) string {
		p := routes.PublicPrefix + path
		if method == "" {
			return p
		}
		return method + " " + p
	}
	for _, rt := range routes.Table() {
		mux.Handle(public(rt.Method, rt.Path), httpx.Chain(httpx.Wrap(up.proxy(rt)), authx.Require(rt.Roles...)))
	}
	read := authx.Require(routes.ReadRoles()...)
	mux.Handle(public(http.MethodGet, "/me"), httpx.Chain(httpx.Wrap(whoAmI), read))
	mux.Handle(public(http.MethodGet, "/invoice-view/{invoice_id}"), httpx.Chain(httpx.Wrap(up.invoiceView(d.SectionTimeout)), read))
	mux.Handle("/", httpx.Wrap(func(w http.ResponseWriter, r *http.Request) error { return notFoundOrWrongMethod(mux, w, r) }))

	return httpx.Chain(mux,
		edge.StripPrincipalHeaders,
		edge.SecurityHeaders(d.HSTS),
		edge.CORS(d.CORSOrigins),
		edge.Limit(d.IPLimiter, edge.ClientIP),
		edge.BodyLimit(d.MaxBodyBytes),
		authenticate(d.Verifier, d.Directory),
		edge.Limit(d.UserLimiter, func(r *http.Request) string {
			if p, ok := authx.FromContext(r.Context()); ok {
				return p.TenantID + "/" + p.UserID
			}
			return ""
		}),
	)
}

// notFoundOrWrongMethod answers 405 (with Allow) when the path exists for another method, else 404.
func notFoundOrWrongMethod(mux *http.ServeMux, w http.ResponseWriter, r *http.Request) error {
	var allow []string
	for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		probe := r.Clone(r.Context())
		probe.Method = m
		if _, pattern := mux.Handler(probe); pattern != "" && pattern != "/" {
			allow = append(allow, m)
		}
	}
	if len(allow) > 0 && !slices.Contains(allow, r.Method) {
		w.Header().Set("Allow", strings.Join(allow, ", "))
		return errx.NewInvalid("request.method_not_allowed", "Method not allowed").WithStatus(http.StatusMethodNotAllowed)
	}
	return errx.NewNotFound("route.not_found", "No such route")
}
