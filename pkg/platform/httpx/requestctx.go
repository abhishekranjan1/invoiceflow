package httpx

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel/baggage"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/logx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

const (
	headerTraceID = "X-Trace-Id"
	maxIDLen      = 64
)

// validID accepts only short, log-safe ids so a caller cannot inject junk into logs or headers.
func validID(s string) bool {
	if s == "" || len(s) > maxIDLen {
		return false
	}
	for _, c := range s {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '.'
		if !ok {
			return false
		}
	}
	return true
}

// RequestContext takes the request and correlation ids from the headers or makes them,
// stores them in the context and in sanitized baggage, puts the request's logger in the
// context, and sets the X-Request-Id and X-Trace-Id response headers.
func RequestContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := otelx.SanitizeBaggage(r.Context())

		reqID := r.Header.Get(reqctx.HeaderRequestID)
		if !validID(reqID) {
			reqID = reqctx.NewRequestID()
		}
		corrID := r.Header.Get(reqctx.HeaderCorrelationID)
		if !validID(corrID) {
			corrID = reqID
		}
		ctx = reqctx.WithRequestID(ctx, reqID)
		ctx = reqctx.WithCorrelationID(ctx, corrID)
		ctx = withBaggage(ctx, "request.id", reqID, "correlation.id", corrID)

		// Path only: the query string can carry tokens or personal data.
		ctx = logx.WithLogger(ctx, logx.FromContext(ctx).With("method", r.Method, "path", r.URL.Path))

		w.Header().Set(reqctx.HeaderRequestID, reqID)
		if tid := otelx.TraceID(ctx); tid != "" {
			w.Header().Set(headerTraceID, tid)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// withBaggage sets key/value pairs on the context's baggage, keeping existing members.
func withBaggage(ctx context.Context, kv ...string) context.Context {
	b := baggage.FromContext(ctx)
	for i := 0; i+1 < len(kv); i += 2 {
		m, err := baggage.NewMember(kv[i], kv[i+1])
		if err != nil {
			continue
		}
		if nb, err := b.SetMember(m); err == nil {
			b = nb
		}
	}
	return baggage.ContextWithBaggage(ctx, b)
}
