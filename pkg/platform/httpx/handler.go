package httpx

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/logx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

// ProblemContentType is the RFC 9457 media type.
const ProblemContentType = "application/problem+json"

// Handler is an http handler that returns an error instead of writing it; Wrap is the one
// place that turns the error into a response.
type Handler func(http.ResponseWriter, *http.Request) error

// Wrap adapts h to http.Handler. A returned error becomes a problem document whose status
// comes from the error kind. Unexpected (non-AppError) errors are shown generically.
func Wrap(h Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		err := h(w, r)
		if err == nil {
			return
		}
		p := errx.ToProblem(err, reqctx.RequestID(r.Context()), otelx.TraceID(r.Context()), r.URL.Path)
		// Client mistakes are not alerts; only server-side failures log at error level, with the cause.
		if _, ok := errx.As(err); !ok || p.Status >= http.StatusInternalServerError {
			logx.FromContext(r.Context()).LogAttrs(r.Context(), slog.LevelError, "request failed",
				slog.String("code", p.Code), slog.Int("status", p.Status), slog.String("error", err.Error()))
		}
		writeProblem(w, p)
	})
}

// writeProblem writes p with the problem content type. Encoding a plain struct cannot fail
// in practice; if the client has gone away there is nothing useful left to do.
func writeProblem(w http.ResponseWriter, p errx.Problem) {
	w.Header().Set("Content-Type", ProblemContentType)
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// Chain applies mws to h so that the first middleware is the outermost.
func Chain(h http.Handler, mws ...func(http.Handler) http.Handler) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}
