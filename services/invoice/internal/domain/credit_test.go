package domain

import (
	"errors"
	"testing"
	"time"
)

var creditAt = time.Date(2026, 2, 1, 10, 0, 0, 0, time.UTC)

// openInvoice totals 125000 (2 x 50000 + 25000).

func TestCreditLowersBalanceAndMarksPartiallyPaid(t *testing.T) {
	inv := openInvoice(t)
	c, applied, err := inv.ApplyCredit("crd_1", "dsp_1", "settled", usd(7550), creditAt)
	if err != nil || !applied {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	if c.ID != "crd_1" || c.DisputeID != "dsp_1" || c.Amount != usd(7550) || c.Outcome != "settled" || !c.CreatedAt.Equal(creditAt) {
		t.Fatalf("credit = %+v", c)
	}
	if got := inv.Balance(); got != usd(117450) {
		t.Fatalf("balance = %v", got)
	}
	if inv.Status != StatusPartiallyPaid || len(inv.Credits) != 1 {
		t.Fatalf("status %s credits %d", inv.Status, len(inv.Credits))
	}
	if inv.Credited() != usd(7550) {
		t.Fatalf("credited = %v", inv.Credited())
	}
}

func TestBalanceIsTotalMinusPaymentsMinusCredits(t *testing.T) {
	inv := openInvoice(t)
	if _, err := inv.RecordPayment(usd(25000), creditAt); err != nil {
		t.Fatal(err)
	}
	if _, _, err := inv.ApplyCredit("crd_1", "dsp_1", "settled", usd(5000), creditAt); err != nil {
		t.Fatal(err)
	}
	if got := inv.Balance(); got != usd(95000) {
		t.Fatalf("balance = %v", got)
	}
	// A payment may not exceed what the credit left.
	if _, err := inv.RecordPayment(usd(95001), creditAt); !errors.Is(err, ErrOverpayment) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreditIsCappedAtTheBalance(t *testing.T) {
	inv := openInvoice(t)
	if _, err := inv.RecordPayment(usd(100000), creditAt); err != nil {
		t.Fatal(err)
	}
	c, applied, err := inv.ApplyCredit("crd_1", "dsp_1", "upheld", usd(80000), creditAt)
	if err != nil || !applied {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	if c.Amount != usd(25000) {
		t.Fatalf("recorded %v, want the clamped 25000", c.Amount)
	}
	if inv.Balance() != usd(0) {
		t.Fatalf("balance = %v", inv.Balance())
	}
}

func TestCreditReachingZeroSettlesTheInvoice(t *testing.T) {
	inv := openInvoice(t)
	if _, _, err := inv.ApplyCredit("crd_1", "dsp_1", "upheld", usd(125000), creditAt); err != nil {
		t.Fatal(err)
	}
	if inv.Status != StatusPaid || inv.Balance() != usd(0) {
		t.Fatalf("status %s balance %v", inv.Status, inv.Balance())
	}
}

func TestCreditOnAZeroBalanceRecordsNothing(t *testing.T) {
	inv := openInvoice(t)
	if _, err := inv.RecordPayment(usd(125000), creditAt); err != nil {
		t.Fatal(err)
	}
	_, applied, err := inv.ApplyCredit("crd_1", "dsp_1", "upheld", usd(100), creditAt)
	if err != nil || applied || len(inv.Credits) != 0 {
		t.Fatalf("applied=%v err=%v credits=%d", applied, err, len(inv.Credits))
	}
}

func TestSameDisputeIsCreditedOnce(t *testing.T) {
	inv := openInvoice(t)
	if _, _, err := inv.ApplyCredit("crd_1", "dsp_1", "settled", usd(1000), creditAt); err != nil {
		t.Fatal(err)
	}
	_, applied, err := inv.ApplyCredit("crd_2", "dsp_1", "settled", usd(1000), creditAt)
	if err != nil || applied {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	if len(inv.Credits) != 1 || inv.Balance() != usd(124000) {
		t.Fatalf("credits %d balance %v", len(inv.Credits), inv.Balance())
	}
}

func TestVoidAndDraftInvoicesIgnoreCredits(t *testing.T) {
	void := openInvoice(t)
	if err := void.Void(); err != nil {
		t.Fatal(err)
	}
	for name, inv := range map[string]*Invoice{"void": void, "draft": newInvoice(t)} {
		_, applied, err := inv.ApplyCredit("crd_1", "dsp_1", "upheld", usd(100), creditAt)
		if err != nil || applied || len(inv.Credits) != 0 {
			t.Errorf("%s: applied=%v err=%v credits=%d", name, applied, err, len(inv.Credits))
		}
	}
	if void.Status != StatusVoid {
		t.Fatalf("status = %s", void.Status)
	}
}

func TestCreditRejectsBadInput(t *testing.T) {
	cases := map[string]struct {
		m   Money
		id  string
		err error
	}{
		"zero":     {usd(0), "dsp_1", ErrInvalidAmount},
		"currency": {Money{100, "EUR"}, "dsp_1", ErrCurrencyMismatch},
		"no id":    {usd(100), "", ErrInvalidAmount},
	}
	for name, c := range cases {
		inv := openInvoice(t)
		_, applied, err := inv.ApplyCredit("crd_1", c.id, "settled", c.m, creditAt)
		if !errors.Is(err, c.err) || applied || len(inv.Credits) != 0 {
			t.Errorf("%s: applied=%v err=%v", name, applied, err)
		}
	}
}

func TestPaidInvoiceThroughCreditIsNotOverdue(t *testing.T) {
	inv := openInvoice(t)
	_, _, _ = inv.ApplyCredit("crd_1", "dsp_1", "upheld", usd(125000), creditAt)
	if inv.IsOverdue(d(2026, 6, 1)) {
		t.Fatal("a settled invoice is overdue")
	}
}
