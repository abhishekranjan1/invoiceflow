package postgres

import (
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

var t0 = time.Date(2026, 12, 20, 10, 30, 15, 123456000, time.UTC)

func resolvedSettled() *domain.Dispute {
	rat := t0.Add(time.Hour)
	return &domain.Dispute{
		ID: "dsp_1", TenantID: "t1", InvoiceID: "inv_1", Reason: "wrong total",
		Amount: domain.Money{Amount: 5000, Currency: "USD"}, State: domain.StateResolved,
		Outcome: domain.OutcomeSettled, Credit: &domain.Money{Amount: 2000, Currency: "USD"},
		Notes:    []domain.Note{{ID: "nte_1", Author: "u1", Text: "hello", CreatedAt: t0}},
		OpenedBy: "u1", ResolvedBy: "u2", CreatedAt: t0, UpdatedAt: rat, ResolvedAt: &rat, Version: 3,
	}
}

func TestRoundTripResolvedSettled(t *testing.T) {
	d := resolvedSettled()
	row, err := toDisputeRow(d)
	if err != nil {
		t.Fatal(err)
	}
	if row.Outcome != "settled" || row.CreditMinor == nil || *row.CreditMinor != 2000 || row.AmountMinor != 5000 {
		t.Fatalf("row = %+v", row)
	}
	var notes []noteRow
	for _, n := range d.Notes {
		notes = append(notes, toNoteRow(d.TenantID, d.ID, n))
	}
	got := toDispute(row, notes)
	if !reflect.DeepEqual(got, d) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, d)
	}
}

func TestRoundTripOpenHasNoOutcomeOrCredit(t *testing.T) {
	d := &domain.Dispute{ID: "dsp_2", TenantID: "t1", InvoiceID: "inv_2", Reason: "r",
		Amount: domain.Money{Amount: 1, Currency: "EUR"}, State: domain.StateOpen, Notes: []domain.Note{},
		OpenedBy: "u1", CreatedAt: t0, UpdatedAt: t0, Version: 1}
	row, err := toDisputeRow(d)
	if err != nil {
		t.Fatal(err)
	}
	if row.Outcome != "" || row.CreditMinor != nil || row.ResolvedAt != nil || row.ResolvedBy != "" {
		t.Fatalf("row = %+v", row)
	}
	got := toDispute(row, nil)
	if got.Outcome != "" || got.Credit != nil || got.ResolvedAt != nil {
		t.Fatalf("got = %+v", got)
	}
	if got.Notes == nil || len(got.Notes) != 0 {
		t.Fatalf("notes must be an empty non-nil slice, got %#v", got.Notes)
	}
}

func TestToDisputeNormalisesTimesToUTC(t *testing.T) {
	row, _ := toDisputeRow(resolvedSettled())
	row.CreatedAt = row.CreatedAt.In(time.FixedZone("x", 7200))
	if got := toDispute(row, nil); got.CreatedAt.Location() != time.UTC {
		t.Fatalf("location = %v", got.CreatedAt.Location())
	}
}

func TestToDisputeRowRejectsCreditCurrencyMismatch(t *testing.T) {
	d := resolvedSettled()
	d.Credit.Currency = "EUR"
	if _, err := toDisputeRow(d); err == nil {
		t.Fatal("want error")
	}
}

func TestAuditDetailJSON(t *testing.T) {
	if s, err := detailJSON(nil); err != nil || s != "{}" {
		t.Fatalf("nil detail = %q, %v", s, err)
	}
	s, err := detailJSON(map[string]any{"a": 1})
	if err != nil || s != `{"a":1}` {
		t.Fatalf("detail = %q, %v", s, err)
	}
}

func TestMapWriteError(t *testing.T) {
	active := &pgconn.PgError{Code: "23505", ConstraintName: "one_active_dispute_per_invoice"}
	if err := mapWriteError(active); !errors.Is(err, ports.ErrActiveExists) {
		t.Fatalf("active = %v", err)
	}
	other := &pgconn.PgError{Code: "23505", ConstraintName: "disputes_pkey"}
	if err := mapWriteError(other); errors.Is(err, ports.ErrActiveExists) || err == nil {
		t.Fatalf("other unique = %v", err)
	}
	wrapped := errors.Join(errors.New("x"), active)
	if err := mapWriteError(wrapped); !errors.Is(err, ports.ErrActiveExists) {
		t.Fatalf("wrapped = %v", err)
	}
	if err := mapWriteError(nil); err != nil {
		t.Fatalf("nil = %v", err)
	}
}

// Every statement must be tenant scoped with $1 as the tenant.
func TestEveryStatementIsTenantScoped(t *testing.T) {
	for name, q := range map[string]string{
		"get": sqlGetDispute, "active": sqlActiveByInvoice, "latest": sqlLatestByInvoice,
		"notes": sqlListNotes, "update": sqlUpdateDispute, "exists": sqlDisputeExists,
	} {
		if !strings.Contains(q, "tenant_id = $1") {
			t.Errorf("%s is not scoped by tenant_id = $1", name)
		}
	}
	for name, q := range map[string]string{"insert": sqlInsertDispute, "note": sqlInsertNote, "audit": sqlInsertAudit} {
		if !strings.Contains(q, "tenant_id") || !strings.Contains(q, "$1") {
			t.Errorf("%s does not write tenant_id", name)
		}
	}
}

func TestToDisputeRowRefusesAVersionThatDoesNotFitTheColumn(t *testing.T) {
	for _, v := range []int{-1, math.MaxInt32 + 1} {
		d := resolvedSettled()
		d.Version = v
		if _, err := toDisputeRow(d); err == nil {
			t.Errorf("version %d was accepted", v)
		}
	}
}
