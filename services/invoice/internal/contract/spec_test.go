package contract

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

const specPath = "../../../../api/openapi/invoice.yaml"

func load(t *testing.T) *openapi3.T {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromFile(specPath)
	if err != nil {
		t.Fatalf("spec cannot be read: %v", err)
	}
	return doc
}

func TestSpecIsValid(t *testing.T) {
	doc := load(t)
	if err := doc.Validate(context.Background()); err != nil {
		t.Fatalf("spec is not valid: %v", err)
	}
	if !strings.HasPrefix(doc.OpenAPI, "3.1") {
		t.Fatalf("want OpenAPI 3.1, got %q", doc.OpenAPI)
	}
}

func TestSpecOperations(t *testing.T) {
	doc := load(t)
	var got []string
	for path, item := range doc.Paths.Map() {
		for method := range item.Operations() {
			got = append(got, method+" "+path)
		}
	}
	sort.Strings(got)
	want := []string{
		"GET /v1/customers",
		"GET /v1/customers/{customer_id}",
		"GET /v1/invoices",
		"GET /v1/invoices/{invoice_id}",
		"POST /v1/customers",
		"POST /v1/invoices",
		"POST /v1/invoices/{invoice_id}/payments",
		"POST /v1/invoices/{invoice_id}/void",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("operations differ\n got: %v\nwant: %v", got, want)
	}
}

func TestPostsTakeIdempotencyKey(t *testing.T) {
	doc := load(t)
	for path, item := range doc.Paths.Map() {
		op := item.Post
		if op == nil {
			continue
		}
		found := false
		for _, p := range op.Parameters {
			if p.Value != nil && p.Value.In == "header" && p.Value.Name == "Idempotency-Key" {
				found = true
			}
		}
		if !found {
			t.Errorf("POST %s has no Idempotency-Key header", path)
		}
	}
}

func TestListFilters(t *testing.T) {
	doc := load(t)
	op := doc.Paths.Value("/v1/invoices").Get
	have := map[string]bool{}
	for _, p := range op.Parameters {
		have[p.Value.Name] = true
	}
	for _, n := range []string{"customer_id", "status", "overdue", "number", "cursor", "limit"} {
		if !have[n] {
			t.Errorf("GET /v1/invoices lacks parameter %q", n)
		}
	}
}

func TestSchemasAndProblemResponses(t *testing.T) {
	doc := load(t)
	for _, n := range []string{"Money", "Customer", "Invoice", "InvoiceLine", "Payment", "InvoiceList", "CustomerList", "Problem", "CreateInvoiceRequest", "CreateCustomerRequest", "RecordPaymentRequest"} {
		if doc.Components.Schemas[n] == nil {
			t.Errorf("schema %s missing", n)
		}
	}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			for code, ref := range op.Responses.Map() {
				if code[0] != '4' && code[0] != '5' {
					continue
				}
				if ref.Value == nil || ref.Value.Content.Get("application/problem+json") == nil {
					t.Errorf("%s %s %s must use application/problem+json", method, path, code)
				}
			}
		}
	}
}
