package reqctx

import (
	"context"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	ctx := context.Background()
	ctx = WithRequestID(ctx, "req_1")
	ctx = WithCorrelationID(ctx, "cor_1")
	ctx = WithTenantID(ctx, "ten_1")
	ctx = WithUserID(ctx, "usr_1")
	if RequestID(ctx) != "req_1" || CorrelationID(ctx) != "cor_1" || TenantID(ctx) != "ten_1" || UserID(ctx) != "usr_1" {
		t.Fatalf("values not returned: %q %q %q %q", RequestID(ctx), CorrelationID(ctx), TenantID(ctx), UserID(ctx))
	}
}

func TestEmptyContext(t *testing.T) {
	ctx := context.Background()
	if RequestID(ctx) != "" || CorrelationID(ctx) != "" || TenantID(ctx) != "" || UserID(ctx) != "" {
		t.Fatal("empty context must give empty strings")
	}
}

func TestKeysDoNotCollide(t *testing.T) {
	ctx := WithRequestID(context.Background(), "a")
	ctx = WithCorrelationID(ctx, "b")
	if RequestID(ctx) != "a" || CorrelationID(ctx) != "b" {
		t.Fatal("keys collide")
	}
}

func TestHeaderNames(t *testing.T) {
	if HeaderRequestID != "X-Request-Id" || HeaderCorrelationID != "X-Correlation-Id" {
		t.Fatal("header names changed")
	}
}

func TestNewRequestID(t *testing.T) {
	a, b := NewRequestID(), NewRequestID()
	if !strings.HasPrefix(a, "req_") || len(a) != len("req_")+26 {
		t.Fatalf("bad id %q", a)
	}
	if a == b {
		t.Fatal("ids must be unique")
	}
}
