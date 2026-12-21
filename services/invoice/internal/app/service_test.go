package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app/fakes"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/ports"
)

var now = time.Date(2026, 3, 10, 9, 30, 0, 0, time.UTC)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
func usd(n int64) domain.Money                 { return domain.Money{Amount: n, Currency: "USD"} }

type env struct {
	svc *app.Service
	mem *fakes.Memory
	clk *clock.Fake
	ctx context.Context
}

func setup(t *testing.T) *env {
	t.Helper()
	mem := fakes.NewMemory()
	clk := clock.NewFake(now)
	return &env{
		svc: app.New(app.Deps{Invoices: mem, Customers: mem, UoW: mem, Clock: clk, IDs: fakes.NewSequentialIDs()}),
		mem: mem, clk: clk, ctx: reqctx.WithTenantID(context.Background(), "t1"),
	}
}

func (e *env) customer(t *testing.T) *domain.Customer {
	t.Helper()
	c, err := e.svc.CreateCustomer(e.ctx, app.CreateCustomerInput{Name: "Acme", Email: "ap@acme.test"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (e *env) in(cus, number string, draft bool) app.CreateInvoiceInput {
	return app.CreateInvoiceInput{
		CustomerID: cus, Number: number, DueDate: day(2026, 3, 31), Currency: "USD", Draft: draft,
		Lines: []domain.Line{{Description: "work", Quantity: 2, UnitPrice: usd(50000)}},
	}
}

func wantErr(t *testing.T, err error, kind errx.Kind, code string) {
	t.Helper()
	ae, ok := errx.As(err)
	if !ok || ae.Kind != kind || ae.Code != code {
		t.Fatalf("err = %v, want %v %s", err, kind, code)
	}
}

func TestCustomers(t *testing.T) {
	e := setup(t)
	c := e.customer(t)
	if c.ID != "cus_000001" || !c.CreatedAt.Equal(now) {
		t.Fatalf("customer = %+v", c)
	}
	got, err := e.svc.GetCustomer(e.ctx, c.ID)
	if err != nil || got.Name != "Acme" {
		t.Fatalf("get = %+v, %v", got, err)
	}
	_, err = e.svc.GetCustomer(e.ctx, "cus_nope")
	wantErr(t, err, errx.KindNotFound, "customer.not_found")
	_, err = e.svc.CreateCustomer(e.ctx, app.CreateCustomerInput{Name: " "})
	wantErr(t, err, errx.KindInvalid, "invoice.invalid_input")
	// another tenant cannot see it
	_, err = e.svc.GetCustomer(reqctx.WithTenantID(context.Background(), "t2"), c.ID)
	wantErr(t, err, errx.KindNotFound, "customer.not_found")

	e.svc.CreateCustomer(e.ctx, app.CreateCustomerInput{Name: "Globex"})
	page, err := e.svc.ListCustomers(e.ctx, app.ListCustomersInput{Query: "glob"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Name != "Globex" {
		t.Fatalf("query = %+v, %v", page, err)
	}
}

func TestCreateInvoice(t *testing.T) {
	e := setup(t)
	c := e.customer(t)
	inv, err := e.svc.CreateInvoice(e.ctx, e.in(c.ID, "INV-1", false))
	if err != nil {
		t.Fatal(err)
	}
	if inv.Status != domain.StatusOpen || inv.ID != "inv_000002" || !inv.IssueDate.Equal(day(2026, 3, 10)) {
		t.Fatalf("invoice = %+v", inv)
	}
	d, err := e.svc.CreateInvoice(e.ctx, e.in(c.ID, "INV-2", true))
	if err != nil || d.Status != domain.StatusDraft {
		t.Fatalf("draft = %+v, %v", d, err)
	}

	_, err = e.svc.CreateInvoice(e.ctx, e.in(c.ID, "INV-1", false))
	wantErr(t, err, errx.KindConflict, "invoice.duplicate_number")
	_, err = e.svc.CreateInvoice(e.ctx, e.in("cus_nope", "INV-3", false))
	wantErr(t, err, errx.KindNotFound, "customer.not_found")
	_, err = e.svc.CreateInvoice(e.ctx, e.in(c.ID, "", false))
	wantErr(t, err, errx.KindInvalid, "invoice.invalid_input")
	bad := e.in(c.ID, "INV-4", false)
	bad.Lines[0].UnitPrice = domain.Money{Amount: 1, Currency: "EUR"}
	_, err = e.svc.CreateInvoice(e.ctx, bad)
	wantErr(t, err, errx.KindInvalid, "invoice.invalid_amount")
	bad = e.in(c.ID, "INV-5", false)
	bad.Lines = nil
	_, err = e.svc.CreateInvoice(e.ctx, bad)
	wantErr(t, err, errx.KindInvalid, "invoice.invalid_input")
}

func TestGetInvoiceNotFound(t *testing.T) {
	e := setup(t)
	_, err := e.svc.GetInvoice(e.ctx, "inv_nope")
	wantErr(t, err, errx.KindNotFound, "invoice.not_found")
}

func TestRecordPayment(t *testing.T) {
	e := setup(t)
	c := e.customer(t)
	inv, _ := e.svc.CreateInvoice(e.ctx, e.in(c.ID, "INV-1", false)) // total 100000

	got, p, err := e.svc.RecordPayment(e.ctx, app.RecordPaymentInput{InvoiceID: inv.ID, Amount: usd(40000)})
	if err != nil || got.Status != domain.StatusPartiallyPaid || p.ID == "" || !p.PaidAt.Equal(now) {
		t.Fatalf("part = %+v %+v %v", got, p, err)
	}
	_, _, err = e.svc.RecordPayment(e.ctx, app.RecordPaymentInput{InvoiceID: inv.ID, Amount: usd(60001)})
	wantErr(t, err, errx.KindInvalid, "invoice.invalid_amount")
	_, _, err = e.svc.RecordPayment(e.ctx, app.RecordPaymentInput{InvoiceID: inv.ID, Amount: usd(0)})
	wantErr(t, err, errx.KindInvalid, "invoice.invalid_amount")
	got, _, err = e.svc.RecordPayment(e.ctx, app.RecordPaymentInput{InvoiceID: inv.ID, Amount: usd(60000)})
	if err != nil || got.Status != domain.StatusPaid {
		t.Fatalf("full = %+v %v", got, err)
	}
	stored, _ := e.svc.GetInvoice(e.ctx, inv.ID)
	if len(stored.Payments) != 2 || stored.Status != domain.StatusPaid {
		t.Fatalf("stored = %+v", stored)
	}
	_, _, err = e.svc.RecordPayment(e.ctx, app.RecordPaymentInput{InvoiceID: inv.ID, Amount: usd(1)})
	wantErr(t, err, errx.KindConflict, "invoice.invalid_transition")
	_, _, err = e.svc.RecordPayment(e.ctx, app.RecordPaymentInput{InvoiceID: "inv_nope", Amount: usd(1)})
	wantErr(t, err, errx.KindNotFound, "invoice.not_found")
}

func TestVoidInvoice(t *testing.T) {
	e := setup(t)
	c := e.customer(t)
	inv, _ := e.svc.CreateInvoice(e.ctx, e.in(c.ID, "INV-1", false))
	got, err := e.svc.VoidInvoice(e.ctx, inv.ID)
	if err != nil || got.Status != domain.StatusVoid {
		t.Fatalf("void = %+v %v", got, err)
	}
	_, err = e.svc.VoidInvoice(e.ctx, inv.ID)
	wantErr(t, err, errx.KindConflict, "invoice.invalid_transition")
	_, err = e.svc.VoidInvoice(e.ctx, "inv_nope")
	wantErr(t, err, errx.KindNotFound, "invoice.not_found")
}

func TestRollbackOnFailure(t *testing.T) {
	e := setup(t)
	boom := errors.New("boom")
	err := e.mem.Do(e.ctx, func(ctx context.Context) error {
		c, _ := domain.NewCustomer("cus_x", "X", "", now)
		if err := e.mem.SaveCustomer(ctx, c); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	if _, err := e.mem.GetCustomer(e.ctx, "cus_x"); !errors.Is(err, ports.ErrNotFound) {
		t.Fatalf("customer survived rollback: %v", err)
	}
}

func TestListInvoices(t *testing.T) {
	e := setup(t)
	c1, c2 := e.customer(t), e.customer(t)
	var ids []string
	for i, n := range []string{"A-1", "A-2", "A-3", "A-4"} {
		cus := c1.ID
		if i == 3 {
			cus = c2.ID
		}
		e.clk.Advance(time.Minute)
		in := e.in(cus, n, i == 2) // A-3 is a draft
		if i == 0 {
			in.IssueDate, in.DueDate = day(2026, 2, 1), day(2026, 3, 1) // A-1 is overdue
		}
		inv, err := e.svc.CreateInvoice(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, inv.ID)
	}
	list := func(in app.ListInvoicesInput) []string {
		t.Helper()
		p, err := e.svc.ListInvoices(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, i := range p.Items {
			out = append(out, i.Number)
		}
		return out
	}
	eq := func(got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("got %v, want %v", got, want)
			}
		}
	}
	yes, no := true, false
	eq(list(app.ListInvoicesInput{}), "A-1", "A-2", "A-3", "A-4")
	eq(list(app.ListInvoicesInput{CustomerID: c2.ID}), "A-4")
	eq(list(app.ListInvoicesInput{Status: "draft"}), "A-3")
	eq(list(app.ListInvoicesInput{Overdue: &yes}), "A-1")
	eq(list(app.ListInvoicesInput{Overdue: &no}), "A-2", "A-3", "A-4")
	eq(list(app.ListInvoicesInput{Number: "A-2"}), "A-2")

	// keyset paging
	p, err := e.svc.ListInvoices(e.ctx, app.ListInvoicesInput{Limit: 2})
	if err != nil || len(p.Items) != 2 || !p.HasMore {
		t.Fatalf("page1 = %+v %v", p, err)
	}
	last := p.Items[1]
	p, err = e.svc.ListInvoices(e.ctx, app.ListInvoicesInput{Limit: 2, AfterCreatedAt: last.CreatedAt, AfterID: last.ID})
	if err != nil || len(p.Items) != 2 || p.HasMore || p.Items[0].Number != "A-3" {
		t.Fatalf("page2 = %+v %v", p, err)
	}

	_, err = e.svc.ListInvoices(e.ctx, app.ListInvoicesInput{Status: "bogus"})
	wantErr(t, err, errx.KindInvalid, "invoice.invalid_input")
	_, err = e.svc.ListInvoices(e.ctx, app.ListInvoicesInput{Limit: -1})
	wantErr(t, err, errx.KindInvalid, "invoice.invalid_input")
}

func TestMapError(t *testing.T) {
	cases := []struct {
		err  error
		kind errx.Kind
		code string
	}{
		{domain.ErrInvalidTransition, errx.KindConflict, "invoice.invalid_transition"},
		{domain.ErrOverpayment, errx.KindInvalid, "invoice.invalid_amount"},
		{domain.ErrInvalidAmount, errx.KindInvalid, "invoice.invalid_amount"},
		{domain.ErrCurrencyMismatch, errx.KindInvalid, "invoice.invalid_amount"},
		{domain.ErrOverflow, errx.KindInvalid, "invoice.invalid_amount"},
		{domain.ErrInvalidEmail, errx.KindInvalid, "invoice.invalid_input"},
		{domain.ErrInvalidDates, errx.KindInvalid, "invoice.invalid_input"},
		{ports.ErrDuplicateNumber, errx.KindConflict, "invoice.duplicate_number"},
		{ports.ErrVersionConflict, errx.KindConflict, "invoice.version_conflict"},
		{errors.New("db down"), errx.KindInternal, "invoice.internal"},
	}
	for _, c := range cases {
		wantErr(t, app.MapError(c.err), c.kind, c.code)
	}
	if app.MapError(nil) != nil {
		t.Fatal("nil must stay nil")
	}
	pre := errx.NewForbidden("x.y", "no")
	if app.MapError(pre) != error(pre) {
		t.Fatal("an errx value must pass through")
	}
}
