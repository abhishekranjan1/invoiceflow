package auth

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

const principalsYAML = `
tenant: acme
users:
  fiona@example.test: { roles: [finance] }
  alex@example.test: { roles: [admin, viewer] }
`

func writePrincipals(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "principals.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDirectoryMapsEmailToRoles(t *testing.T) {
	d, err := LoadDirectory(writePrincipals(t, principalsYAML), "fallback")
	if err != nil {
		t.Fatal(err)
	}
	p, err := d.Resolve(Claims{Subject: "s1", Email: "fiona@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	if p.UserID != "s1" || p.TenantID != "acme" || !p.HasRole("finance") || p.HasRole("admin") {
		t.Fatalf("principal = %+v", p)
	}
}

func TestDirectoryTokenClaimsWin(t *testing.T) {
	d, _ := LoadDirectory(writePrincipals(t, principalsYAML), "fallback")
	p, err := d.Resolve(Claims{Subject: "s1", Email: "fiona@example.test", Roles: []string{"viewer"}, TenantID: "globex"})
	if err != nil {
		t.Fatal(err)
	}
	if p.TenantID != "globex" || len(p.Roles) != 1 || p.Roles[0] != "viewer" {
		t.Fatalf("principal = %+v", p)
	}
}

func TestDirectoryUnknownUserIsForbidden(t *testing.T) {
	d, _ := LoadDirectory(writePrincipals(t, principalsYAML), "fallback")
	_, err := d.Resolve(Claims{Subject: "s9", Email: "stranger@example.test"})
	if ae, ok := errx.As(err); !ok || ae.Kind != errx.KindForbidden {
		t.Fatalf("err = %v, want Forbidden", err)
	}
}

func TestDirectoryDropsUnknownRolesAndUsesDefaultTenant(t *testing.T) {
	d, _ := LoadDirectory("", "fallback")
	p, err := d.Resolve(Claims{Subject: "s1", Roles: []string{"superuser", "viewer"}})
	if err != nil {
		t.Fatal(err)
	}
	if p.TenantID != "fallback" || len(p.Roles) != 1 || p.Roles[0] != "viewer" {
		t.Fatalf("principal = %+v", p)
	}
	if _, err := d.Resolve(Claims{Subject: "s1", Roles: []string{"superuser"}}); err == nil {
		t.Fatal("a user holding only unknown roles must be refused")
	}
}

func TestLoadDirectoryRejectsUnknownRoleAndBadFile(t *testing.T) {
	if _, err := LoadDirectory(writePrincipals(t, "users:\n  a@b.test: { roles: [wizard] }\n"), "t"); err == nil {
		t.Fatal("unknown role in file accepted")
	}
	if _, err := LoadDirectory(filepath.Join(t.TempDir(), "missing.yaml"), "t"); err == nil {
		t.Fatal("missing file accepted")
	}
}
