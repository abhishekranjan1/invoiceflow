package health

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeChecker struct {
	name string
	fn   func(context.Context) error
}

func (f fakeChecker) Name() string                    { return f.name }
func (f fakeChecker) Check(ctx context.Context) error { return f.fn(ctx) }

func ok(name string) Checker { return fakeChecker{name, func(context.Context) error { return nil }} }
func bad(name string) Checker {
	return fakeChecker{name, func(context.Context) error { return errors.New("secret detail") }}
}

func get(h http.Handler) (*httptest.ResponseRecorder, map[string]any) {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w, m
}

func TestLiveAlways200EvenWithFailingChecker(t *testing.T) {
	w, m := get(Handler(Live, bad("db")))
	if w.Code != 200 || m["status"] != "ok" {
		t.Fatalf("%d %v", w.Code, m)
	}
}

func TestReadyAllOK(t *testing.T) {
	w, m := get(Handler(Ready, ok("db"), ok("nats")))
	if w.Code != 200 || m["status"] != "ok" {
		t.Fatalf("%d %v", w.Code, m)
	}
	checks := m["checks"].(map[string]any)
	if checks["db"] != "ok" || checks["nats"] != "ok" {
		t.Fatalf("%v", checks)
	}
	if w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("content type %q", w.Header().Get("Content-Type"))
	}
}

func TestReadyFailureIs503AndHidesDetail(t *testing.T) {
	w, m := get(Handler(Ready, ok("db"), bad("nats")))
	if w.Code != http.StatusServiceUnavailable || m["status"] != "fail" {
		t.Fatalf("%d %v", w.Code, m)
	}
	if m["checks"].(map[string]any)["nats"] != "fail" {
		t.Fatalf("%v", m)
	}
	if strings.Contains(w.Body.String(), "secret detail") {
		t.Fatal("error text leaked")
	}
}

func TestStartupUsesCheckers(t *testing.T) {
	if w, _ := get(Handler(Startup, bad("x"))); w.Code != 503 {
		t.Fatal(w.Code)
	}
}

func TestSlowCheckerTimesOut(t *testing.T) {
	slow := fakeChecker{"slow", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	start := time.Now()
	w, _ := get(Handler(Ready, slow))
	if w.Code != 503 {
		t.Fatal(w.Code)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestNoCheckersIsReady(t *testing.T) {
	if w, _ := get(Handler(Ready)); w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestMountServesPaths(t *testing.T) {
	mux := http.NewServeMux()
	Mount(mux, []Checker{bad("db")}, nil)
	for path, want := range map[string]int{"/livez": 200, "/readyz": 503, "/startupz": 200} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Errorf("%s: %d want %d", path, w.Code, want)
		}
	}
}
