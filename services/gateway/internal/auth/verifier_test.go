package auth

import (
	"context"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/auth/authtest"
)

const (
	testIssuer   = "http://localhost:5556/dex"
	testAudience = "invoiceflow-spa"
)

type fixture struct {
	iss *authtest.Issuer
	clk *clock.Fake
	v   *Verifier
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	iss := authtest.New(t, "k1")
	srv := iss.Server(t)
	clk := clock.NewFake(t0)
	ks := NewKeySet(srv.URL, srv.Client(), clk, time.Minute)
	if err := ks.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	return fixture{iss: iss, clk: clk, v: &Verifier{Keys: ks, Issuer: testIssuer, Audience: testAudience, Leeway: 30 * time.Second, Clock: clk}}
}

func (f fixture) std() jwt.Claims {
	return jwt.Claims{
		Issuer:    testIssuer,
		Subject:   "user-1",
		Audience:  jwt.Audience{testAudience},
		Expiry:    jwt.NewNumericDate(t0.Add(time.Hour)),
		NotBefore: jwt.NewNumericDate(t0.Add(-time.Minute)),
	}
}

func TestVerifyAcceptsGoodToken(t *testing.T) {
	f := newFixture(t)
	raw := f.iss.Sign(t, "k1", f.std(), map[string]any{"email": "Fiona@Example.test", "name": "Fiona", "roles": []string{"finance"}, "tenant_id": "acme"})
	c, err := f.v.Verify(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if c.Subject != "user-1" || c.Email != "fiona@example.test" || c.Name != "Fiona" || c.TenantID != "acme" || len(c.Roles) != 1 || c.Roles[0] != "finance" {
		t.Fatalf("claims = %+v", c)
	}
}

func TestVerifyRejects(t *testing.T) {
	f := newFixture(t)
	cases := map[string]func(c *jwt.Claims){
		"wrong issuer":   func(c *jwt.Claims) { c.Issuer = "http://evil.test" },
		"wrong audience": func(c *jwt.Claims) { c.Audience = jwt.Audience{"other"} },
		"expired":        func(c *jwt.Claims) { c.Expiry = jwt.NewNumericDate(t0.Add(-time.Hour)) },
		"not yet valid":  func(c *jwt.Claims) { c.NotBefore = jwt.NewNumericDate(t0.Add(time.Hour)) },
		"no expiry":      func(c *jwt.Claims) { c.Expiry = nil },
		"no subject":     func(c *jwt.Claims) { c.Subject = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			c := f.std()
			mutate(&c)
			_, err := f.v.Verify(context.Background(), f.iss.Sign(t, "k1", c, nil))
			if ae, ok := errx.As(err); !ok || ae.Kind != errx.KindUnauthenticated {
				t.Fatalf("err = %v, want Unauthenticated", err)
			}
		})
	}
}

func TestVerifyLeeway(t *testing.T) {
	f := newFixture(t)
	c := f.std()
	c.Expiry = jwt.NewNumericDate(t0.Add(-10 * time.Second)) // inside the 30 s leeway
	if _, err := f.v.Verify(context.Background(), f.iss.Sign(t, "k1", c, nil)); err != nil {
		t.Fatalf("token inside leeway rejected: %v", err)
	}
	c.Expiry = jwt.NewNumericDate(t0.Add(-2 * time.Minute))
	if _, err := f.v.Verify(context.Background(), f.iss.Sign(t, "k1", c, nil)); err == nil {
		t.Fatal("token beyond leeway accepted")
	}
}

func TestVerifyRejectsForeignSignatureAndGarbage(t *testing.T) {
	f := newFixture(t)
	other := authtest.New(t, "k1") // same kid, different key
	if _, err := f.v.Verify(context.Background(), other.Sign(t, "k1", f.std(), nil)); err == nil {
		t.Fatal("token signed by another key accepted")
	}
	if _, err := f.v.Verify(context.Background(), "not-a-jwt"); err == nil {
		t.Fatal("garbage accepted")
	}
	if _, err := f.v.Verify(context.Background(), f.iss.Sign(t, "unknown-kid", f.std(), nil)); err == nil {
		t.Fatal("unknown kid accepted")
	}
}

func TestRolesClaimAsString(t *testing.T) {
	f := newFixture(t)
	raw := f.iss.Sign(t, "k1", f.std(), map[string]any{"roles": "finance, viewer"})
	c, err := f.v.Verify(context.Background(), raw)
	if err != nil || len(c.Roles) != 2 {
		t.Fatalf("claims = %+v, err = %v", c, err)
	}
}
