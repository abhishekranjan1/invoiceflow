// Package authtest is a stand-in identity provider for tests: it makes signing keys, a JWKS
// document and signed tokens, so no test needs a real Dex.
package authtest

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Issuer holds one signing key and serves its public half as a JWKS.
type Issuer struct {
	KeyID string
	key   *rsa.PrivateKey
	mu    sync.Mutex
	hits  int
}

// New makes an Issuer with a fresh 2048-bit key.
func New(t testing.TB, kid string) *Issuer {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return &Issuer{KeyID: kid, key: k}
}

// JWKS is the public key set document.
func (i *Issuer) JWKS() jose.JSONWebKeySet {
	return jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &i.key.PublicKey, KeyID: i.KeyID, Algorithm: "RS256", Use: "sig"}}}
}

// Server serves the JWKS on a random port and counts the fetches.
func (i *Issuer) Server(t testing.TB) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		i.mu.Lock()
		i.hits++
		i.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(i.JWKS())
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Fetches is how many times the JWKS server was asked for keys.
func (i *Issuer) Fetches() int {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.hits
}

// Sign signs claims (std plus extra) with the issuer's key, using kid as the key id header.
func (i *Issuer) Sign(t testing.TB, kid string, std jwt.Claims, extra map[string]any) string {
	t.Helper()
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: i.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", kid))
	if err != nil {
		t.Fatal(err)
	}
	b := jwt.Signed(sig).Claims(std)
	if len(extra) > 0 {
		b = b.Claims(extra)
	}
	raw, err := b.Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}
