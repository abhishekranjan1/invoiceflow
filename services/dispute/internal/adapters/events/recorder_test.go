package events

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
)

var at = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func opened() domain.DisputeOpened {
	return domain.DisputeOpened{
		DisputeID: "dsp_1", InvoiceID: "inv_1", Reason: "wrong amount",
		Amount: domain.Money{Amount: 5000, Currency: "EUR"}, OpenedBy: "usr_1", OccurredAt: at,
	}
}

func pending(t *testing.T, s *outbox.Memory) []outbox.Row {
	t.Helper()
	rows, err := s.LockPending(context.Background(), 10)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestRecordsOpenedEvent(t *testing.T) {
	store := outbox.NewMemory()
	rec := NewRecorder(store, clock.NewFake(at))
	if err := rec.Record(context.Background(), opened()); err != nil {
		t.Fatal(err)
	}
	rows := pending(t, store)
	if len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
	env := rows[0].Envelope
	if rows[0].Subject != "dispute.opened" || env.Subject != "dispute.opened" || env.Type != "dispute.opened" ||
		env.Source != "invoiceflow/dispute" {
		t.Fatalf("row %q envelope %+v", rows[0].Subject, env)
	}
	var got map[string]any
	if err := json.Unmarshal(env.Data, &got); err != nil {
		t.Fatal(err)
	}
	amt, _ := got["amount"].(map[string]any)
	if got["dispute_id"] != "dsp_1" || got["invoice_id"] != "inv_1" || got["reason"] != "wrong amount" ||
		got["opened_by"] != "usr_1" || amt["amount"] != float64(5000) || amt["currency"] != "EUR" {
		t.Fatalf("payload %s", env.Data)
	}
}

func TestRecordsResolvedEvent(t *testing.T) {
	store := outbox.NewMemory()
	rec := NewRecorder(store, nil)
	credit := domain.Money{Amount: 2000, Currency: "EUR"}
	err := rec.Record(context.Background(), domain.DisputeResolved{
		DisputeID: "dsp_1", InvoiceID: "inv_1", Outcome: domain.OutcomeSettled, Credit: &credit,
		Amount: domain.Money{Amount: 5000, Currency: "EUR"}, OccurredAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	rows := pending(t, store)
	if len(rows) != 1 || rows[0].Subject != "dispute.resolved" || rows[0].Envelope.Type != "dispute.resolved" {
		t.Fatalf("rows %+v", rows)
	}
	var got map[string]any
	_ = json.Unmarshal(rows[0].Envelope.Data, &got)
	c, _ := got["credit"].(map[string]any)
	if got["outcome"] != "settled" || c["amount"] != float64(2000) || c["currency"] != "EUR" {
		t.Fatalf("payload %s", rows[0].Envelope.Data)
	}
	// The disputed amount rides along so the invoice service can credit it all on upheld.
	a, _ := got["amount"].(map[string]any)
	if a["amount"] != float64(5000) || a["currency"] != "EUR" {
		t.Fatalf("disputed amount missing: %s", rows[0].Envelope.Data)
	}
}

func TestUpheldCarriesTheDisputedAmountAndNoCredit(t *testing.T) {
	store := outbox.NewMemory()
	err := NewRecorder(store, nil).Record(context.Background(), domain.DisputeResolved{
		DisputeID: "dsp_1", InvoiceID: "inv_1", Outcome: domain.OutcomeUpheld,
		Amount: domain.Money{Amount: 7550, Currency: "USD"}, OccurredAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(pending(t, store)[0].Envelope.Data, &got)
	a, _ := got["amount"].(map[string]any)
	if _, has := got["credit"]; has || a["amount"] != float64(7550) {
		t.Fatalf("payload %v", got)
	}
}

func TestResolvedWithoutCreditOmitsIt(t *testing.T) {
	store := outbox.NewMemory()
	err := NewRecorder(store, nil).Record(context.Background(), domain.DisputeResolved{
		DisputeID: "dsp_1", InvoiceID: "inv_1", Outcome: domain.OutcomeRejected, OccurredAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	_ = json.Unmarshal(pending(t, store)[0].Envelope.Data, &got)
	if _, has := got["credit"]; has {
		t.Fatalf("credit present: %v", got)
	}
}

func TestInvalidPayloadIsRejectedAndNothingIsStored(t *testing.T) {
	store := outbox.NewMemory()
	rec := NewRecorder(store, nil)
	bad := opened()
	bad.Reason = "" // the schema requires a reason
	err := rec.Record(context.Background(), bad)
	if e, ok := errx.As(err); !ok || e.Code != "event.invalid_payload" {
		t.Fatalf("got %v", err)
	}
	// A settled outcome without credit breaks the resolved schema.
	err = rec.Record(context.Background(), domain.DisputeResolved{DisputeID: "d", InvoiceID: "i", Outcome: domain.OutcomeSettled})
	if err == nil {
		t.Fatal("settled without credit accepted")
	}
	if n := len(pending(t, store)); n != 0 {
		t.Fatalf("stored %d rows", n)
	}
}

type unknownEvent struct{}

func (unknownEvent) EventType() string { return "dispute.other" }

func TestUnknownEventTypeFails(t *testing.T) {
	if err := NewRecorder(outbox.NewMemory(), nil).Record(context.Background(), unknownEvent{}); err == nil {
		t.Fatal("unknown event accepted")
	}
}
