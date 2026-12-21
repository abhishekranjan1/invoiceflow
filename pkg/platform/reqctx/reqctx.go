// Package reqctx carries request-scoped identifiers in a context.Context.
package reqctx

import (
	"context"

	"github.com/oklog/ulid/v2"
)

const (
	// HeaderRequestID is the HTTP header that carries the request id.
	HeaderRequestID = "X-Request-Id"
	// HeaderCorrelationID is the HTTP header that carries the correlation id.
	HeaderCorrelationID = "X-Correlation-Id"
)

// key is private so no other package can collide with or overwrite our values.
type key int

const (
	keyRequestID key = iota
	keyCorrelationID
	keyTenantID
	keyUserID
)

func with(ctx context.Context, k key, v string) context.Context { return context.WithValue(ctx, k, v) }

func get(ctx context.Context, k key) string {
	s, _ := ctx.Value(k).(string)
	return s
}

// WithRequestID returns ctx carrying the request id.
func WithRequestID(ctx context.Context, id string) context.Context {
	return with(ctx, keyRequestID, id)
}

// RequestID returns the request id, or "" when none is set.
func RequestID(ctx context.Context) string { return get(ctx, keyRequestID) }

// WithCorrelationID returns ctx carrying the correlation id.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	return with(ctx, keyCorrelationID, id)
}

// CorrelationID returns the correlation id, or "" when none is set.
func CorrelationID(ctx context.Context) string { return get(ctx, keyCorrelationID) }

// WithTenantID returns ctx carrying the tenant id.
func WithTenantID(ctx context.Context, id string) context.Context { return with(ctx, keyTenantID, id) }

// TenantID returns the tenant id, or "" when none is set.
func TenantID(ctx context.Context) string { return get(ctx, keyTenantID) }

// WithUserID returns ctx carrying the user id.
func WithUserID(ctx context.Context, id string) context.Context { return with(ctx, keyUserID, id) }

// UserID returns the user id, or "" when none is set.
func UserID(ctx context.Context) string { return get(ctx, keyUserID) }

// NewRequestID returns "req_" followed by a new ULID, so ids sort by time.
func NewRequestID() string { return "req_" + ulid.Make().String() }
