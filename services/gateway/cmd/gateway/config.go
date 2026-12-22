package main

import (
	"fmt"
	"net/url"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/server"
)

// Config holds the gateway's own settings. The shared ones (listen address, log level,
// telemetry) come from server.LoadSettings.
type Config struct {
	// OIDCIssuer is the issuer exactly as it appears in tokens (the browser-facing name).
	OIDCIssuer string `env:"OIDC_ISSUER" required:"true"`
	// OIDCJWKSURL is where this container fetches the keys; it differs from the issuer
	// because the browser and the containers reach the provider by different hostnames.
	OIDCJWKSURL     string        `env:"OIDC_JWKS_URL" required:"true"`
	OIDCAudience    string        `env:"OIDC_AUDIENCE" required:"true"`
	Leeway          time.Duration `env:"OIDC_LEEWAY" default:"30s"`
	JWKSRefresh     time.Duration `env:"OIDC_JWKS_REFRESH" default:"10m"`
	JWKSMinRefresh  time.Duration `env:"OIDC_JWKS_MIN_REFRESH" default:"30s"`
	JWKSRetry       time.Duration `env:"OIDC_JWKS_RETRY" default:"2s"`
	PrincipalsFile  string        `env:"GATEWAY_PRINCIPALS_FILE"`
	DefaultTenant   string        `env:"GATEWAY_DEFAULT_TENANT" default:"default"`
	InvoiceURL      string        `env:"GATEWAY_INVOICE_URL" required:"true"`
	DisputeURL      string        `env:"GATEWAY_DISPUTE_URL" required:"true"`
	CollectionsURL  string        `env:"GATEWAY_COLLECTIONS_URL" required:"true"`
	UpstreamTimeout time.Duration `env:"GATEWAY_UPSTREAM_TIMEOUT" default:"3s"`
	SectionTimeout  time.Duration `env:"GATEWAY_SECTION_TIMEOUT" default:"2s"`
	CORSOrigins     []string      `env:"GATEWAY_CORS_ORIGINS"`
	MaxBodyBytes    int           `env:"GATEWAY_MAX_BODY_BYTES" default:"1048576"`
	HSTS            bool          `env:"GATEWAY_HSTS" default:"false"`
	UserPerMinute   int           `env:"GATEWAY_RATE_USER_PER_MIN" default:"600"`
	UserBurst       int           `env:"GATEWAY_RATE_USER_BURST" default:"100"`
	IPPerMinute     int           `env:"GATEWAY_RATE_IP_PER_MIN" default:"1200"`
	IPBurst         int           `env:"GATEWAY_RATE_IP_BURST" default:"200"`
	RateMaxKeys     int           `env:"GATEWAY_RATE_MAX_KEYS" default:"10000"`
}

// LoadConfig reads and validates Config; every problem comes back in one error.
func LoadConfig() (Config, error) {
	var c Config
	if err := config.Load(&c); err != nil {
		return Config{}, err
	}
	for name, v := range map[string]string{
		"OIDC_JWKS_URL": c.OIDCJWKSURL, "GATEWAY_INVOICE_URL": c.InvoiceURL,
		"GATEWAY_DISPUTE_URL": c.DisputeURL, "GATEWAY_COLLECTIONS_URL": c.CollectionsURL,
	} {
		if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return Config{}, fmt.Errorf("config: %s: expected an http(s) URL", name)
		}
	}
	for _, o := range c.CORSOrigins {
		if o == "*" {
			return Config{}, fmt.Errorf("config: GATEWAY_CORS_ORIGINS: list the origins; * is not allowed")
		}
	}
	if c.MaxBodyBytes <= 0 {
		return Config{}, fmt.Errorf("config: GATEWAY_MAX_BODY_BYTES: must be positive")
	}
	// The gateway is the one place that decides identity; it must never believe the headers.
	if s, err := server.LoadSettings(); err != nil {
		return Config{}, err
	} else if s.TrustPrincipalHeader {
		return Config{}, fmt.Errorf("config: TRUST_PRINCIPAL_HEADERS must be false on the gateway")
	}
	return c, nil
}
