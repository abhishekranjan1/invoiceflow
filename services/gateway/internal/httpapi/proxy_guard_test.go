package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// The host of an upstream call always comes from configuration; the path must stay in /v1/.
func TestNewRequestRefusesPathsOutsideTheServiceAPI(t *testing.T) {
	u := upstream{bases: map[string]string{"invoice": "http://invoice:8080"}}
	for _, path := range []string{"/admin", "v1/invoices", "/v1/../admin", "//evil.example/v1/x", "/v1/a/../../b"} {
		if _, err := u.newRequest(context.Background(), http.MethodGet, "invoice", path, "", nil); err == nil || !strings.Contains(err.Error(), "outside /v1/") && !strings.Contains(err.Error(), "could not be forwarded") {
			t.Errorf("path %q: got %v, want a refusal", path, err)
		}
	}
}
