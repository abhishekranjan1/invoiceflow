package domain

import (
	"errors"
	"math"
	"testing"
	"time"
)

func d(y int, m time.Month, day int) time.Time { return time.Date(y, m, day, 0, 0, 0, 0, time.UTC) }

func usd(n int64) Money { return Money{Amount: n, Currency: "USD"} }

func newInvoice(t *testing.T) *Invoice {
	t.Helper()
	inv, err := NewInvoice(NewInvoiceParams{
		ID: "inv_1", CustomerID: "cus_1", Number: "INV-1", IssueDate: d(2026, 1, 1), DueDate: d(2026, 1, 31),
		Currency: "USD",
		Lines: []Line{
			{Description: "work", Quantity: 2, UnitPrice: usd(50000)},
			{Description: "parts", Quantity: 1, UnitPrice: usd(25000)},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func openInvoice(t *testing.T) *Invoice {
	t.Helper()
	inv := newInvoice(t)
	if err := inv.Issue(); err != nil {
		t.Fatal(err)
	}
	return inv
}

func TestMoneyAddSub(t *testing.T) {
	cases := []struct {
		name    string
		op      func() (Money, error)
		want    Money
		wantErr error
	}{
		{"add", func() (Money, error) { return usd(100).Add(usd(250)) }, usd(350), nil},
		{"sub", func() (Money, error) { return usd(250).Sub(usd(100)) }, usd(150), nil},
		{"sub to zero", func() (Money, error) { return usd(100).Sub(usd(100)) }, usd(0), nil},
		{"add mixed", func() (Money, error) { return usd(1).Add(Money{1, "EUR"}) }, Money{}, ErrCurrencyMismatch},
		{"sub mixed", func() (Money, error) { return usd(1).Sub(Money{1, "EUR"}) }, Money{}, ErrCurrencyMismatch},
		{"sub negative", func() (Money, error) { return usd(1).Sub(usd(2)) }, Money{}, ErrNegativeResult},
		{"add overflow", func() (Money, error) { return usd(math.MaxInt64).Add(usd(1)) }, Money{}, ErrOverflow},
		{"negative operand", func() (Money, error) { return usd(-1).Add(usd(2)) }, Money{}, ErrInvalidAmount},
		{"bad currency", func() (Money, error) { return Money{1, "usd"}.Add(Money{1, "usd"}) }, Money{}, ErrInvalidCurrency},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := c.op()
			if !errors.Is(err, c.wantErr) {
				t.Fatalf("err = %v, want %v", err, c.wantErr)
			}
			if err == nil && got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestNewInvoiceTotals(t *testing.T) {
	inv := newInvoice(t)
	if inv.Status != StatusDraft {
		t.Fatalf("status %s", inv.Status)
	}
	if got := inv.Total(); got != usd(125000) {
		t.Fatalf("total %v", got)
	}
	if got := inv.Balance(); got != usd(125000) {
		t.Fatalf("balance %v", got)
	}
}

func TestNewInvoiceRejects(t *testing.T) {
	good := NewInvoiceParams{ID: "inv_1", CustomerID: "cus_1", Number: "INV-1", IssueDate: d(2026, 1, 1), DueDate: d(2026, 1, 31),
		Currency: "USD", Lines: []Line{{Description: "x", Quantity: 1, UnitPrice: usd(100)}}}
	cases := []struct {
		name string
		mut  func(p *NewInvoiceParams)
		want error
	}{
		{"no lines", func(p *NewInvoiceParams) { p.Lines = nil }, ErrNoLines},
		{"zero quantity", func(p *NewInvoiceParams) { p.Lines = []Line{{Description: "x", Quantity: 0, UnitPrice: usd(1)}} }, ErrInvalidLine},
		{"blank description", func(p *NewInvoiceParams) { p.Lines = []Line{{Description: " ", Quantity: 1, UnitPrice: usd(1)}} }, ErrInvalidLine},
		{"line currency", func(p *NewInvoiceParams) {
			p.Lines = []Line{{Description: "x", Quantity: 1, UnitPrice: Money{1, "EUR"}}}
		}, ErrCurrencyMismatch},
		{"zero total", func(p *NewInvoiceParams) { p.Lines = []Line{{Description: "x", Quantity: 1, UnitPrice: usd(0)}} }, ErrInvalidAmount},
		{"due before issue", func(p *NewInvoiceParams) { p.DueDate = d(2025, 12, 31) }, ErrInvalidDates},
		{"bad currency", func(p *NewInvoiceParams) { p.Currency = "dollars" }, ErrInvalidCurrency},
		{"overflow", func(p *NewInvoiceParams) {
			p.Lines = []Line{{Description: "x", Quantity: math.MaxInt32, UnitPrice: usd(math.MaxInt64)}}
		}, ErrOverflow},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := good
			c.mut(&p)
			if _, err := NewInvoice(p); !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
		})
	}
}

func TestStatusFlow(t *testing.T) {
	inv := openInvoice(t)
	if inv.Status != StatusOpen {
		t.Fatal(inv.Status)
	}
	if _, err := inv.RecordPayment(usd(25000), d(2026, 1, 5)); err != nil {
		t.Fatal(err)
	}
	if inv.Status != StatusPartiallyPaid || inv.Balance() != usd(100000) {
		t.Fatalf("%s %v", inv.Status, inv.Balance())
	}
	if _, err := inv.RecordPayment(usd(100000), d(2026, 1, 6)); err != nil {
		t.Fatal(err)
	}
	if inv.Status != StatusPaid || inv.Balance() != usd(0) {
		t.Fatalf("%s %v", inv.Status, inv.Balance())
	}
}

func TestPaymentRules(t *testing.T) {
	t.Run("overpayment", func(t *testing.T) {
		inv := openInvoice(t)
		if _, err := inv.RecordPayment(usd(125001), d(2026, 1, 5)); !errors.Is(err, ErrOverpayment) {
			t.Fatal(err)
		}
		if len(inv.Payments) != 0 || inv.Status != StatusOpen {
			t.Fatal("a refused payment must change nothing")
		}
	})
	t.Run("zero", func(t *testing.T) {
		if _, err := openInvoice(t).RecordPayment(usd(0), d(2026, 1, 5)); !errors.Is(err, ErrInvalidAmount) {
			t.Fatal(err)
		}
	})
	t.Run("wrong currency", func(t *testing.T) {
		if _, err := openInvoice(t).RecordPayment(Money{5, "EUR"}, d(2026, 1, 5)); !errors.Is(err, ErrCurrencyMismatch) {
			t.Fatal(err)
		}
	})
	t.Run("draft", func(t *testing.T) {
		if _, err := newInvoice(t).RecordPayment(usd(1), d(2026, 1, 5)); !errors.Is(err, ErrInvalidTransition) {
			t.Fatal(err)
		}
	})
	t.Run("void", func(t *testing.T) {
		inv := openInvoice(t)
		_ = inv.Void()
		if _, err := inv.RecordPayment(usd(1), d(2026, 1, 5)); !errors.Is(err, ErrInvalidTransition) {
			t.Fatal(err)
		}
	})
	t.Run("paid", func(t *testing.T) {
		inv := openInvoice(t)
		_, _ = inv.RecordPayment(usd(125000), d(2026, 1, 5))
		if _, err := inv.RecordPayment(usd(1), d(2026, 1, 6)); !errors.Is(err, ErrInvalidTransition) {
			t.Fatal(err)
		}
	})
	t.Run("id kept", func(t *testing.T) {
		inv := openInvoice(t)
		p, err := inv.RecordPaymentWithID("pay_1", usd(10), d(2026, 1, 5))
		if err != nil || p.ID != "pay_1" || inv.Payments[0].ID != "pay_1" {
			t.Fatalf("%v %+v", err, p)
		}
	})
}

func TestVoidRules(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T) *Invoice
		want  error
	}{
		{"draft", newInvoice, nil},
		{"open", openInvoice, nil},
		{"partially paid", func(t *testing.T) *Invoice {
			i := openInvoice(t)
			_, _ = i.RecordPayment(usd(1), d(2026, 1, 2))
			return i
		}, ErrInvalidTransition},
		{"paid", func(t *testing.T) *Invoice {
			i := openInvoice(t)
			_, _ = i.RecordPayment(usd(125000), d(2026, 1, 2))
			return i
		}, ErrInvalidTransition},
		{"void twice", func(t *testing.T) *Invoice {
			i := openInvoice(t)
			_ = i.Void()
			return i
		}, ErrInvalidTransition},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			inv := c.setup(t)
			before := inv.Status
			err := inv.Void()
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if err == nil && inv.Status != StatusVoid {
				t.Fatal(inv.Status)
			}
			if err != nil && inv.Status != before {
				t.Fatal("a refused step must not change the status")
			}
		})
	}
}

func TestIssueOnlyFromDraft(t *testing.T) {
	inv := openInvoice(t)
	if err := inv.Issue(); !errors.Is(err, ErrInvalidTransition) {
		t.Fatal(err)
	}
}

func TestIsOverdue(t *testing.T) {
	due := d(2026, 1, 31)
	cases := []struct {
		name  string
		setup func(t *testing.T) *Invoice
		today time.Time
		want  bool
	}{
		{"open past due", openInvoice, d(2026, 2, 1), true},
		{"open on due day", openInvoice, d(2026, 1, 31), false},
		{"open before due", openInvoice, d(2026, 1, 30), false},
		{"time of day ignored", openInvoice, time.Date(2026, 1, 31, 23, 59, 0, 0, time.UTC), false},
		{"non-UTC zone cut to UTC day", openInvoice, time.Date(2026, 2, 1, 1, 0, 0, 0, time.FixedZone("x", 3*3600)), false}, // 2026-01-31 22:00 UTC
		{"draft past due", newInvoice, d(2026, 3, 1), false},
		{"void past due", func(t *testing.T) *Invoice { i := openInvoice(t); _ = i.Void(); return i }, d(2026, 3, 1), false},
		{"paid past due", func(t *testing.T) *Invoice {
			i := openInvoice(t)
			_, _ = i.RecordPayment(usd(125000), d(2026, 1, 2))
			return i
		}, d(2026, 3, 1), false},
		{"partially paid past due", func(t *testing.T) *Invoice {
			i := openInvoice(t)
			_, _ = i.RecordPayment(usd(1), d(2026, 1, 2))
			return i
		}, d(2026, 3, 1), true},
	}
	_ = due
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.setup(t).IsOverdue(c.today); got != c.want {
				t.Fatalf("got %v want %v", got, c.want)
			}
		})
	}
}

func TestParseStatus(t *testing.T) {
	for _, s := range []Status{StatusDraft, StatusOpen, StatusPartiallyPaid, StatusPaid, StatusVoid} {
		got, err := ParseStatus(string(s))
		if err != nil || got != s {
			t.Fatalf("%s: %v %v", s, got, err)
		}
	}
	if _, err := ParseStatus("overdue"); !errors.Is(err, ErrInvalidStatus) {
		t.Fatal(err)
	}
}

func TestNewCustomer(t *testing.T) {
	c, err := NewCustomer("cus_1", "  Atlas Supply ", "ap@atlas.example", d(2026, 1, 1))
	if err != nil || c.Name != "Atlas Supply" || c.Email != "ap@atlas.example" {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := NewCustomer("cus_1", "ok", "", d(2026, 1, 1)); err != nil {
		t.Fatalf("email is optional: %v", err)
	}
	if _, err := NewCustomer("cus_1", "   ", "", d(2026, 1, 1)); !errors.Is(err, ErrInvalidName) {
		t.Fatal(err)
	}
	if _, err := NewCustomer("cus_1", "ok", "not-an-email", d(2026, 1, 1)); !errors.Is(err, ErrInvalidEmail) {
		t.Fatal(err)
	}
}
