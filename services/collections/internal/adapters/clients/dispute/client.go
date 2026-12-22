// Package dispute is the HTTP adapter for policy.DisputeLookup: collections asks the dispute
// service's API whether an invoice is disputed, and never reads its database.
package dispute

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

// Config holds the adapter's settings; the caller reads them from the environment.
type Config struct {
	BaseURL  string // dispute service root, e.g. http://dispute:8080
	UserID   string // service principal user id
	TenantID string // service principal tenant
}

// Client implements policy.DisputeLookup over httpclient.
type Client struct {
	base string
	http *httpclient.Client
}

var _ policy.DisputeLookup = (*Client)(nil)

// New builds a Client that sends the service principal (role viewer is enough to read) on every
// request. Extra httpclient options are applied after the principal.
func New(cfg Config, opts ...httpclient.Option) *Client {
	h := http.Header{}
	httpclient.SetPrincipal(h, cfg.UserID, cfg.TenantID, []string{"viewer"})
	all := make([]httpclient.Option, 0, len(h)+len(opts))
	for k := range h {
		all = append(all, httpclient.WithHeader(k, h.Get(k)))
	}
	return &Client{base: strings.TrimRight(cfg.BaseURL, "/"), http: httpclient.New(append(all, opts...)...)}
}

type wireStatus struct {
	State string `json:"state"`
}

// State returns the dispute state of the invoice. A state the client does not know is an error,
// so a new state on the other side can never be silently treated as "not disputed".
func (c *Client) State(ctx context.Context, invoiceID string) (policy.DisputeState, error) {
	var w wireStatus
	if err := c.http.GetJSON(ctx, c.base+"/v1/invoices/"+url.PathEscape(invoiceID)+"/dispute-status", &w); err != nil {
		return "", err
	}
	switch s := policy.DisputeState(w.State); s {
	case policy.DisputeNone, policy.DisputeOpen, policy.DisputeUnderReview, policy.DisputeResolved:
		return s, nil
	}
	return "", &unknownStateError{state: w.State}
}

type unknownStateError struct{ state string }

func (e *unknownStateError) Error() string { return "dispute: unknown state " + `"` + e.state + `"` }
