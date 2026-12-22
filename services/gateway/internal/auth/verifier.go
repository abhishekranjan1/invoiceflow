package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

// KeyProvider finds the verification key for a key id.
type KeyProvider interface {
	Key(ctx context.Context, kid string) (*jose.JSONWebKey, error)
}

// Claims are the parts of a verified token the gateway uses.
type Claims struct {
	Subject  string
	Email    string // lower-cased
	Name     string
	Roles    []string
	TenantID string
}

// Verifier checks signature, issuer, audience and time of a JWT. The clock is injected so
// tests and the demo can move time.
type Verifier struct {
	Keys     KeyProvider
	Issuer   string
	Audience string
	Leeway   time.Duration
	Clock    clock.Clock
}

// Only asymmetric algorithms: "none" and shared-secret (HS*) tokens are never accepted.
var algorithms = []jose.SignatureAlgorithm{jose.RS256, jose.RS384, jose.RS512, jose.ES256, jose.ES384, jose.ES512, jose.PS256}

func invalid(code, msg string, cause error) error {
	return errx.NewUnauthenticated(code, msg).WithCause(cause)
}

type extraClaims struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Roles    any    `json:"roles"`
	TenantID string `json:"tenant_id"`
}

// Verify returns the claims of a valid token. Every rejection is Unauthenticated, with one
// message for the client; the reason is in the cause, for logs.
func (v *Verifier) Verify(ctx context.Context, raw string) (Claims, error) {
	tok, err := jwt.ParseSigned(raw, algorithms)
	if err != nil || len(tok.Headers) != 1 {
		return Claims{}, invalid("auth.invalid_token", "The access token is invalid", err)
	}
	kid := tok.Headers[0].KeyID
	if kid == "" {
		return Claims{}, invalid("auth.invalid_token", "The access token is invalid", errors.New("no kid"))
	}
	key, err := v.Keys.Key(ctx, kid)
	if err != nil {
		if errors.Is(err, ErrUnknownKey) {
			return Claims{}, invalid("auth.invalid_token", "The access token is invalid", err)
		}
		return Claims{}, err
	}
	if key.Use != "" && key.Use != "sig" {
		return Claims{}, invalid("auth.invalid_token", "The access token is invalid", errors.New("key is not for signing"))
	}
	var std jwt.Claims
	var extra extraClaims
	if err := tok.Claims(key, &std, &extra); err != nil {
		return Claims{}, invalid("auth.invalid_token", "The access token is invalid", err)
	}
	// Validate skips an absent exp, so a token without one is refused here.
	if std.Expiry == nil || std.Subject == "" {
		return Claims{}, invalid("auth.invalid_token", "The access token is invalid", errors.New("missing exp or sub"))
	}
	exp := jwt.Expected{Issuer: v.Issuer, AnyAudience: jwt.Audience{v.Audience}, Time: v.Clock.Now()}
	if err := std.ValidateWithLeeway(exp, v.Leeway); err != nil {
		if errors.Is(err, jwt.ErrExpired) {
			return Claims{}, invalid("auth.token_expired", "The access token has expired", err)
		}
		return Claims{}, invalid("auth.invalid_token", "The access token is invalid", err)
	}
	return Claims{
		Subject:  std.Subject,
		Email:    strings.ToLower(strings.TrimSpace(extra.Email)),
		Name:     extra.Name,
		Roles:    rolesFrom(extra.Roles),
		TenantID: strings.TrimSpace(extra.TenantID),
	}, nil
}

// rolesFrom accepts a JSON array of strings or one comma separated string.
func rolesFrom(v any) []string {
	var out []string
	switch r := v.(type) {
	case string:
		for _, p := range strings.Split(r, ",") {
			out = appendRole(out, p)
		}
	case []any:
		for _, e := range r {
			if s, ok := e.(string); ok {
				out = appendRole(out, s)
			}
		}
	}
	return out
}

func appendRole(out []string, s string) []string {
	if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
		out = append(out, s)
	}
	return out
}
