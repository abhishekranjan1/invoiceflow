package demo

import "testing"

const (
	json    = "application/json"
	problem = "application/problem+json"
)

func e1Rules(list string, refusalStatus int, refusalType, refusalBody, trace string) []string {
	return []string{
		rule("GET", "/v1/customers?query=Atlas", "*", 200, json, "", `{"items":[{"id":"cus-1","name":"Atlas Supply","created_at":"2026-01-01T00:00:00Z"}]}`),
		rule("GET", "/v1/invoices?customer_id=cus-1&overdue=true", "*", 200, json, "", list),
		rule("POST", "/v1/invoices", "*", refusalStatus, refusalType, trace, refusalBody),
	}
}

const (
	bothInvoices = `{"items":[{"id":"i1","customer_id":"cus-1","number":"INV-1041"},{"id":"i2","customer_id":"cus-1","number":"INV-1042"}]}`
	refusal      = `{"type":"about:blank","title":"Bad Request","status":400,"request_id":"req-9"}`
)

func TestE1Passes(t *testing.T) {
	r := run(t, "demo-check-e1.sh", env{rules: e1Rules(bothInvoices, 400, problem+"; charset=utf-8", refusal, "X-Trace-Id: abc123")})
	mustPass(t, r, "trace id: abc123")
	mustPass(t, r, "PASS: demo-check-e1")
}

func TestE1FailsWithoutINV1042(t *testing.T) {
	list := `{"items":[{"id":"i1","customer_id":"cus-1","number":"INV-1041"}]}`
	r := run(t, "demo-check-e1.sh", env{rules: e1Rules(list, 400, problem, refusal, "X-Trace-Id: abc123")})
	mustFail(t, r, "INV-1042")
}

func TestE1FailsWhenRefusalIsNotAProblemDocument(t *testing.T) {
	r := run(t, "demo-check-e1.sh", env{rules: e1Rules(bothInvoices, 400, json, refusal, "X-Trace-Id: abc123")})
	mustFail(t, r, "problem+json")
}

func TestE1FailsWithoutRequestID(t *testing.T) {
	r := run(t, "demo-check-e1.sh", env{rules: e1Rules(bothInvoices, 422, problem, `{"title":"x"}`, "X-Trace-Id: abc123")})
	mustFail(t, r, "request_id")
}

func TestE1FailsOnWrongStatus(t *testing.T) {
	r := run(t, "demo-check-e1.sh", env{rules: e1Rules(bothInvoices, 201, problem, refusal, "X-Trace-Id: abc123")})
	mustFail(t, r, "201")
}
