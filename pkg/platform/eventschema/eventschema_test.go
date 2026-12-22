package eventschema

import (
	"strings"
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
)

const validOpened = `{"dispute_id":"dsp_1","invoice_id":"inv_1","reason":"wrong amount","amount":{"amount":1250,"currency":"USD"},"opened_by":"usr_1"}`

func wantInvalid(t *testing.T, err error, code, fieldPart string) {
	t.Helper()
	ae, ok := errx.As(err)
	if !ok || ae.Kind != errx.KindInvalid || ae.Code != code {
		t.Fatalf("want Invalid %q, got %v", code, err)
	}
	if fieldPart == "" {
		return
	}
	var seen []string
	for _, d := range ae.Details {
		seen = append(seen, d.Field)
		if strings.Contains(d.Field, fieldPart) {
			return
		}
	}
	t.Fatalf("no field error mentions %q; fields %v", fieldPart, seen)
}

func TestOpened(t *testing.T) {
	if err := Validate("dispute.opened.v1", []byte(validOpened)); err != nil {
		t.Fatalf("valid payload rejected: %v", err)
	}
	if err := Validate("dispute.opened", []byte(validOpened)); err != nil {
		t.Fatalf("unversioned type should mean v1: %v", err)
	}
	cases := map[string]struct{ body, field string }{
		"missing reason": {`{"dispute_id":"d","invoice_id":"i","amount":{"amount":1,"currency":"USD"},"opened_by":"u"}`, "reason"},
		"extra field":    {`{"dispute_id":"d","invoice_id":"i","reason":"r","amount":{"amount":1,"currency":"USD"},"opened_by":"u","x":1}`, "x"},
		"bad currency":   {`{"dispute_id":"d","invoice_id":"i","reason":"r","amount":{"amount":1,"currency":"usd"},"opened_by":"u"}`, "amount.currency"},
		"float amount":   {`{"dispute_id":"d","invoice_id":"i","reason":"r","amount":{"amount":1.5,"currency":"USD"},"opened_by":"u"}`, "amount.amount"},
		"not json":       {`{`, ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			wantInvalid(t, Validate("dispute.opened.v1", []byte(c.body)), CodeInvalidPayload, c.field)
		})
	}
}

func TestResolved(t *testing.T) {
	ok := []string{
		`{"dispute_id":"d","invoice_id":"i","outcome":"upheld"}`,
		`{"dispute_id":"d","invoice_id":"i","outcome":"rejected"}`,
		`{"dispute_id":"d","invoice_id":"i","outcome":"settled","credit":{"amount":500,"currency":"EUR"}}`,
		`{"dispute_id":"d","invoice_id":"i","outcome":"upheld","amount":{"amount":500,"currency":"EUR"}}`,
	}
	for _, b := range ok {
		if err := Validate("dispute.resolved.v1", []byte(b)); err != nil {
			t.Errorf("%s: %v", b, err)
		}
	}
	wantInvalid(t, Validate("dispute.resolved.v1", []byte(`{"dispute_id":"d","invoice_id":"i","outcome":"settled"}`)), CodeInvalidPayload, "credit")
	wantInvalid(t, Validate("dispute.resolved.v1", []byte(`{"dispute_id":"d","invoice_id":"i","outcome":"maybe"}`)), CodeInvalidPayload, "outcome")
	wantInvalid(t, Validate("dispute.resolved.v1", []byte(`{"dispute_id":"d","invoice_id":"i"}`)), CodeInvalidPayload, "outcome")
}

func TestUnknownType(t *testing.T) {
	wantInvalid(t, Validate("dispute.vanished.v1", []byte(`{}`)), CodeUnknownType, "")
	wantInvalid(t, Validate("envelope.schema", []byte(`{}`)), CodeUnknownType, "")
}

func TestEnvelope(t *testing.T) {
	good := `{"id":"01J","source":"dispute-service","specversion":"1.0","type":"dispute.opened.v1","time":"2026-12-20T10:00:00Z","data":{}}`
	if err := ValidateEnvelope([]byte(good)); err != nil {
		t.Fatalf("good envelope: %v", err)
	}
	bad := map[string]string{
		"specversion": strings.Replace(good, `"1.0"`, `"0.3"`, 1),
		"time":        strings.Replace(good, `2026-12-20T10:00:00Z`, `yesterday`, 1),
		"type":        strings.Replace(good, `"type":"dispute.opened.v1",`, ``, 1),
	}
	for field, b := range bad {
		wantInvalid(t, ValidateEnvelope([]byte(b)), CodeInvalidPayload, field)
	}
}
