package httpx

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/logx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

// Recover turns a panic in next into a logged stack and a generic 500 problem document.
// It sits outermost, so the request and trace ids may exist only on the response headers
// (set by RequestContext further in); it falls back to those.
func Recover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rw := wrapRecorder(w)
		defer func() {
			rec := recover()
			if rec != nil {
				// A deliberate abort (e.g. a broken proxy stream) is not a failure to report.
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				logx.FromContext(r.Context()).LogAttrs(r.Context(), slog.LevelError, "panic recovered",
					slog.Any("panic", rec), slog.String("stack", string(debug.Stack())))
				if rw.wrote {
					return // too late to change the status; the connection ends with what was sent
				}
				reqID := firstNonEmpty(reqctx.RequestID(r.Context()), w.Header().Get(reqctx.HeaderRequestID))
				traceID := firstNonEmpty(otelx.TraceID(r.Context()), w.Header().Get(headerTraceID))
				writeProblem(w, errx.ToProblem(nil, reqID, traceID, r.URL.Path))
			}
		}()
		next.ServeHTTP(rw, r)
	})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
