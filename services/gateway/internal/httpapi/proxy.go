package httpapi

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/edge"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/routes"
)

// Request headers passed to the owner. Everything else is dropped, so nothing a caller sends
// (Cookie, X-Principal-*, X-Forwarded-*) reaches a service unless listed here.
var forwardRequest = []string{"Content-Type", "Accept", "Idempotency-Key", "If-Match"}

// Response headers passed back to the caller.
var forwardResponse = []string{"Content-Type", "ETag", "Location", "Retry-After", "Idempotency-Replayed"}

// upstream calls the services with the trusted principal headers set from the verified token.
type upstream struct {
	client *httpclient.Client
	bases  map[string]string
}

func (u upstream) newRequest(ctx context.Context, method, owner, path, rawQuery string, body []byte) (*http.Request, error) {
	// The host always comes from the configured base; the path must stay inside the service API.
	if !strings.HasPrefix(path, "/v1/") || strings.Contains(path, "..") {
		return nil, errx.NewInternal("gateway.bad_upstream_request", "The request could not be forwarded", fmt.Errorf("upstream path %q is outside /v1/", path))
	}
	target := strings.TrimRight(u.bases[owner], "/") + path
	if rawQuery != "" {
		target += "?" + rawQuery
	}
	var rd io.Reader
	if len(body) > 0 {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, rd) // #nosec G704 -- host is the configured upstream base; the path is checked above
	if err != nil {
		return nil, errx.NewInternal("gateway.bad_upstream_request", "The request could not be forwarded", err)
	}
	p, ok := authx.FromContext(ctx)
	if !ok {
		return nil, errx.NewUnauthenticated("auth.unauthenticated", "Authentication is required")
	}
	httpclient.SetPrincipal(req.Header, p.UserID, p.TenantID, p.Roles)
	return req, nil
}

// proxy forwards one declared route to its owner and relays the answer unchanged. An error from
// the owner comes back as a problem document carrying this request's id.
func (u upstream) proxy(rt routes.Route) httpx.Handler {
	return func(w http.ResponseWriter, r *http.Request) error {
		var body []byte
		if r.Body != nil {
			var err error
			if body, err = io.ReadAll(r.Body); err != nil {
				return edge.MapBodyError(err)
			}
		}
		req, err := u.newRequest(r.Context(), r.Method, rt.Upstream, routes.UpstreamPath(r.URL.EscapedPath()), r.URL.RawQuery, body)
		if err != nil {
			return err
		}
		for _, h := range forwardRequest {
			if v := r.Header.Get(h); v != "" {
				req.Header.Set(h, v)
			}
		}
		resp, err := u.client.Do(r.Context(), req)
		if err != nil {
			return err
		}
		for _, h := range forwardResponse {
			if v := resp.Header.Get(h); v != "" {
				w.Header().Set(h, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(resp.Body) // #nosec G705 -- relays our own services' JSON; the edge sets nosniff and a CSP
		return nil
	}
}

// escape makes an id safe inside a path segment.
func escape(s string) string { return url.PathEscape(s) }
