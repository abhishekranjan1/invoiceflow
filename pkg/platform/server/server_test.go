package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
)

type started struct {
	base   string
	cancel context.CancelFunc
	done   chan error
}

func start(t *testing.T, s Settings, h http.Handler) *started {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	addr := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, Options{
			Name: "testsvc", Version: "t", Settings: s, Handler: h,
			OnReady: func(a string) { addr <- a },
			Logger:  slog.New(slog.NewJSONHandler(io.Discard, nil)),
		})
	}()
	select {
	case a := <-addr:
		t.Cleanup(cancel)
		return &started{base: "http://" + a, cancel: cancel, done: done}
	case err := <-done:
		t.Fatalf("Run returned before listening: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not start")
	}
	return nil
}

func settings() Settings {
	return Settings{Addr: "127.0.0.1:0", LogLevel: "info", Env: "test", ShutdownTimeout: 5 * time.Second}
}

func TestInFlightRequestCompletesDuringShutdown(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	srv := start(t, settings(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-release
		_, _ = w.Write([]byte("finished"))
	}))
	type result struct {
		body string
		err  error
	}
	res := make(chan result, 1)
	go func() {
		resp, err := http.Get(srv.base + "/slow")
		if err != nil {
			res <- result{err: err}
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		res <- result{string(b), err}
	}()
	<-entered
	srv.cancel()
	select {
	case err := <-srv.done:
		t.Fatalf("Run returned while a request was in flight: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	r := <-res
	if r.err != nil || r.body != "finished" {
		t.Fatalf("in-flight request: body %q err %v", r.body, r.err)
	}
	if err := <-srv.done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

func TestBadSettingRefusesToStart(t *testing.T) {
	t.Setenv("SHUTDOWN_TIMEOUT", "soon")
	err := Run(context.Background(), Options{Name: "x", Handler: http.NotFoundHandler()})
	if err == nil || !strings.Contains(err.Error(), "SHUTDOWN_TIMEOUT") {
		t.Fatalf("want a SHUTDOWN_TIMEOUT config error, got %v", err)
	}
	s := settings()
	s.LogLevel = "loud"
	err = Run(context.Background(), Options{Name: "x", Settings: s})
	if err == nil || !strings.Contains(err.Error(), "LOG_LEVEL") {
		t.Fatalf("want a LOG_LEVEL error, got %v", err)
	}
}

func TestSettingsDefaults(t *testing.T) {
	s, err := LoadSettings()
	if err != nil {
		t.Fatal(err)
	}
	if s.Addr != ":8080" || s.LogLevel != "info" || s.Env != "local" || s.TrustPrincipalHeader || s.ShutdownTimeout != 10*time.Second {
		t.Fatalf("defaults wrong: %+v", s)
	}
}

func TestPanicBecomesProblem500(t *testing.T) {
	srv := start(t, settings(), http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }))
	resp, err := http.Get(srv.base + "/x")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 500 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/problem+json") {
		t.Fatalf("status %d type %q body %s", resp.StatusCode, resp.Header.Get("Content-Type"), b)
	}
	if strings.Contains(string(b), "boom") {
		t.Fatalf("panic text leaked: %s", b)
	}
}

func TestProbesAnswer(t *testing.T) {
	srv := start(t, settings(), http.NotFoundHandler())
	for _, p := range []string{"/livez", "/readyz", "/startupz"} {
		resp, err := http.Get(srv.base + p)
		if err != nil {
			t.Fatal(err)
		}
		var body struct{ Status string }
		_ = json.NewDecoder(resp.Body).Decode(&body)
		resp.Body.Close()
		if resp.StatusCode != 200 || body.Status != "ok" {
			t.Fatalf("%s: %d %+v", p, resp.StatusCode, body)
		}
		if resp.Header.Get("X-Request-Id") != "" {
			t.Fatalf("%s should skip the request pipeline", p)
		}
	}
}

func TestRequestIDHeaderPresent(t *testing.T) {
	srv := start(t, settings(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	resp, err := http.Get(srv.base + "/x")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !strings.HasPrefix(resp.Header.Get("X-Request-Id"), "req_") {
		t.Fatalf("X-Request-Id = %q", resp.Header.Get("X-Request-Id"))
	}
	if resp.Header.Get("X-Content-Type-Options") == "" {
		t.Fatal("security headers missing")
	}
}

func principalVia(t *testing.T, trust bool) string {
	t.Helper()
	s := settings()
	s.TrustPrincipalHeader = trust
	srv := start(t, s, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reads the principal the pipeline built, not the raw header.
		if p, ok := principal(r); ok {
			_, _ = w.Write([]byte(p))
		}
	}))
	req, _ := http.NewRequest("GET", srv.base+"/x", nil)
	req.Header.Set("X-Principal-User", "u1")
	req.Header.Set("X-Principal-Tenant", "t1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestPrincipalHeadersIgnoredUnlessEnabled(t *testing.T) {
	if got := principalVia(t, false); got != "" {
		t.Fatalf("headers trusted while disabled: %q", got)
	}
	if got := principalVia(t, true); got != "u1/t1" {
		t.Fatalf("enabled but principal = %q", got)
	}
}

func principal(r *http.Request) (string, bool) {
	p, ok := authx.FromContext(r.Context())
	return p.UserID + "/" + p.TenantID, ok
}
