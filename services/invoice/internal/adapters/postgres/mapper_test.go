package postgres

import (
	"reflect"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
)

func sampleInvoice() *domain.Invoice {
	at := time.Date(2026, 12, 1, 10, 30, 0, 123000, time.UTC)
	return &domain.Invoice{
		ID: "inv_1", CustomerID: "cus_1", Number: "INV-1", Status: domain.StatusPartiallyPaid,
		IssueDate: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
		DueDate:   time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
		Currency:  "USD",
		Lines: []domain.Line{
			{Description: "Widgets", Quantity: 3, UnitPrice: domain.Money{Amount: 1250, Currency: "USD"}},
			{Description: "Support", Quantity: 1, UnitPrice: domain.Money{Amount: 99999, Currency: "USD"}},
		},
		Payments:  []domain.Payment{{ID: "pay_1", Amount: domain.Money{Amount: 500, Currency: "USD"}, PaidAt: at}},
		Credits:   []domain.Credit{{ID: "crd_1", DisputeID: "dsp_1", Amount: domain.Money{Amount: 750, Currency: "USD"}, Outcome: "settled", CreatedAt: at}},
		CreatedAt: at, Version: 4,
	}
}

func TestInvoiceRoundTrip(t *testing.T) {
	want := sampleInvoice()
	head, lines, pays, credits := invoiceToRows(want)
	got, err := invoiceFromRows(head, lines, pays, credits)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip differs\n got: %+v\nwant: %+v", got, want)
	}
}

func TestLineRowsKeepOrderAndPrice(t *testing.T) {
	_, lines, _, _ := invoiceToRows(sampleInvoice())
	if len(lines) != 2 || lines[0].Position != 1 || lines[1].Position != 2 {
		t.Fatalf("positions: %+v", lines)
	}
	if lines[0].AmountMinor != 1250 || lines[0].Quantity != 3 {
		t.Fatalf("line 1: %+v", lines[0])
	}
	if lines[0].ID == lines[1].ID || lines[0].ID == "" {
		t.Fatalf("line ids must be distinct and set: %q %q", lines[0].ID, lines[1].ID)
	}
}

func TestInvoiceFromRowsMoneyIsExact(t *testing.T) {
	head := invoiceRow{ID: "inv_1", CustomerID: "cus_1", Number: "N", Status: "open", Currency: "EUR", Version: 2}
	lines := []lineRow{{Position: 1, Description: "x", Quantity: 2, AmountMinor: 777}}
	pays := []paymentRow{{ID: "pay_1", AmountMinor: 321}}
	inv, err := invoiceFromRows(head, lines, pays, []creditRow{{ID: "crd_1", DisputeID: "d", AmountMinor: 55}})
	if err != nil {
		t.Fatal(err)
	}
	if inv.Credits[0].Amount != (domain.Money{Amount: 55, Currency: "EUR"}) {
		t.Fatalf("credit %+v", inv.Credits[0].Amount)
	}
	if inv.Lines[0].UnitPrice != (domain.Money{Amount: 777, Currency: "EUR"}) {
		t.Fatalf("unit price %+v", inv.Lines[0].UnitPrice)
	}
	if inv.Payments[0].Amount != (domain.Money{Amount: 321, Currency: "EUR"}) {
		t.Fatalf("payment %+v", inv.Payments[0].Amount)
	}
}

func TestInvoiceFromRowsRejectsBadStatus(t *testing.T) {
	_, err := invoiceFromRows(invoiceRow{Status: "bogus", Currency: "USD"}, nil, nil, nil)
	if err == nil {
		t.Fatal("want an error for an unknown status")
	}
}

func TestEmptyPaymentsAreNotNil(t *testing.T) {
	head := invoiceRow{Status: "draft", Currency: "USD"}
	inv, err := invoiceFromRows(head, []lineRow{{Position: 1, Description: "x", Quantity: 1, AmountMinor: 1}}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if inv.Payments == nil || inv.Credits == nil {
		t.Fatal("payments and credits must be empty slices, not nil")
	}
}

func TestCustomerRoundTrip(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, email := range []string{"a@b.co", ""} {
		want := &domain.Customer{ID: "cus_1", Name: "Atlas Supply", Email: email, CreatedAt: at, Version: 2}
		got := customerFromRow(customerToRow(want))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("email %q: got %+v want %+v", email, got, want)
		}
	}
}

func TestEmptyEmailStoresNull(t *testing.T) {
	if r := customerToRow(&domain.Customer{ID: "c"}); r.Email != nil {
		t.Fatalf("empty email must be NULL, got %q", *r.Email)
	}
}
