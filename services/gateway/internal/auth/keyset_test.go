package auth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/auth/authtest"
)

var t0 = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func TestKeySetFindsKnownKeyAfterRefresh(t *testing.T) {
	iss := authtest.New(t, "k1")
	srv := iss.Server(t)
	ks := NewKeySet(srv.URL, srv.Client(), clock.NewFake(t0), time.Minute)
	if err := ks.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	k, err := ks.Key(context.Background(), "k1")
	if err != nil || k.KeyID != "k1" {
		t.Fatalf("Key = %v, %v", k, err)
	}
}

func TestKeySetUnknownKidRefreshesOnceThenRateLimits(t *testing.T) {
	iss := authtest.New(t, "k1")
	srv := iss.Server(t)
	clk := clock.NewFake(t0)
	ks := NewKeySet(srv.URL, srv.Client(), clk, time.Minute)
	if err := ks.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	base := iss.Fetches()
	for i := 0; i < 5; i++ {
		if _, err := ks.Key(context.Background(), "nope"); !errors.Is(err, ErrUnknownKey) {
			t.Fatalf("err = %v, want ErrUnknownKey", err)
		}
	}
	if got := iss.Fetches() - base; got != 0 {
		t.Fatalf("fetches inside the rate limit window = %d, want 0", got)
	}
	clk.Advance(2 * time.Minute)
	_, _ = ks.Key(context.Background(), "nope")
	_, _ = ks.Key(context.Background(), "nope")
	if got := iss.Fetches() - base; got != 1 {
		t.Fatalf("fetches after the window = %d, want 1", got)
	}
}

func TestKeySetUnavailableWhenNeverLoaded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer srv.Close()
	ks := NewKeySet(srv.URL, srv.Client(), clock.NewFake(t0), time.Minute)
	_, err := ks.Key(context.Background(), "k1")
	if ae, ok := errx.As(err); !ok || ae.Kind != errx.KindUnavailable {
		t.Fatalf("err = %v, want an Unavailable AppError", err)
	}
}

func TestKeySetRunRetriesUntilIdentityProviderIsUp(t *testing.T) {
	iss := authtest.New(t, "k1")
	var up atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !up.Load() {
			w.WriteHeader(503)
			return
		}
		_ = jsonEncode(w, iss.JWKS())
	}))
	defer srv.Close()
	ks := NewKeySet(srv.URL, srv.Client(), clock.System{}, time.Millisecond)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go ks.Run(ctx, time.Hour, 5*time.Millisecond)
	time.Sleep(30 * time.Millisecond)
	up.Store(true)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := ks.Key(ctx, "k1"); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("keys never loaded after the identity provider came up")
}

func jsonEncode(w http.ResponseWriter, v any) error {
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(v)
}
