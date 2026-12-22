package contract

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

const specPath = "../../../../api/openapi/collections.yaml"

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
		"GET /v1/invoices/{invoice_id}/reminders",
		"GET /v1/reminder-plans",
		"GET /v1/reminders",
		"POST /v1/admin/reminder-runs",
		"PUT /v1/admin/clock",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("operations differ\n got: %v\nwant: %v", got, want)
	}
}

func schemaProps(t *testing.T, doc *openapi3.T, name string) map[string]bool {
	t.Helper()
	ref := doc.Components.Schemas[name]
	if ref == nil || ref.Value == nil {
		t.Fatalf("schema %s missing", name)
	}
	out := map[string]bool{}
	for p := range ref.Value.Properties {
		out[p] = true
	}
	return out
}

func TestRunResultCounts(t *testing.T) {
	props := schemaProps(t, load(t), "RunResult")
	for _, p := range []string{"planned", "allowed", "suppressed", "deferred"} {
		if !props[p] {
			t.Errorf("RunResult lacks %s", p)
		}
	}
}

func TestReminderFields(t *testing.T) {
	props := schemaProps(t, load(t), "Reminder")
	for _, p := range []string{"step", "due_at", "state", "suppression_reason"} {
		if !props[p] {
			t.Errorf("Reminder lacks %s", p)
		}
	}
}

func TestPlanListHasStatusFilter(t *testing.T) {
	doc := load(t)
	op := doc.Paths.Find("/v1/reminder-plans").Get
	found := false
	for _, p := range op.Parameters {
		if p.Value != nil && p.Value.In == "query" && p.Value.Name == "status" {
			found = true
		}
	}
	if !found {
		t.Error("GET /v1/reminder-plans has no status query parameter")
	}
}

func TestClockBodyAndNotFound(t *testing.T) {
	doc := load(t)
	op := doc.Paths.Find("/v1/admin/clock").Put
	if op.RequestBody == nil {
		t.Fatal("PUT /v1/admin/clock has no request body")
	}
	if op.Responses.Status(404) == nil {
		t.Error("PUT /v1/admin/clock must document 404 (not in settable-clock mode)")
	}
	if !schemaProps(t, doc, "SetClockRequest")["now"] {
		t.Error("SetClockRequest lacks now")
	}
}

func TestAdminPathsDocument403(t *testing.T) {
	doc := load(t)
	for _, path := range []string{"/v1/admin/reminder-runs", "/v1/admin/clock"} {
		item := doc.Paths.Find(path)
		for method, op := range item.Operations() {
			if op.Responses.Status(403) == nil {
				t.Errorf("%s %s does not document 403", method, path)
			}
		}
	}
}

func TestErrorsAreProblemDocuments(t *testing.T) {
	doc := load(t)
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			for code, ref := range op.Responses.Map() {
				if code[0] != '4' && code[0] != '5' {
					continue
				}
				if ref.Value == nil || ref.Value.Content.Get("application/problem+json") == nil {
					t.Errorf("%s %s %s is not application/problem+json", method, path, code)
				}
			}
		}
	}
}

func TestReminderListContract(t *testing.T) {
	doc := load(t)
	op := doc.Paths.Find("/v1/reminders").Get
	if op == nil || op.OperationID != "listReminders" {
		t.Fatalf("GET /v1/reminders = %+v", op)
	}
	params := map[string]bool{}
	for _, p := range op.Parameters {
		if p.Value != nil && p.Value.In == "query" && !p.Value.Required {
			params[p.Value.Name] = true
		}
	}
	for _, n := range []string{"state", "cursor", "limit"} {
		if !params[n] {
			t.Errorf("optional query parameter %s missing", n)
		}
	}
	page := doc.Components.Schemas["ReminderPage"]
	if page == nil || page.Value.Properties["items"] == nil || page.Value.Properties["next_cursor"] == nil {
		t.Fatal("ReminderPage needs items and next_cursor")
	}
	if len(page.Value.Required) != 1 || page.Value.Required[0] != "items" {
		t.Errorf("ReminderPage required = %v, want [items]", page.Value.Required)
	}
	item := doc.Components.Schemas["ReminderItem"].Value
	hasInvoiceID, refsReminder := false, false
	for _, part := range item.AllOf {
		if part.Ref == "#/components/schemas/Reminder" {
			refsReminder = true
		}
		if part.Value != nil && part.Value.Properties["invoice_id"] != nil {
			hasInvoiceID = true
			if len(part.Value.Required) != 1 || part.Value.Required[0] != "invoice_id" {
				t.Errorf("invoice_id must be required, got %v", part.Value.Required)
			}
		}
	}
	if !refsReminder || !hasInvoiceID {
		t.Errorf("ReminderItem must be Reminder plus invoice_id (reminder=%v invoice_id=%v)", refsReminder, hasInvoiceID)
	}
}
