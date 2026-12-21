package errx

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestConstructorsSetKind(t *testing.T) {
	cases := []struct {
		err  *AppError
		kind Kind
		code int
	}{
		{NewNotFound("a.nf", "m"), KindNotFound, http.StatusNotFound},
		{NewInvalid("a.inv", "m"), KindInvalid, http.StatusUnprocessableEntity},
		{NewConflict("a.cf", "m"), KindConflict, http.StatusConflict},
		{NewUnauthenticated("a.ua", "m"), KindUnauthenticated, http.StatusUnauthorized},
		{NewForbidden("a.fb", "m"), KindForbidden, http.StatusForbidden},
		{NewUnavailable("a.un", "m"), KindUnavailable, http.StatusServiceUnavailable},
		{NewInternal("a.in", "m", nil), KindInternal, http.StatusInternalServerError},
	}
	for _, c := range cases {
		if c.err.Kind != c.kind {
			t.Errorf("%s: kind %v want %v", c.err.Code, c.err.Kind, c.kind)
		}
		if got := StatusFor(c.kind); got != c.code {
			t.Errorf("%v: status %d want %d", c.kind, got, c.code)
		}
		if c.err.Status() != c.code {
			t.Errorf("%s: Status() %d want %d", c.err.Code, c.err.Status(), c.code)
		}
	}
}

func TestStatusForUnknownKindIs500(t *testing.T) {
	if StatusFor(Kind(99)) != http.StatusInternalServerError {
		t.Fatal("unknown kind must be 500")
	}
}

func TestIsRetryable(t *testing.T) {
	if !IsRetryable(NewUnavailable("x.y", "m")) {
		t.Error("unavailable should be retryable")
	}
	if IsRetryable(NewNotFound("x.y", "m")) {
		t.Error("not found should not be retryable")
	}
	if !IsRetryable(NewConflict("x.y", "m").WithRetryable(true)) {
		t.Error("explicit retryable lost")
	}
	if IsRetryable(errors.New("plain")) || IsRetryable(nil) {
		t.Error("plain and nil errors are not retryable")
	}
	wrapped := fmt.Errorf("ctx: %w", NewUnavailable("x.y", "m"))
	if !IsRetryable(wrapped) {
		t.Error("wrapped retryable lost")
	}
}

func TestCauseIsWrappedNotExposed(t *testing.T) {
	cause := errors.New("pq: password=hunter2")
	e := NewInternal("db.fail", "storage failed", cause)
	if !errors.Is(e, cause) {
		t.Fatal("cause must unwrap")
	}
	if strings.Contains(e.Error(), "hunter2") == false {
		t.Fatal("Error() is for logs and should include the cause")
	}
	p := ToProblem(e, "req_1", "tr", "/x")
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "hunter2") {
		t.Fatalf("cause leaked into problem: %s", b)
	}
}

func TestToProblemAppError(t *testing.T) {
	e := NewNotFound("invoice.not_found", "Invoice not found").
		WithDetail("No invoice with id inv_1")
	p := ToProblem(fmt.Errorf("wrap: %w", e), "req_1", "trace1", "/v1/invoices/inv_1")
	if p.Status != 404 || p.Code != "invoice.not_found" || p.Title != "Invoice not found" ||
		p.Detail != "No invoice with id inv_1" || p.Instance != "/v1/invoices/inv_1" ||
		p.RequestID != "req_1" || p.TraceID != "trace1" {
		t.Fatalf("unexpected problem %+v", p)
	}
	if !strings.HasSuffix(p.Type, "/invoice.not_found") {
		t.Fatalf("type %q", p.Type)
	}
	b, _ := json.Marshal(p)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, k := range []string{"type", "title", "status", "code", "detail", "instance", "request_id", "trace_id"} {
		if _, ok := m[k]; !ok {
			t.Errorf("missing json field %q in %s", k, b)
		}
	}
	if _, ok := m["errors"]; ok {
		t.Error("errors must be omitted when there are none")
	}
}

func TestToProblemFieldErrors(t *testing.T) {
	e := NewInvalid("request.invalid", "Invalid request", FieldError{Field: "amount", Code: "required", Message: "is required"})
	p := ToProblem(e, "r", "t", "/p")
	if p.Status != 422 || len(p.Errors) != 1 || p.Errors[0].Field != "amount" {
		t.Fatalf("unexpected %+v", p)
	}
}

func TestToProblemUnknownErrorIsGeneric500(t *testing.T) {
	p := ToProblem(errors.New("connection refused to 10.0.0.5"), "req_9", "tr9", "/z")
	if p.Status != 500 || p.Title != "Internal error" || p.Code != CodeInternal {
		t.Fatalf("unexpected %+v", p)
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "10.0.0.5") {
		t.Fatalf("leaked: %s", b)
	}
	if p.RequestID != "req_9" || p.TraceID != "tr9" {
		t.Fatal("ids lost")
	}
	if ToProblem(nil, "r", "t", "/").Status != 500 {
		t.Fatal("nil error should still give a 500 problem")
	}
}

func TestWithStatusOverride(t *testing.T) {
	e := NewInvalid("request.too_large", "Too large").WithStatus(http.StatusRequestEntityTooLarge)
	if e.Status() != 413 || ToProblem(e, "", "", "").Status != 413 {
		t.Fatal("override ignored")
	}
}

func TestAsAndKindOf(t *testing.T) {
	e := fmt.Errorf("x: %w", NewForbidden("a.b", "m"))
	if ae, ok := As(e); !ok || ae.Code != "a.b" {
		t.Fatal("As failed")
	}
	if KindOf(e) != KindForbidden || KindOf(errors.New("p")) != KindInternal {
		t.Fatal("KindOf wrong")
	}
}

func TestKindString(t *testing.T) {
	if KindNotFound.String() != "not_found" || Kind(99).String() != "internal" {
		t.Fatal("kind string")
	}
}
