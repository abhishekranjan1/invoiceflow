// Package httpclient is the one outbound HTTP client for service-to-service calls. It adds
// tracing, request ids, baggage, a default timeout, retries, a breaker per host and turns
// problem+json answers into errx errors (design 8.3, 8.6 and 8.8).
package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/resilience"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const (
	// DefaultTimeout bounds a call (all attempts) when the caller's context has no deadline.
	DefaultTimeout = 3 * time.Second
	connectTimeout = time.Second
	maxBodyBytes   = 4 << 20 // cap on a response we buffer

	headerIdempotencyKey = "Idempotency-Key"
)

// Trusted principal headers for service-to-service calls (read by authx.TrustedHeaderAuthenticator).
const (
	HeaderPrincipalUser   = "X-Principal-User"
	HeaderPrincipalTenant = "X-Principal-Tenant"
	HeaderPrincipalRoles  = "X-Principal-Roles"
)

// Response is a fully read, successful (2xx) answer.
type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

// Client is safe for concurrent use.
type Client struct {
	hc       *http.Client
	timeout  time.Duration
	policy   resilience.Policy
	headers  http.Header
	openFor  time.Duration
	bulkhead int

	mu        sync.Mutex
	breakers  map[string]*resilience.Breaker
	bulkheads map[string]*resilience.Bulkhead
}

// Option configures New.
type Option func(*Client)

// WithTimeout sets the default overall timeout used when the context has no deadline.
func WithTimeout(d time.Duration) Option { return func(c *Client) { c.timeout = d } }

// WithRetryPolicy replaces resilience.DefaultPolicy (tests use it to avoid real waits).
func WithRetryPolicy(p resilience.Policy) Option { return func(c *Client) { c.policy = p } }

// WithHeader adds a header sent on every request unless the request already sets it.
func WithHeader(key, value string) Option {
	return func(c *Client) { c.headers.Set(key, value) }
}

// WithTransport sets the base RoundTripper that otelhttp wraps (default: a tuned http.Transport).
func WithTransport(rt http.RoundTripper) Option {
	return func(c *Client) { c.hc.Transport = otelhttp.NewTransport(rt) }
}

// WithBreakerOpenFor sets how long a host's breaker stays open (default 10 s).
func WithBreakerOpenFor(d time.Duration) Option { return func(c *Client) { c.openFor = d } }

// WithBulkhead caps concurrent calls per host; zero (the default) means no cap.
func WithBulkhead(max int) Option { return func(c *Client) { c.bulkhead = max } }

// New builds a Client.
func New(opts ...Option) *Client {
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext
	c := &Client{
		hc:        &http.Client{Transport: otelhttp.NewTransport(base)},
		timeout:   DefaultTimeout,
		policy:    resilience.DefaultPolicy(),
		headers:   http.Header{},
		breakers:  map[string]*resilience.Breaker{},
		bulkheads: map[string]*resilience.Bulkhead{},
	}
	for _, o := range opts {
		o(c)
	}
	return c
}

// SetPrincipal writes the trusted principal headers onto h. Use it on a request that goes to
// another InvoiceFlow service behind the same trust boundary; never forward user input as is.
func SetPrincipal(h http.Header, userID, tenantID string, roles []string) {
	h.Set(HeaderPrincipalUser, userID)
	h.Set(HeaderPrincipalTenant, tenantID)
	h.Set(HeaderPrincipalRoles, strings.Join(roles, ","))
}

// GetJSON sends a GET and decodes a 2xx JSON body into dst. Unknown response fields are
// tolerated, because another service may add fields within a version.
func (c *Client) GetJSON(ctx context.Context, url string, dst any) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return errx.NewInternal("httpclient.bad_request", "Invalid outbound request", err)
	}
	return c.doJSON(ctx, req, dst)
}

// PostJSON sends body as JSON in a POST and decodes a 2xx JSON answer into dst (nil to ignore it).
// The POST is retried only if the caller sets Idempotency-Key; use Do for that.
func (c *Client) PostJSON(ctx context.Context, url string, body, dst any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return errx.NewInternal("httpclient.bad_request", "Invalid outbound request", err)
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return errx.NewInternal("httpclient.bad_request", "Invalid outbound request", err)
	}
	req.Header.Set("Content-Type", "application/json")
	return c.doJSON(ctx, req, dst)
}

func (c *Client) doJSON(ctx context.Context, req *http.Request, dst any) error {
	resp, err := c.Do(ctx, req)
	if err != nil {
		return err
	}
	if dst == nil || len(bytes.TrimSpace(resp.Body)) == 0 {
		return nil
	}
	if err := json.Unmarshal(resp.Body, dst); err != nil {
		return errx.NewInternal("downstream.bad_response", "Unreadable answer from a dependency", err)
	}
	return nil
}

// Do sends req with every rule of the package and returns the 2xx answer. Any other outcome is
// an *errx.AppError. The request body must be replayable (bytes.Reader and strings.Reader are).
func (c *Client) Do(ctx context.Context, req *http.Request) (*Response, error) {
	if _, ok := ctx.Deadline(); !ok && c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	pol := c.policy
	if !c.retrySafe(req) {
		pol.MaxAttempts = 1
	}
	host := req.URL.Host
	br, bh := c.guards(host)

	var out *Response
	err := resilience.Retry(ctx, pol, func(ctx context.Context) error {
		attempt := func() error {
			r, err := c.attempt(ctx, req)
			out = r
			return err
		}
		guarded := func() error {
			err := br.Do(attempt)
			// An open breaker will not close within this call; waiting would be pointless.
			if ae, ok := errx.As(err); ok && ae.Code == "dependency.circuit_open" {
				return ae.WithRetryable(false)
			}
			return err
		}
		if bh != nil {
			return bh.Do(ctx, guarded)
		}
		return guarded()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// retrySafe: GET always; other methods only with an Idempotency-Key (design 8.8).
func (c *Client) retrySafe(req *http.Request) bool {
	return req.Method == http.MethodGet || req.Header.Get(headerIdempotencyKey) != ""
}

func (c *Client) guards(host string) (*resilience.Breaker, *resilience.Bulkhead) {
	c.mu.Lock()
	defer c.mu.Unlock()
	br, ok := c.breakers[host]
	if !ok {
		br = resilience.NewBreaker(resilience.BreakerConfig{Name: host, OpenFor: c.openFor})
		c.breakers[host] = br
	}
	if c.bulkhead <= 0 {
		return br, nil
	}
	bh, ok := c.bulkheads[host]
	if !ok {
		bh = resilience.NewBulkhead(host, c.bulkhead)
		c.bulkheads[host] = bh
	}
	return br, bh
}

// attempt performs one HTTP round trip and classifies the outcome.
func (c *Client) attempt(ctx context.Context, orig *http.Request) (*Response, error) {
	req := orig.Clone(ctx)
	if orig.GetBody != nil {
		b, err := orig.GetBody()
		if err != nil {
			return nil, errx.NewInternal("httpclient.bad_request", "Invalid outbound request", err)
		}
		req.Body = b
	}
	c.decorate(ctx, req)

	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return &Response{StatusCode: resp.StatusCode, Header: resp.Header, Body: body}, nil
	}
	return nil, errorFromResponse(resp.StatusCode, resp.Header, body)
}

// decorate adds the headers every outbound call carries.
func (c *Client) decorate(ctx context.Context, req *http.Request) {
	for k, vs := range c.headers {
		if req.Header.Get(k) == "" {
			req.Header[k] = append([]string(nil), vs...)
		}
	}
	rid := reqctx.RequestID(ctx)
	if rid == "" {
		rid = reqctx.NewRequestID()
	}
	req.Header.Set("X-Request-Id", rid)
	if cid := reqctx.CorrelationID(ctx); cid != "" {
		req.Header.Set("X-Correlation-Id", cid)
	}
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "application/json")
	}
	// Baggage is cut to the allow-list before it leaves the process.
	carrier := map[string]string{}
	otelx.Inject(otelx.SanitizeBaggage(ctx), carrier)
	for k, v := range carrier {
		req.Header.Set(k, v)
	}
}

// transportError maps a network failure to a retryable Unavailable error; a caller cancel is not retryable.
func transportError(ctx context.Context, err error) error {
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled) && !errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errx.NewUnavailable("dependency.canceled", "The call to a dependency was canceled").WithRetryable(false).WithCause(err)
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return errx.NewUnavailable("dependency.timeout", "A dependency did not answer in time").WithCause(err)
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		err = fmt.Errorf("%s %s: %w", ue.Op, redactURL(ue.URL), ue.Err)
	}
	return errx.NewUnavailable("dependency.unreachable", "A dependency could not be reached").WithCause(err)
}

// redactURL keeps scheme and host only, so query strings never reach logs through the cause.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "?"
	}
	return u.Scheme + "://" + u.Host
}
