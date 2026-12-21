// Package authx identifies the caller and enforces roles.
package authx

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

// The roles a token or gateway can grant.
const (
	RoleFinance          = "finance"
	RoleCollectionsAgent = "collections_agent"
	RoleViewer           = "viewer"
	RoleAdmin            = "admin"
)

// Principal is the authenticated caller.
type Principal struct {
	UserID   string
	TenantID string
	Roles    []string
}

// HasRole reports whether the principal holds role.
func (p Principal) HasRole(role string) bool { return slices.Contains(p.Roles, role) }

// Authenticator turns a request into a Principal; ok is false when the caller is unknown.
type Authenticator interface {
	Authenticate(r *http.Request) (p Principal, ok bool)
}

type ctxKey struct{}

// FromContext returns the principal stored by the Authenticate middleware.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// Authenticate is middleware that runs a and, when the caller is known, stores the principal
// in the context and its tenant and user in reqctx. Unknown callers pass on without a
// principal; Require decides whether that is allowed.
func Authenticate(a Authenticator) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p, ok := a.Authenticate(r); ok {
				ctx := context.WithValue(r.Context(), ctxKey{}, p)
				ctx = reqctx.WithTenantID(ctx, p.TenantID)
				ctx = reqctx.WithUserID(ctx, p.UserID)
				r = r.WithContext(ctx)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Require is middleware that answers 401 when there is no principal and 403 when the principal
// holds none of roles. With no roles given it only requires a signed-in caller.
func Require(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := FromContext(r.Context())
			switch {
			case !ok:
				writeProblem(w, r, errx.NewUnauthenticated("auth.unauthenticated", "Authentication is required"))
			case len(roles) > 0 && !slices.ContainsFunc(roles, p.HasRole):
				writeProblem(w, r, errx.NewForbidden("auth.forbidden", "You do not have permission to do this"))
			default:
				next.ServeHTTP(w, r)
			}
		})
	}
}

// writeProblem writes the error as RFC 9457 JSON without importing httpx (which may import authx).
func writeProblem(w http.ResponseWriter, r *http.Request, err error) {
	p := errx.ToProblem(err, reqctx.RequestID(r.Context()), "", r.URL.Path)
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}
