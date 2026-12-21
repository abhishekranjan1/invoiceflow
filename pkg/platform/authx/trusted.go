package authx

import (
	"net/http"
	"strings"
)

// TrustedHeaderAuthenticator reads the principal from headers set by the gateway. It stands in
// for the gateway token check and is safe only behind a gateway that strips these headers
// from outside traffic, so it does nothing unless Enabled (setting TRUST_PRINCIPAL_HEADERS).
type TrustedHeaderAuthenticator struct {
	Enabled bool
}

// Authenticate returns the principal from X-Principal-User, X-Principal-Tenant and
// X-Principal-Roles (comma separated); ok is false when disabled or user or tenant is missing.
func (t TrustedHeaderAuthenticator) Authenticate(r *http.Request) (Principal, bool) {
	if !t.Enabled {
		return Principal{}, false
	}
	p := Principal{
		UserID:   strings.TrimSpace(r.Header.Get("X-Principal-User")),
		TenantID: strings.TrimSpace(r.Header.Get("X-Principal-Tenant")),
	}
	if p.UserID == "" || p.TenantID == "" {
		return Principal{}, false
	}
	for _, role := range strings.Split(r.Header.Get("X-Principal-Roles"), ",") {
		if role = strings.ToLower(strings.TrimSpace(role)); role != "" {
			p.Roles = append(p.Roles, role)
		}
	}
	return p, true
}
