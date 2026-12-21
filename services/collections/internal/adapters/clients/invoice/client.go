// Package invoice is the HTTP adapter for policy.InvoiceLookup: collections reads invoices and
// customers only through the invoice service's API, never its database.
package invoice

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

// pageLimit is the largest page the invoice service allows.
const pageLimit = 200

// Config holds the adapter's settings; the caller reads them from the environment.
type Config struct {
	BaseURL  string // invoice service root, e.g. http://invoice:8081
	UserID   string // service principal user id
	TenantID string // service principal tenant
}

// Client implements policy.InvoiceLookup over httpclient.
type Client struct {
	base string
	http *httpclient.Client
}

var _ policy.InvoiceLookup = (*Client)(nil)

// New builds a Client that sends the service principal (role admin) on every request. Extra
// httpclient options (timeouts, retry policy, transport) are applied after the principal.
func New(cfg Config, opts ...httpclient.Option) *Client {
	h := http.Header{}
	httpclient.SetPrincipal(h, cfg.UserID, cfg.TenantID, []string{"admin"})
	all := make([]httpclient.Option, 0, len(h)+len(opts))
	for k := range h {
		all = append(all, httpclient.WithHeader(k, h.Get(k)))
	}
	return &Client{base: strings.TrimRight(cfg.BaseURL, "/"), http: httpclient.New(append(all, opts...)...)}
}

// Get returns one invoice with its customer's name and email. A 404 comes back as the errx
// NotFound the service sent (code invoice.not_found), unchanged.
func (c *Client) Get(ctx context.Context, invoiceID string) (policy.InvoiceInfo, error) {
	var w wireInvoice
	if err := c.http.GetJSON(ctx, c.base+"/v1/invoices/"+url.PathEscape(invoiceID), &w); err != nil {
		return policy.InvoiceInfo{}, err
	}
	info, err := toInfo(w)
	if err != nil {
		return policy.InvoiceInfo{}, err
	}
	out := []policy.InvoiceInfo{info}
	if err := c.fillCustomers(ctx, out); err != nil {
		return policy.InvoiceInfo{}, err
	}
	return out[0], nil
}

// ListOverdue returns every overdue invoice, following next_cursor to the end. The service
// decides what overdue means on its own clock, so asOf is not sent.
func (c *Client) ListOverdue(ctx context.Context, _ time.Time) ([]policy.InvoiceInfo, error) {
	var all []policy.InvoiceInfo
	cursor := ""
	for {
		u := c.base + "/v1/invoices?overdue=true&limit=" + strconv.Itoa(pageLimit)
		if cursor != "" {
			u += "&cursor=" + url.QueryEscape(cursor)
		}
		var page wireInvoiceList
		if err := c.http.GetJSON(ctx, u, &page); err != nil {
			return nil, err
		}
		for _, w := range page.Items {
			info, err := toInfo(w)
			if err != nil {
				return nil, err
			}
			all = append(all, info)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if err := c.fillCustomers(ctx, all); err != nil {
		return nil, err
	}
	return all, nil
}

// fillCustomers looks each distinct customer up once for this call. A missing customer leaves
// the name and email empty; any other failure is returned.
func (c *Client) fillCustomers(ctx context.Context, infos []policy.InvoiceInfo) error {
	cache := map[string]wireCustomer{}
	for i := range infos {
		id := infos[i].CustomerID
		cu, seen := cache[id]
		if !seen {
			err := c.http.GetJSON(ctx, c.base+"/v1/customers/"+url.PathEscape(id), &cu)
			if err != nil {
				if errx.KindOf(err) != errx.KindNotFound {
					return err
				}
				cu = wireCustomer{}
			}
			cache[id] = cu
		}
		infos[i].CustomerName, infos[i].CustomerEmail = cu.Name, cu.Email
	}
	return nil
}
