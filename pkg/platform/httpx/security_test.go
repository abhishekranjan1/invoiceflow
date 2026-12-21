package httpx

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func serve(r *http.Request) *httptest.ResponseRecorder {
	h := SecurityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestSecurityHeadersAlwaysSet(t *testing.T) {
	w := serve(httptest.NewRequest(http.MethodGet, "/x", nil))
	if w.Code != http.StatusTeapot {
		t.Fatalf("next handler not called: %d", w.Code)
	}
	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"Referrer-Policy":        "no-referrer",
		"X-Frame-Options":        "DENY",
		"Cache-Control":          "no-store",
	}
	for k, v := range want {
		if got := w.Header().Get(k); got != v {
			t.Errorf("%s = %q want %q", k, got, v)
		}
	}
}

func TestHSTSOnlyOverTLS(t *testing.T) {
	if got := serve(httptest.NewRequest(http.MethodGet, "/", nil)).Header().Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("plain http got HSTS %q", got)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.TLS = &tls.ConnectionState{}
	if serve(r).Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("TLS request needs HSTS")
	}
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	if serve(r).Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("forwarded https needs HSTS")
	}
	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-Proto", "http")
	if serve(r).Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("forwarded http must not get HSTS")
	}
}
