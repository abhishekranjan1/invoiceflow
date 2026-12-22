package auth

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

var knownRoles = []string{authx.RoleFinance, authx.RoleCollectionsAgent, authx.RoleViewer, authx.RoleAdmin}

// Directory maps a verified token to a Principal. Roles and tenant come from the token's
// `roles` and `tenant_id` claims when present; otherwise from the principals file, keyed by
// email (Dex static users carry no groups).
type Directory struct {
	tenant string
	users  map[string][]string
}

type principalsFile struct {
	Tenant string `yaml:"tenant"`
	Users  map[string]struct {
		Roles []string `yaml:"roles"`
	} `yaml:"users"`
}

// LoadDirectory reads the principals file; an empty path means "token claims only".
// defaultTenant is used when neither the token nor the file names one.
func LoadDirectory(path, defaultTenant string) (*Directory, error) {
	d := &Directory{tenant: defaultTenant, users: map[string][]string{}}
	if path == "" {
		return d, nil
	}
	raw, err := os.ReadFile(path) // #nosec G304 -- the path is operator configuration, never request input
	if err != nil {
		return nil, fmt.Errorf("principals file: %w", err)
	}
	var f principalsFile
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("principals file: %w", err)
	}
	if f.Tenant != "" {
		d.tenant = f.Tenant
	}
	for email, u := range f.Users {
		roles := cleanRoles(u.Roles)
		if len(roles) != len(u.Roles) {
			return nil, fmt.Errorf("principals file: %s has a role that is not one of %v", email, knownRoles)
		}
		d.users[strings.ToLower(email)] = roles
	}
	return d, nil
}

func cleanRoles(in []string) []string {
	var out []string
	for _, r := range in {
		r = strings.ToLower(strings.TrimSpace(r))
		if slices.Contains(knownRoles, r) && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// Resolve builds the principal. A caller with no usable role is forbidden: signing in proves
// who they are, not that they may use InvoiceFlow.
func (d *Directory) Resolve(c Claims) (authx.Principal, error) {
	roles := cleanRoles(c.Roles)
	if len(roles) == 0 {
		roles = d.users[c.Email]
	}
	if len(roles) == 0 {
		return authx.Principal{}, errx.NewForbidden("auth.no_access", "This account has no access to InvoiceFlow")
	}
	tenant := c.TenantID
	if tenant == "" {
		tenant = d.tenant
	}
	return authx.Principal{UserID: c.Subject, TenantID: tenant, Roles: roles}, nil
}
