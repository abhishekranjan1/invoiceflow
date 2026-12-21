package contract

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// specPath is relative to this package: services/dispute/internal/contract.
var specPath = filepath.Join("..", "..", "..", "..", "api", "openapi", "dispute.yaml")

func loadSpec(t *testing.T) *openapi3.T {
	t.Helper()
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(raw)
	if err != nil {
		t.Fatalf("load spec: %v", err)
	}
	if err := doc.Validate(context.Background()); err != nil {
		t.Fatalf("validate spec: %v", err)
	}
	return doc
}

func TestSpecIsOpenAPI31(t *testing.T) {
	doc := loadSpec(t)
	if !strings.HasPrefix(doc.OpenAPI, "3.1") {
		t.Fatalf("openapi version = %q, want 3.1.x", doc.OpenAPI)
	}
}

func TestSpecOperations(t *testing.T) {
	doc := loadSpec(t)
	var got []string
	for path, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			got = append(got, method+" "+path)
		}
	}
	sort.Strings(got)
	want := []string{
		"GET /v1/disputes/{dispute_id}",
		"GET /v1/invoices/{invoice_id}/dispute-status",
		"POST /v1/disputes/{dispute_id}/notes",
		"POST /v1/disputes/{dispute_id}/resolve",
		"POST /v1/disputes/{dispute_id}/review",
		"POST /v1/invoices/{invoice_id}/disputes",
	}
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("operations =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestPostsTakeIdempotencyKeyAndErrorsAreProblems(t *testing.T) {
	doc := loadSpec(t)
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			if method == "POST" {
				found := false
				for _, p := range append(openapi3.Parameters{}, op.Parameters...) {
					if p.Value != nil && p.Value.In == "header" && p.Value.Name == "Idempotency-Key" {
						found = true
					}
				}
				for _, p := range item.Parameters {
					if p.Value != nil && p.Value.Name == "Idempotency-Key" {
						found = true
					}
				}
				if !found {
					t.Errorf("POST %s lacks the Idempotency-Key header", path)
				}
			}
			for code, ref := range op.Responses.Map() {
				if code[0] != '4' && code[0] != '5' {
					continue
				}
				if ref.Value == nil || ref.Value.Content.Get("application/problem+json") == nil {
					t.Errorf("%s %s response %s is not application/problem+json", method, path, code)
				}
			}
		}
	}
}

func TestStatusStatesAndOutcomes(t *testing.T) {
	doc := loadSpec(t)
	enum := func(name, prop string) []string {
		ref := doc.Components.Schemas[name]
		if ref == nil {
			t.Fatalf("schema %s missing", name)
		}
		p := ref.Value.Properties[prop]
		if p == nil {
			t.Fatalf("schema %s has no property %s", name, prop)
		}
		var out []string
		for _, v := range p.Value.Enum {
			out = append(out, v.(string))
		}
		return out
	}
	if g := strings.Join(enum("DisputeStatus", "state"), ","); g != "none,open,under_review,resolved" {
		t.Errorf("status states = %s", g)
	}
	if g := strings.Join(enum("ResolveRequest", "outcome"), ","); g != "upheld,rejected,settled" {
		t.Errorf("outcomes = %s", g)
	}
	st := doc.Components.Schemas["DisputeStatus"].Value
	if _, ok := st.Properties["dispute_id"]; !ok {
		t.Error("DisputeStatus lacks dispute_id")
	}
	for _, r := range st.Required {
		if r == "dispute_id" {
			t.Error("dispute_id must be optional")
		}
	}
	for _, name := range []string{"Money", "Problem", "Dispute", "DisputeNote"} {
		if doc.Components.Schemas[name] == nil {
			t.Errorf("schema %s missing", name)
		}
	}
}
