package app_test

import (
	"testing"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
)

// openInv creates an open invoice totalling 100000 (2 x 50000).
func (e *env) openInv(t *testing.T) *domain.Invoice {
	t.Helper()
	inv, err := e.svc.CreateInvoice(e.ctx, e.in(e.customer(t).ID, "INV-C1", false))
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func (e *env) balance(t *testing.T, id string) (domain.Money, domain.Status, int) {
	t.Helper()
	inv, err := e.svc.GetInvoice(e.ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return inv.Balance(), inv.Status, len(inv.Credits)
}

func mp(n int64) *domain.Money { m := usd(n); return &m }

func TestSettledCreditsTheAgreedCredit(t *testing.T) {
	e := setup(t)
	inv := e.openInv(t)
	res, err := e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{
		InvoiceID: inv.ID, DisputeID: "dsp_1", Outcome: "settled", Credit: mp(7550), Amount: mp(20000),
	})
	if err != nil || !res.Applied || res.Credit.Amount != usd(7550) || res.Credit.ID == "" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if b, st, n := e.balance(t, inv.ID); b != usd(92450) || st != domain.StatusPartiallyPaid || n != 1 {
		t.Fatalf("balance %v status %s credits %d", b, st, n)
	}
}

func TestUpheldCreditsTheWholeDisputedAmount(t *testing.T) {
	e := setup(t)
	inv := e.openInv(t)
	if _, err := e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{
		InvoiceID: inv.ID, DisputeID: "dsp_1", Outcome: "upheld", Amount: mp(20000),
	}); err != nil {
		t.Fatal(err)
	}
	if b, _, _ := e.balance(t, inv.ID); b != usd(80000) {
		t.Fatalf("balance %v", b)
	}
}

func TestUpheldForTheFullInvoiceSettlesIt(t *testing.T) {
	e := setup(t)
	inv := e.openInv(t)
	if _, err := e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{
		InvoiceID: inv.ID, DisputeID: "dsp_1", Outcome: "upheld", Amount: mp(100000),
	}); err != nil {
		t.Fatal(err)
	}
	if b, st, _ := e.balance(t, inv.ID); !b.IsZero() || st != domain.StatusPaid {
		t.Fatalf("balance %v status %s", b, st)
	}
}

func TestRejectedCreditsNothing(t *testing.T) {
	e := setup(t)
	inv := e.openInv(t)
	res, err := e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{
		InvoiceID: inv.ID, DisputeID: "dsp_1", Outcome: "rejected", Amount: mp(20000), Credit: mp(500),
	})
	if err != nil || res.Applied {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if b, st, n := e.balance(t, inv.ID); b != usd(100000) || st != domain.StatusOpen || n != 0 {
		t.Fatalf("balance %v status %s credits %d", b, st, n)
	}
}

func TestDuplicateAndRedeliveredEventChangeNothing(t *testing.T) {
	e := setup(t)
	inv := e.openInv(t)
	in := app.DisputeResolution{InvoiceID: inv.ID, DisputeID: "dsp_1", Outcome: "settled", Credit: mp(1000), Amount: mp(5000)}
	for i := 0; i < 3; i++ {
		res, err := e.svc.ApplyDisputeResolution(e.ctx, in)
		if err != nil || res.Applied != (i == 0) {
			t.Fatalf("call %d: res=%+v err=%v", i, res, err)
		}
	}
	if b, _, n := e.balance(t, inv.ID); b != usd(99000) || n != 1 {
		t.Fatalf("balance %v credits %d", b, n)
	}
}

func TestCreditNeverExceedsTheBalance(t *testing.T) {
	e := setup(t)
	inv := e.openInv(t)
	if _, _, err := e.svc.RecordPayment(e.ctx, app.RecordPaymentInput{InvoiceID: inv.ID, Amount: usd(90000)}); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{
		InvoiceID: inv.ID, DisputeID: "dsp_1", Outcome: "upheld", Amount: mp(60000),
	})
	if err != nil || res.Credit.Amount != usd(10000) {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if b, st, _ := e.balance(t, inv.ID); !b.IsZero() || st != domain.StatusPaid {
		t.Fatalf("balance %v status %s", b, st)
	}
}

func TestVoidInvoiceIgnoresCredit(t *testing.T) {
	e := setup(t)
	inv := e.openInv(t)
	if _, err := e.svc.VoidInvoice(e.ctx, inv.ID); err != nil {
		t.Fatal(err)
	}
	res, err := e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{
		InvoiceID: inv.ID, DisputeID: "dsp_1", Outcome: "upheld", Amount: mp(500),
	})
	if err != nil || res.Applied {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	if _, st, n := e.balance(t, inv.ID); st != domain.StatusVoid || n != 0 {
		t.Fatalf("status %s credits %d", st, n)
	}
}

func TestResolutionErrors(t *testing.T) {
	e := setup(t)
	inv := e.openInv(t)
	_, err := e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{InvoiceID: "inv_nope", DisputeID: "d", Outcome: "upheld", Amount: mp(1)})
	wantErr(t, err, errx.KindNotFound, app.CodeInvoiceNotFound)
	_, err = e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{InvoiceID: inv.ID, DisputeID: "d", Outcome: "settled"})
	wantErr(t, err, errx.KindInvalid, app.CodeInvalidInput)
	_, err = e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{InvoiceID: inv.ID, DisputeID: "d", Outcome: "maybe", Amount: mp(1)})
	wantErr(t, err, errx.KindInvalid, app.CodeInvalidInput)
	_, err = e.svc.ApplyDisputeResolution(e.ctx, app.DisputeResolution{
		InvoiceID: inv.ID, DisputeID: "d", Outcome: "upheld", Amount: &domain.Money{Amount: 5, Currency: "EUR"},
	})
	wantErr(t, err, errx.KindInvalid, app.CodeInvalidAmount)
}
