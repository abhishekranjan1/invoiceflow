package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/logx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

const testTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"

func ctxWithIDs(ctx context.Context) context.Context {
	tid, _ := trace.TraceIDFromHex(testTraceID)
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	ctx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}))
	return reqctx.WithRequestID(ctx, "req_test1")
}

func logCtx(buf *bytes.Buffer) context.Context {
	return logx.WithLogger(context.Background(), logx.New(logx.Config{Service: "t", Writer: buf, Level: slog.LevelDebug}))
}

func TestWrapSuccessPassesThrough(t *testing.T) {
	h := Wrap(func(w http.ResponseWriter, r *http.Request) error {
		w.WriteHeader(http.StatusCreated)
		return nil
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/x", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestWrapAppErrorWritesProblem(t *testing.T) {
	h := Wrap(func(w http.ResponseWriter, r *http.Request) error {
		return errx.NewNotFound("invoice.not_found", "Invoice not found")
	})
	req := httptest.NewRequest("GET", "/v1/invoices/inv_1", nil).WithContext(ctxWithIDs(context.Background()))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("status = %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Fatalf("content type = %q", ct)
	}
	var p errx.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Code != "invoice.not_found" || p.Status != 404 || p.RequestID != "req_test1" || p.TraceID != testTraceID || p.Instance != "/v1/invoices/inv_1" {
		t.Fatalf("problem = %+v", p)
	}
}

func TestWrapStatusOverrideAndFieldErrors(t *testing.T) {
	h := Wrap(func(w http.ResponseWriter, r *http.Request) error {
		return errx.NewInvalid("body.too_large", "Too large", errx.FieldError{Field: "f", Code: "c", Message: "m"}).WithStatus(413)
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/x", nil))
	var p errx.Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != 413 || p.Status != 413 || len(p.Errors) != 1 {
		t.Fatalf("code=%d problem=%+v", rec.Code, p)
	}
}

func TestWrapUnexpectedErrorIsGenericAndLogged(t *testing.T) {
	var buf bytes.Buffer
	h := Wrap(func(w http.ResponseWriter, r *http.Request) error {
		return errors.New("pq: secret connection detail")
	})
	req := httptest.NewRequest("GET", "/x", nil).WithContext(logCtx(&buf))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 500 {
		t.Fatalf("status = %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("cause leaked to client: %s", rec.Body.String())
	}
	line := buf.String()
	if !strings.Contains(line, "secret connection detail") || !strings.Contains(line, `"level":"ERROR"`) {
		t.Fatalf("log = %s", line)
	}
}

func TestWrapAppErrorCauseNotLeakedButLoggedFor5xx(t *testing.T) {
	var buf bytes.Buffer
	h := Wrap(func(w http.ResponseWriter, r *http.Request) error {
		return errx.NewInternal("x.fail", "Failed", errors.New("db down"))
	})
	req := httptest.NewRequest("GET", "/x", nil).WithContext(logCtx(&buf))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "db down") {
		t.Fatal("cause leaked")
	}
	if !strings.Contains(buf.String(), "db down") {
		t.Fatalf("cause not logged: %s", buf.String())
	}
}

func TestWrapClientErrorNotLoggedAsError(t *testing.T) {
	var buf bytes.Buffer
	h := Wrap(func(w http.ResponseWriter, r *http.Request) error {
		return errx.NewNotFound("a.b", "nope")
	})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil).WithContext(logCtx(&buf)))
	if strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("4xx logged as error: %s", buf.String())
	}
}

func TestRecoverTurnsPanicInto500Problem(t *testing.T) {
	var buf bytes.Buffer
	h := Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic("boom-secret") }))
	req := httptest.NewRequest("GET", "/x", nil).WithContext(logCtx(&buf))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 500 || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("code=%d ct=%q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if strings.Contains(rec.Body.String(), "boom-secret") {
		t.Fatal("panic value leaked")
	}
	var p errx.Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.Code != errx.CodeInternal {
		t.Fatalf("problem = %+v", p)
	}
	if !strings.Contains(buf.String(), "boom-secret") || !strings.Contains(buf.String(), "stack") {
		t.Fatalf("log = %s", buf.String())
	}
}

func TestRecoverNoPanicPassesThrough(t *testing.T) {
	h := Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != 204 {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestRecoverUsesIDsFromResponseHeadersWhenOutermost(t *testing.T) {
	// Recover runs outside RequestContext, so the ids are only on the response headers.
	h := Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-Id", "req_hdr")
		w.Header().Set("X-Trace-Id", testTraceID)
		panic("x")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	var p errx.Problem
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if p.RequestID != "req_hdr" || p.TraceID != testTraceID {
		t.Fatalf("problem = %+v", p)
	}
}

func TestRecoverAfterHeadersWrittenDoesNotAppend(t *testing.T) {
	h := Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(202)
		panic("late")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x", nil))
	if rec.Code != 202 || rec.Body.Len() != 0 {
		t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestRecoverRepanicsAbortHandler(t *testing.T) {
	h := Recover(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { panic(http.ErrAbortHandler) }))
	defer func() {
		if r := recover(); r != http.ErrAbortHandler {
			t.Fatalf("recovered %v", r)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
}

func TestChainFirstIsOutermost(t *testing.T) {
	var order []string
	mw := func(name string) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, name)
				next.ServeHTTP(w, r)
			})
		}
	}
	h := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { order = append(order, "h") }), mw("a"), mw("b"))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
	if strings.Join(order, ",") != "a,b,h" {
		t.Fatalf("order = %v", order)
	}
}
