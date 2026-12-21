// Package idempotency makes POST requests safe to repeat: the first request with an
// Idempotency-Key runs, later ones with the same key get the saved response back.
package idempotency

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
)

// Header names and codes.
const (
	HeaderKey      = "Idempotency-Key"
	HeaderReplayed = "Idempotent-Replayed"

	CodeKeyReuse   = "idempotency.key_reuse"
	CodeInProgress = "idempotency.in_progress"
	CodeKeyInvalid = "idempotency.key_invalid"

	// DefaultTenant is used when the request context has no tenant id.
	DefaultTenant = "default"

	maxKeyLen  = 255
	maxBodyLen = 1 << 20
)

// Response is the saved answer to the first request.
type Response struct {
	Status      int
	ContentType string
	Body        []byte
}

// Record is what a store holds for one (tenant, key).
type Record struct {
	RequestHash string
	// Done is false while the first request is still running.
	Done     bool
	Response Response
}

// Store keeps keys and their responses. Keys older than the ttl given to Begin are treated as absent.
type Store interface {
	// Begin claims (tenant, key). When it is free (or expired) it returns started=true and the
	// caller must run the request and call Complete. Otherwise it returns the existing record.
	Begin(ctx context.Context, tenant, key, requestHash string, ttl time.Duration) (rec Record, started bool, err error)
	// Complete saves the response for a key claimed with Begin.
	Complete(ctx context.Context, tenant, key string, resp Response) error
	// Get returns the record for (tenant, key) if there is one (expiry is not checked).
	Get(ctx context.Context, tenant, key string) (Record, bool, error)
}

// HashRequest is the fingerprint compared on a repeat: method, path, query and body.
func HashRequest(method, path, rawQuery string, body []byte) string {
	h := sha256.New()
	for _, p := range []string{method, path, rawQuery} {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

// Middleware makes POST requests that carry an Idempotency-Key idempotent for ttl. Other
// requests pass through. The tenant comes from reqctx.TenantID, or "default" when empty, so
// put it after the middleware that sets the tenant.
//
// A repeat of a finished request replays status, content type and body with
// Idempotent-Replayed: true. The same key with a different request is errx Invalid
// "idempotency.key_reuse"; a repeat while the first is still running is errx Conflict
// "idempotency.in_progress". Every response, including errors, is saved. If the first
// request is lost (process dies) its key stays "in progress" until ttl passes.
func Middleware(store Store, ttl time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := r.Header.Get(HeaderKey)
			if r.Method != http.MethodPost || key == "" {
				next.ServeHTTP(w, r)
				return
			}
			if len(key) > maxKeyLen {
				writeErr(w, r, errx.NewInvalid(CodeKeyInvalid, "Idempotency-Key is too long"))
				return
			}
			body, err := io.ReadAll(io.LimitReader(r.Body, maxBodyLen+1))
			if err != nil || len(body) > maxBodyLen {
				writeErr(w, r, errx.NewInvalid("request.too_large", "request body is too large").WithStatus(http.StatusRequestEntityTooLarge))
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))

			tenant := reqctx.TenantID(r.Context())
			if tenant == "" {
				tenant = DefaultTenant
			}
			hash := HashRequest(r.Method, r.URL.Path, r.URL.RawQuery, body)
			rec, started, err := store.Begin(r.Context(), tenant, key, hash, ttl)
			if err != nil {
				writeErr(w, r, errx.NewInternal("idempotency.store_failed", "could not check the idempotency key", err))
				return
			}
			if !started {
				switch {
				case rec.RequestHash != hash:
					writeErr(w, r, errx.NewInvalid(CodeKeyReuse, "Idempotency-Key was already used with a different request"))
				case !rec.Done:
					writeErr(w, r, errx.NewConflict(CodeInProgress, "a request with this Idempotency-Key is still running").WithRetryable(true))
				default:
					replay(w, rec.Response)
				}
				return
			}

			rec2 := httptest.NewRecorder()
			next.ServeHTTP(rec2, r)
			res := rec2.Result()
			resp := Response{Status: res.StatusCode, ContentType: res.Header.Get("Content-Type"), Body: rec2.Body.Bytes()}
			// Save with a context that outlives a client that hung up, or the key stays "running".
			if err := store.Complete(context.WithoutCancel(r.Context()), tenant, key, resp); err != nil {
				writeErr(w, r, errx.NewInternal("idempotency.store_failed", "could not save the idempotency key", err))
				return
			}
			for k, v := range res.Header {
				w.Header()[k] = v
			}
			w.WriteHeader(resp.Status)
			_, _ = w.Write(resp.Body)
		})
	}
}

func replay(w http.ResponseWriter, resp Response) {
	if resp.ContentType != "" {
		w.Header().Set("Content-Type", resp.ContentType)
	}
	w.Header().Set(HeaderReplayed, "true")
	w.WriteHeader(resp.Status)
	_, _ = w.Write(resp.Body)
}

func writeErr(w http.ResponseWriter, r *http.Request, err error) {
	p := errx.ToProblem(err, reqctx.RequestID(r.Context()), "", r.URL.Path)
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}
