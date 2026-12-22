package main

import (
	"strings"
	"testing"
	"time"
)

func setRequired(t *testing.T) {
	t.Helper()
	for k, v := range map[string]string{
		"OIDC_ISSUER": "http://localhost:5556/dex", "OIDC_JWKS_URL": "http://dex:5556/dex/keys", "OIDC_AUDIENCE": "spa",
		"GATEWAY_INVOICE_URL": "http://invoice:8080", "GATEWAY_DISPUTE_URL": "http://dispute:8080", "GATEWAY_COLLECTIONS_URL": "http://collections:8080",
	} {
		t.Setenv(k, v)
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	setRequired(t)
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.Leeway != 30*time.Second || c.MaxBodyBytes != 1<<20 || c.DefaultTenant != "default" || c.UserPerMinute <= 0 || len(c.CORSOrigins) != 0 {
		t.Fatalf("defaults = %+v", c)
	}
}

func TestLoadConfigReportsEveryProblem(t *testing.T) {
	_, err := LoadConfig()
	if err == nil {
		t.Fatal("no error with an empty environment")
	}
	for _, name := range []string{"OIDC_ISSUER", "OIDC_JWKS_URL", "OIDC_AUDIENCE", "GATEWAY_INVOICE_URL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error does not mention %s: %v", name, err)
		}
	}
}

func TestLoadConfigRejectsBadURLAndWildcardOrigin(t *testing.T) {
	setRequired(t)
	t.Setenv("GATEWAY_DISPUTE_URL", "dispute:8080")
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "GATEWAY_DISPUTE_URL") {
		t.Fatalf("err = %v", err)
	}
	t.Setenv("GATEWAY_DISPUTE_URL", "http://dispute:8080")
	t.Setenv("GATEWAY_CORS_ORIGINS", "*")
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "GATEWAY_CORS_ORIGINS") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadConfigRefusesTrustedPrincipalHeaders(t *testing.T) {
	setRequired(t)
	t.Setenv("TRUST_PRINCIPAL_HEADERS", "true")
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "TRUST_PRINCIPAL_HEADERS") {
		t.Fatalf("err = %v", err)
	}
}
