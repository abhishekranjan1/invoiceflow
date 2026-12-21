package demo

import (
	"strings"
	"testing"
)

const (
	invoiceLookup = `{"items":[{"id":"inv-2","customer_id":"c","number":"INV-1042","balance":{"amount":5000,"currency":"EUR"}}]}`
	streamBoth    = "[1] Subject: dispute.opened Received: now\n{\"type\":\"dispute.opened\"}\n[2] Subject: dispute.resolved Received: now\n{\"type\":\"dispute.resolved\"}\n"
)

func status(state, id string) string {
	if id == "" {
		return `{"invoice_id":"inv-2","state":"` + state + `"}`
	}
	return `{"invoice_id":"inv-2","state":"` + state + `","dispute_id":"` + id + `"}`
}

func e2Rules(before, after string) []string {
	return []string{
		rule("GET", "/v1/invoices?number=INV-1042", "*", 200, json, "", invoiceLookup),
		rule("GET", "/v1/invoices/inv-2/dispute-status", "1", 200, json, "", before),
		rule("GET", "/v1/invoices/inv-2/dispute-status", "*", 200, json, "", after),
		rule("POST", "/v1/invoices/inv-2/disputes", "*", 201, json, "", `{"id":"dsp-new","state":"open"}`),
		rule("POST", "/v1/disputes/dsp-7/resolve", "*", 200, json, "", `{"id":"dsp-7","state":"resolved"}`),
		rule("POST", "/v1/disputes/dsp-new/resolve", "*", 200, json, "", `{"id":"dsp-new","state":"resolved"}`),
	}
}

func TestE2ResolvesExistingOpenDispute(t *testing.T) {
	r := run(t, "demo-check-e2.sh", env{rules: e2Rules(status("open", "dsp-7"), status("resolved", "dsp-7")), dockerOut: streamBoth})
	mustPass(t, r, "PASS: demo-check-e2")
	if strings.Contains(r.log, "/disputes ") {
		t.Fatalf("an open dispute must not be opened again:\n%s", r.log)
	}
	if !strings.Contains(r.log, `POST http://127.0.0.1:8082/v1/disputes/dsp-7/resolve {"outcome":"rejected"}`) {
		t.Fatalf("resolve was not sent as rejected:\n%s", r.log)
	}
	if !strings.Contains(r.log, "docker run --rm --network invoiceflow_default natsio/nats-box nats -s nats://nats:4222 stream get DISPUTE") {
		t.Fatalf("stream was not read through nats-box:\n%s", r.log)
	}
}

func TestE2OpensWhenStateIsNone(t *testing.T) {
	r := run(t, "demo-check-e2.sh", env{rules: e2Rules(status("none", ""), status("resolved", "dsp-new")), dockerOut: streamBoth})
	mustPass(t, r, "opened dispute dsp-new")
	if !strings.Contains(r.log, `/v1/invoices/inv-2/disputes {"reason":"demo check","amount":{"amount":5000,"currency":"EUR"}}`) {
		t.Fatalf("dispute was not opened with the invoice balance:\n%s", r.log)
	}
}

func TestE2FailsWithoutResolvedEvent(t *testing.T) {
	out := "[1] Subject: dispute.opened Received: now\n"
	r := run(t, "demo-check-e2.sh", env{rules: e2Rules(status("open", "dsp-7"), status("resolved", "dsp-7")), dockerOut: out})
	mustFail(t, r, "dispute.resolved")
}

func TestE2FailsWithoutOpenedEvent(t *testing.T) {
	out := "[1] Subject: dispute.resolved Received: now\n"
	r := run(t, "demo-check-e2.sh", env{rules: e2Rules(status("open", "dsp-7"), status("resolved", "dsp-7")), dockerOut: out})
	mustFail(t, r, "dispute.opened")
}

func TestE2FailsWhenStatusIsNotResolved(t *testing.T) {
	r := run(t, "demo-check-e2.sh", env{rules: e2Rules(status("open", "dsp-7"), status("under_review", "dsp-7")), dockerOut: streamBoth})
	mustFail(t, r, "want resolved")
}
