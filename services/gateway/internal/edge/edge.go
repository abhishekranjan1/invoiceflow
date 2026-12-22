// Package edge holds the gateway's outermost middleware: hardening headers, CORS, body limit
// and rate limits (design 8.1 steps 5 and 6).
package edge

import (
	"container/list"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
)

// SecurityHeaders sets the hardening headers on every response. The API returns no documents
// a browser should render, so the CSP forbids everything. HSTS is sent when hsts is true (the
// gateway sits behind TLS) or when the request itself came over TLS.
func SecurityHeaders(hsts bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("X-Frame-Options", "DENY")
			h.Set("Cache-Control", "no-store")
			if hsts || r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
				h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// StripPrincipalHeaders removes every inbound X-Principal-* header. Only the gateway sets them,
// after it has verified a token, so a caller can never claim an identity by sending them.
func StripPrincipalHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k := range r.Header {
			if strings.HasPrefix(strings.ToLower(k), "x-principal-") {
				delete(r.Header, k)
			}
		}
		next.ServeHTTP(w, r)
	})
}

const (
	corsAllowHeaders  = "Authorization, Content-Type, Idempotency-Key, If-Match, X-Request-Id, X-Correlation-Id, traceparent, tracestate, baggage"
	corsExposeHeaders = "ETag, Location, Retry-After, X-Request-Id, X-Trace-Id"
	corsMaxAge        = "600"
)

// CORS answers cross-origin requests for the listed origins only. The list is explicit: a "*"
// entry is ignored, and credentials (cookies) are never allowed, because the SPA sends a bearer token.
func CORS(origins []string) func(http.Handler) http.Handler {
	allowed := slices.DeleteFunc(slices.Clone(origins), func(o string) bool { return o == "*" || o == "" })
	return func(next http.Handler) http.Handler {
		return httpx.Wrap(func(w http.ResponseWriter, r *http.Request) error {
			origin := r.Header.Get("Origin")
			if origin == "" {
				next.ServeHTTP(w, r)
				return nil
			}
			w.Header().Add("Vary", "Origin")
			ok := slices.Contains(allowed, origin)
			preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			switch {
			case preflight && !ok:
				return errx.NewForbidden("cors.origin_not_allowed", "This origin is not allowed")
			case preflight:
				h := w.Header()
				h.Set("Access-Control-Allow-Origin", origin)
				h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
				h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
				h.Set("Access-Control-Max-Age", corsMaxAge)
				h.Add("Vary", "Access-Control-Request-Method, Access-Control-Request-Headers")
				w.WriteHeader(http.StatusNoContent)
				return nil
			}
			if ok {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Expose-Headers", corsExposeHeaders)
			}
			next.ServeHTTP(w, r)
			return nil
		})
	}
}

// BodyLimit caps request bodies. A handler that reads past the cap gets an error that
// MapBodyError turns into a 413 problem.
func BodyLimit(max int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil {
				r.Body = http.MaxBytesReader(w, r.Body, max)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func readAll(r *http.Request) ([]byte, error) { return io.ReadAll(r.Body) }

// MapBodyError converts a body read error into an AppError (413 when the cap was hit).
func MapBodyError(err error) error {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		return errx.NewInvalid("request.too_large", "The request body is too large").WithStatus(http.StatusRequestEntityTooLarge)
	}
	return errx.NewInvalid("request.unreadable", "The request body could not be read").WithCause(err)
}

// LimiterConfig sets one family of token buckets (per user or per IP).
type LimiterConfig struct {
	PerMinute int // sustained rate per key
	Burst     int
	MaxKeys   int // bound on tracked keys; the least recently used is evicted
	Clock     clock.Clock
}

// Limiter keeps a token bucket per key in a bounded LRU map.
type Limiter struct {
	cfg LimiterConfig
	mu  sync.Mutex
	lru *list.List // front = most recent; values are *entry
	idx map[string]*list.Element
}

type entry struct {
	key string
	lim *rate.Limiter
}

// NewLimiter builds a Limiter; non-positive settings are raised to 1.
func NewLimiter(c LimiterConfig) *Limiter {
	c.PerMinute, c.Burst, c.MaxKeys = max(c.PerMinute, 1), max(c.Burst, 1), max(c.MaxKeys, 1)
	return &Limiter{cfg: c, lru: list.New(), idx: map[string]*list.Element{}}
}

// Len is the number of tracked keys.
func (l *Limiter) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.lru.Len()
}

// Allow takes one token for key. When none is left it returns false and how long to wait.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	now := l.cfg.Clock.Now()
	l.mu.Lock()
	el, ok := l.idx[key]
	if ok {
		l.lru.MoveToFront(el)
	} else {
		if l.lru.Len() >= l.cfg.MaxKeys {
			old := l.lru.Back()
			l.lru.Remove(old)
			delete(l.idx, old.Value.(*entry).key)
		}
		lim := rate.NewLimiter(rate.Every(time.Minute/time.Duration(l.cfg.PerMinute)), l.cfg.Burst)
		el = l.lru.PushFront(&entry{key: key, lim: lim})
		l.idx[key] = el
	}
	lim := el.Value.(*entry).lim
	l.mu.Unlock()

	r := lim.ReserveN(now, 1)
	if !r.OK() {
		return false, time.Minute
	}
	if d := r.DelayFrom(now); d > 0 {
		r.CancelAt(now) // do not borrow from the future
		return false, d
	}
	return true, 0
}

// Limit applies l with the key chosen by keyFn; an empty key is not limited.
func Limit(l *Limiter, keyFn func(*http.Request) string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return httpx.Wrap(func(w http.ResponseWriter, r *http.Request) error {
			if key := keyFn(r); key != "" {
				if ok, wait := l.Allow(key); !ok {
					secs := int(math.Ceil(wait.Seconds()))
					w.Header().Set("Retry-After", strconv.Itoa(max(secs, 1)))
					return errx.NewUnavailable("rate.limited", "Too many requests, try again later").
						WithStatus(http.StatusTooManyRequests).WithRetryable(true)
				}
			}
			next.ServeHTTP(w, r)
			return nil
		})
	}
}

// ClientIP is the peer address. X-Forwarded-For is deliberately ignored: without a known proxy
// list a caller could put anything there and dodge the limit.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
