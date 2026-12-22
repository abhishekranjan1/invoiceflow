package httpapi

import (
	"context"
	"net/http"
	"strings"

	"go.opentelemetry.io/otel/baggage"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/auth"
)

// Identity is what the token says about the caller beyond the principal (shown by /me).
type Identity struct{ Name, Email string }

type identityKey struct{}

func identityFrom(ctx context.Context) Identity {
	id, _ := ctx.Value(identityKey{}).(Identity)
	return id
}

type fixedAuth struct{ p authx.Principal }

func (f fixedAuth) Authenticate(*http.Request) (authx.Principal, bool) { return f.p, true }

func bearer(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	token = strings.TrimSpace(token)
	return token, ok && strings.EqualFold(scheme, "Bearer") && token != ""
}

// authenticate verifies the bearer token and stores the principal (and tenant/user in the
// context and baggage) for the rest of the request. Every failure is a problem document; a 401
// carries WWW-Authenticate: Bearer.
func authenticate(v *auth.Verifier, dir *auth.Directory) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return httpx.Wrap(func(w http.ResponseWriter, r *http.Request) error {
			raw, ok := bearer(r)
			if !ok {
				w.Header().Set("WWW-Authenticate", "Bearer")
				return errx.NewUnauthenticated("auth.unauthenticated", "Authentication is required")
			}
			claims, err := v.Verify(r.Context(), raw)
			if err != nil {
				if errx.KindOf(err) == errx.KindUnauthenticated {
					w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
				}
				return err
			}
			p, err := dir.Resolve(claims)
			if err != nil {
				return err
			}
			ctx := context.WithValue(r.Context(), identityKey{}, Identity{Name: claims.Name, Email: claims.Email})
			ctx = withBaggage(ctx, "tenant.id", p.TenantID, "user.id", p.UserID)
			authx.Authenticate(fixedAuth{p})(next).ServeHTTP(w, r.WithContext(ctx))
			return nil
		})
	}
}

// withBaggage adds members to the context's baggage; a value that is not valid is skipped.
func withBaggage(ctx context.Context, kv ...string) context.Context {
	b := baggage.FromContext(ctx)
	for i := 0; i+1 < len(kv); i += 2 {
		m, err := baggage.NewMemberRaw(kv[i], kv[i+1])
		if err != nil {
			continue
		}
		if nb, err := b.SetMember(m); err == nil {
			b = nb
		}
	}
	return baggage.ContextWithBaggage(ctx, b)
}
