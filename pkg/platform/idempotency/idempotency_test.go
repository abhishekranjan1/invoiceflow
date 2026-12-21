package idempotency

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func post(h http.Handler, key, body string, tenant string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/disputes", strings.NewReader(body))
	if key != "" {
		req.Header.Set(HeaderKey, key)
	}
	if tenant != "" {
		req = req.WithContext(reqctx.WithTenantID(req.Context(), tenant))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func counting(calls *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"dsp_1"}`))
	})
}

func problemCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var p struct{ Code string }
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("not a problem body: %q", rec.Body.String())
	}
	return p.Code
}

func TestReplay(t *testing.T) {
	var calls atomic.Int32
	h := Middleware(NewMemory(clock.NewFake(t0)), time.Hour)(counting(&calls))

	first := post(h, "k1", `{"a":1}`, "t1")
	if first.Code != 201 || first.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("first: %d %v", first.Code, first.Header())
	}
	again := post(h, "k1", `{"a":1}`, "t1")
	if again.Code != 201 || again.Body.String() != first.Body.String() ||
		again.Header().Get("Idempotent-Replayed") != "true" || again.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("replay: %d %q %v", again.Code, again.Body, again.Header())
	}
	if calls.Load() != 1 {
		t.Fatalf("handler ran %d times", calls.Load())
	}
}

func TestKeyReuseWithDifferentBody(t *testing.T) {
	var calls atomic.Int32
	h := Middleware(NewMemory(clock.NewFake(t0)), time.Hour)(counting(&calls))
	post(h, "k1", `{"a":1}`, "t1")
	rec := post(h, "k1", `{"a":2}`, "t1")
	if rec.Code != 422 || problemCode(t, rec) != "idempotency.key_reuse" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if calls.Load() != 1 {
		t.Fatal("handler must not run again")
	}
}

func TestInProgress(t *testing.T) {
	release, started := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	h := Middleware(NewMemory(clock.NewFake(t0)), time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		close(started)
		<-release
		w.WriteHeader(http.StatusCreated)
	}))
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); post(h, "k1", `{}`, "t1") }()
	<-started
	rec := post(h, "k1", `{}`, "t1")
	if rec.Code != 409 || problemCode(t, rec) != "idempotency.in_progress" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	close(release)
	wg.Wait()
	if rec := post(h, "k1", `{}`, "t1"); rec.Code != 201 || rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("after finish: %d %v", rec.Code, rec.Header())
	}
	if calls.Load() != 1 {
		t.Fatal("handler ran twice")
	}
}

func TestPassThroughAndTenants(t *testing.T) {
	var calls atomic.Int32
	h := Middleware(NewMemory(clock.NewFake(t0)), time.Hour)(counting(&calls))

	post(h, "", `{}`, "") // POST without a key
	post(h, "", `{}`, "") // runs again
	get := httptest.NewRequest(http.MethodGet, "/x", nil)
	get.Header.Set(HeaderKey, "k")
	h.ServeHTTP(httptest.NewRecorder(), get)
	h.ServeHTTP(httptest.NewRecorder(), get) // GET ignores the key
	if calls.Load() != 4 {
		t.Fatalf("pass-through ran %d times, want 4", calls.Load())
	}

	calls.Store(0)
	post(h, "same", `{}`, "t1")
	post(h, "same", `{}`, "t2") // another tenant, own key space
	if calls.Load() != 2 {
		t.Fatalf("tenants share keys: ran %d times", calls.Load())
	}
	post(h, "dk", `{}`, "")        // no tenant means "default"
	post(h, "dk", `{}`, "default") // the same key space
	if calls.Load() != 3 {
		t.Fatalf("empty tenant is not 'default': ran %d times", calls.Load())
	}
}

func TestExpiry(t *testing.T) {
	var calls atomic.Int32
	clk := clock.NewFake(t0)
	h := Middleware(NewMemory(clk), time.Hour)(counting(&calls))
	post(h, "k1", `{}`, "t1")
	clk.Advance(2 * time.Hour)
	if rec := post(h, "k1", `{"different":true}`, "t1"); rec.Code != 201 || rec.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("expired key should run again: %d", rec.Code)
	}
	if calls.Load() != 2 {
		t.Fatalf("ran %d times", calls.Load())
	}
}

func TestBodyStillReadableByHandler(t *testing.T) {
	h := Middleware(NewMemory(clock.NewFake(t0)), time.Hour)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_, _ = w.Write(b)
	}))
	if rec := post(h, "k", "hello", ""); rec.Body.String() != "hello" {
		t.Fatalf("handler saw %q", rec.Body)
	}
}

func TestKeyTooLong(t *testing.T) {
	h := Middleware(NewMemory(clock.NewFake(t0)), time.Hour)(counting(new(atomic.Int32)))
	if rec := post(h, strings.Repeat("k", 256), `{}`, ""); rec.Code != 422 || problemCode(t, rec) != CodeKeyInvalid {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestMemoryStore(t *testing.T) {
	ctx := context.Background()
	s := NewMemory(clock.NewFake(t0))
	if _, ok, _ := s.Get(ctx, "t", "k"); ok {
		t.Fatal("empty store has a key")
	}
	if _, started, _ := s.Begin(ctx, "t", "k", "h", time.Hour); !started {
		t.Fatal("first Begin should start")
	}
	if rec, started, _ := s.Begin(ctx, "t", "k", "h", time.Hour); started || rec.Done {
		t.Fatalf("second Begin: started=%v done=%v", started, rec.Done)
	}
	if err := s.Complete(ctx, "t", "k", Response{Status: 200}); err != nil {
		t.Fatal(err)
	}
	if rec, ok, _ := s.Get(ctx, "t", "k"); !ok || !rec.Done || rec.Response.Status != 200 {
		t.Fatalf("%+v", rec)
	}
	if err := s.Complete(ctx, "t", "missing", Response{Status: 200}); err == nil {
		t.Fatal("Complete on a key never begun should fail")
	}
}
