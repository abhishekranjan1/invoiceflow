// Package routes is the declared route table of the gateway: which service owns each path and
// which roles may call it. The policy sits here, next to the routes, and is tested (design 8.9).
package routes

import (
	"net/http"
	"strings"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
)

// The services a route can belong to.
const (
	Invoice     = "invoice"
	Dispute     = "dispute"
	Collections = "collections"
)

// Prefixes: the gateway serves /api/v1/<rest> and asks the owner for /v1/<rest>.
const (
	PublicPrefix   = "/api/v1"
	UpstreamPrefix = "/v1"
)

// Route is one proxied operation. Path is relative to the prefix and uses ServeMux wildcards.
// An empty Method means every method.
type Route struct {
	Method   string
	Path     string
	Upstream string
	Roles    []string
}

// Role sets. Admin is in every set. The collections service has no reminder write routes for
// the collections_agent role yet; when it gets some, add a set for them here.
var (
	readers        = []string{authx.RoleViewer, authx.RoleFinance, authx.RoleCollectionsAgent, authx.RoleAdmin}
	financeWriters = []string{authx.RoleFinance, authx.RoleAdmin}
	adminOnly      = []string{authx.RoleAdmin}
)

// Table returns the routes. The caller must not modify the role slices.
func Table() []Route {
	g, p := http.MethodGet, http.MethodPost
	return []Route{
		// invoice-service
		{g, "/customers", Invoice, readers},
		{p, "/customers", Invoice, financeWriters},
		{g, "/customers/{customer_id}", Invoice, readers},
		{g, "/invoices", Invoice, readers},
		{p, "/invoices", Invoice, financeWriters},
		{g, "/invoices/{invoice_id}", Invoice, readers},
		{p, "/invoices/{invoice_id}/payments", Invoice, financeWriters},
		{p, "/invoices/{invoice_id}/void", Invoice, financeWriters},
		// dispute-service
		{g, "/disputes", Dispute, readers},
		{g, "/disputes/{dispute_id}", Dispute, readers},
		{p, "/disputes/{dispute_id}/notes", Dispute, financeWriters},
		{p, "/disputes/{dispute_id}/review", Dispute, financeWriters},
		{p, "/disputes/{dispute_id}/resolve", Dispute, financeWriters},
		{p, "/invoices/{invoice_id}/disputes", Dispute, financeWriters},
		{g, "/invoices/{invoice_id}/dispute-status", Dispute, readers},
		// collections-service
		{g, "/reminder-plans", Collections, readers},
		{g, "/reminders", Collections, readers},
		{g, "/invoices/{invoice_id}/reminders", Collections, readers},
		{"", "/admin/{rest...}", Collections, adminOnly},
	}
}

// UpstreamPath turns a public path into the owner's path.
func UpstreamPath(public string) string {
	return UpstreamPrefix + strings.TrimPrefix(public, PublicPrefix)
}

// ReadRoles are the roles that may call read-only gateway endpoints such as /me and the invoice view.
func ReadRoles() []string { return append([]string(nil), readers...) }
