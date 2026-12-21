package logx

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/trace"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

// ctxHandler adds request-scoped ids and the trace context to every record, so call
// sites only pass the context.
type ctxHandler struct{ next slog.Handler }

func (h ctxHandler) Enabled(ctx context.Context, l slog.Level) bool { return h.next.Enabled(ctx, l) }

func (h ctxHandler) Handle(ctx context.Context, r slog.Record) error {
	add := func(k, v string) {
		if v != "" {
			r.AddAttrs(slog.String(k, v))
		}
	}
	add("request_id", reqctx.RequestID(ctx))
	add("correlation_id", reqctx.CorrelationID(ctx))
	add("tenant_id", reqctx.TenantID(ctx))
	add("user_id", reqctx.UserID(ctx))
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		add("trace_id", sc.TraceID().String())
		add("span_id", sc.SpanID().String())
	}
	return h.next.Handle(ctx, r)
}

func (h ctxHandler) WithAttrs(a []slog.Attr) slog.Handler { return ctxHandler{h.next.WithAttrs(a)} }
func (h ctxHandler) WithGroup(n string) slog.Handler      { return ctxHandler{h.next.WithGroup(n)} }
