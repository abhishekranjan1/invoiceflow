package routes

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
)

func find(t *testing.T, method, path string) Route {
	t.Helper()
	for _, r := range Table() {
		if r.Method == method && r.Path == path {
			return r
		}
	}
	t.Fatalf("no route %s %s", method, path)
	return Route{}
}

func TestEveryRouteIsDeclaredOnceWithOwnerAndRoles(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Table() {
		key := r.Method + " " + r.Path
		if seen[key] {
			t.Errorf("duplicate route %s", key)
		}
		seen[key] = true
		if !strings.HasPrefix(r.Path, "/") || r.Upstream == "" || len(r.Roles) == 0 {
			t.Errorf("route %s is incomplete: %+v", key, r)
		}
		if !slices.Contains(r.Roles, authx.RoleAdmin) {
			t.Errorf("route %s must allow admin", key)
		}
	}
}

func TestOwners(t *testing.T) {
	cases := []struct{ method, path, owner string }{
		{"GET", "/customers", Invoice},
		{"POST", "/invoices/{invoice_id}/payments", Invoice},
		{"POST", "/invoices/{invoice_id}/void", Invoice},
		{"GET", "/disputes", Dispute},
		{"POST", "/invoices/{invoice_id}/disputes", Dispute},
		{"GET", "/invoices/{invoice_id}/dispute-status", Dispute},
		{"GET", "/reminders", Collections},
		{"GET", "/reminder-plans", Collections},
		{"GET", "/invoices/{invoice_id}/reminders", Collections},
	}
	for _, c := range cases {
		if got := find(t, c.method, c.path).Upstream; got != c.owner {
			t.Errorf("%s %s owner = %s, want %s", c.method, c.path, got, c.owner)
		}
	}
}

func allowed(r Route, role string) bool { return slices.Contains(r.Roles, role) }

func TestRolePolicy(t *testing.T) {
	for _, r := range Table() {
		isRead := r.Method == http.MethodGet
		isAdmin := strings.HasPrefix(r.Path, "/admin/")
		switch {
		case isAdmin:
			if !allowed(r, authx.RoleAdmin) || allowed(r, authx.RoleFinance) || allowed(r, authx.RoleViewer) || allowed(r, authx.RoleCollectionsAgent) {
				t.Errorf("%s %s must be admin only: %v", r.Method, r.Path, r.Roles)
			}
		case isRead:
			for _, role := range []string{authx.RoleViewer, authx.RoleFinance, authx.RoleCollectionsAgent, authx.RoleAdmin} {
				if !allowed(r, role) {
					t.Errorf("%s %s must be readable by %s", r.Method, r.Path, role)
				}
			}
		default:
			if allowed(r, authx.RoleViewer) {
				t.Errorf("viewer must not write: %s %s", r.Method, r.Path)
			}
		}
	}
	if !allowed(find(t, "POST", "/invoices"), authx.RoleFinance) || allowed(find(t, "POST", "/invoices"), authx.RoleCollectionsAgent) {
		t.Error("only finance (and admin) write invoices")
	}
	if !allowed(find(t, "POST", "/invoices/{invoice_id}/disputes"), authx.RoleFinance) {
		t.Error("finance opens disputes")
	}
}

func TestUpstreamPath(t *testing.T) {
	if got := UpstreamPath("/api/v1/invoices/inv_1/void"); got != "/v1/invoices/inv_1/void" {
		t.Fatalf("got %q", got)
	}
}
