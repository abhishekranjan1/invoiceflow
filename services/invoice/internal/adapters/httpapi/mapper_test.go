package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/contracttest"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/domain"
)

const (
	// The spec lists this server, and the router matches the request host against it.
	specServer = "http://localhost:8081"
	specPath   = "../../../../../api/openapi/invoice.yaml"
	invID      = "inv_01J9ZQ3V8K2M4N5P6R7S8T9W0X"
	cusID      = "cus_01J9ZQ3V8K2M4N5P6R7S8T9W0X"
	payID      = "pay_01J9ZQ3V8K2M4N5P6R7S8T9W0X"
	crdID      = "crd_01J9ZQ3V8K2M4N5P6R7S8T9W0X"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func usd(n int64) domain.Money { return domain.Money{Amount: n, Currency: "USD"} }

func invoice(status domain.Status, due string, pay int64) *domain.Invoice {
	d, _ := time.Parse(DateLayout, due)
	inv := &domain.Invoice{
		ID: invID, CustomerID: cusID, Number: "INV-1042", Status: status,
		IssueDate: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), DueDate: d, Currency: "USD",
		Lines:     []domain.Line{{Description: "Widgets", Quantity: 3, UnitPrice: usd(1250)}},
		Payments:  []domain.Payment{},
		CreatedAt: time.Date(2026, 11, 1, 8, 0, 0, 5000, time.UTC), Version: 2,
	}
	if pay > 0 {
		inv.Payments = append(inv.Payments, domain.Payment{ID: payID, Amount: usd(pay), PaidAt: now})
	}
	return inv
}

// check marshals v as the 200 or 201 response of method+path and validates it against the spec.
func check(t *testing.T, method, path string, status int, v any) []byte {
	t.Helper()
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.WriteHeader(status)
	_, _ = rec.Write(body)
	spec := contracttest.LoadSpec(t, specPath)
	contracttest.AssertResponse(t, spec, httptest.NewRequest(method, specServer+path, nil), rec.Result())
	return body
}

func TestInvoiceResponseMatchesSpec(t *testing.T) {
	cases := map[string]*domain.Invoice{
		"draft":   invoice(domain.StatusDraft, "2026-12-31", 0),
		"open":    invoice(domain.StatusOpen, "2026-12-31", 0),
		"part":    invoice(domain.StatusPartiallyPaid, "2026-12-01", 1000),
		"paid":    invoice(domain.StatusPaid, "2026-12-01", 3750),
		"void":    invoice(domain.StatusVoid, "2026-12-01", 0),
		"overdue": invoice(domain.StatusOpen, "2026-12-01", 0),
	}
	for name, inv := range cases {
		t.Run(name, func(t *testing.T) {
			check(t, http.MethodGet, "/v1/invoices/"+invID, 200, ToInvoiceResponse(inv, now))
			check(t, http.MethodPost, "/v1/invoices", 201, ToInvoiceResponse(inv, now))
			check(t, http.MethodPost, "/v1/invoices/"+invID+"/payments", 201, ToInvoiceResponse(inv, now))
			check(t, http.MethodPost, "/v1/invoices/"+invID+"/void", 200, ToInvoiceResponse(inv, now))
		})
	}
}

func TestInvoiceResponseValues(t *testing.T) {
	r := ToInvoiceResponse(invoice(domain.StatusPartiallyPaid, "2026-12-01", 1000), now)
	if r.Total != (Money{3750, "USD"}) || r.Balance != (Money{2750, "USD"}) {
		t.Fatalf("total %+v balance %+v", r.Total, r.Balance)
	}
	if r.Lines[0].Amount != (Money{3750, "USD"}) || r.Lines[0].UnitPrice != (Money{1250, "USD"}) {
		t.Fatalf("line %+v", r.Lines[0])
	}
	if r.IssueDate != "2026-11-01" || r.DueDate != "2026-12-01" || r.Status != "partially_paid" {
		t.Fatalf("%+v", r)
	}
	if !r.Overdue {
		t.Fatal("part-paid and past due must be overdue")
	}
}

func TestOverdueUsesTheClockPassedIn(t *testing.T) {
	inv := invoice(domain.StatusOpen, "2026-12-25", 0)
	if ToInvoiceResponse(inv, now).Overdue {
		t.Fatal("not due yet")
	}
	if !ToInvoiceResponse(inv, now.AddDate(0, 0, 10)).Overdue {
		t.Fatal("ten days later it is overdue")
	}
	if ToInvoiceResponse(invoice(domain.StatusPaid, "2026-12-01", 3750), now).Overdue {
		t.Fatal("a paid invoice is never overdue")
	}
}

func TestEmptyListsMarshalAsArrays(t *testing.T) {
	body := check(t, http.MethodGet, "/v1/invoices", 200, ToInvoiceList(app.Page[*domain.Invoice]{}, now))
	if string(body) != `{"items":[]}` {
		t.Fatalf("invoice list: %s", body)
	}
	body = check(t, http.MethodGet, "/v1/customers", 200, ToCustomerList(app.Page[*domain.Customer]{}))
	if string(body) != `{"items":[]}` {
		t.Fatalf("customer list: %s", body)
	}
	inv := invoice(domain.StatusOpen, "2026-12-31", 0)
	inv.Payments, inv.Credits = nil, nil
	b, _ := json.Marshal(ToInvoiceResponse(inv, now))
	if !strings.Contains(string(b), `"payments":[]`) || !strings.Contains(string(b), `"credits":[]`) {
		t.Fatalf("payments and credits must be []: %s", b)
	}
}

func TestInvoiceWithCreditsMatchesTheSpec(t *testing.T) {
	inv := invoice(domain.StatusOpen, "2026-12-31", 0) // total 3750
	if _, _, err := inv.ApplyCredit(crdID, "dsp_01J9ZQ3V8K2M4N5P6R7S8T9W0X", "settled", usd(750), now); err != nil {
		t.Fatal(err)
	}
	resp := ToInvoiceResponse(inv, now)
	if len(resp.Credits) != 1 || resp.Credits[0].ID != crdID || resp.Credits[0].Amount != (Money{750, "USD"}) ||
		resp.Credits[0].DisputeID == "" || !resp.Credits[0].CreatedAt.Equal(now) || resp.Balance != (Money{3000, "USD"}) {
		t.Fatalf("response %+v", resp)
	}
	body := check(t, http.MethodGet, "/v1/invoices/"+invID, 200, resp)
	if !strings.Contains(string(body), `"credits":[{"id":"`+crdID+`"`) {
		t.Fatalf("credits missing in %s", body)
	}
	check(t, http.MethodGet, "/v1/invoices", 200, ToInvoiceList(app.Page[*domain.Invoice]{Items: []*domain.Invoice{inv}}, now))
}

func TestListCursor(t *testing.T) {
	a, b := invoice(domain.StatusOpen, "2026-12-31", 0), invoice(domain.StatusOpen, "2026-12-31", 0)
	a.ID, b.ID = "inv_01J9ZQ3V8K2M4N5P6R7S8T9W0A", "inv_01J9ZQ3V8K2M4N5P6R7S8T9W0B"
	last := ToInvoiceList(app.Page[*domain.Invoice]{Items: []*domain.Invoice{a, b}}, now)
	if last.NextCursor != "" {
		t.Fatalf("last page must carry no cursor, got %q", last.NextCursor)
	}
	more := check(t, http.MethodGet, "/v1/invoices", 200,
		ToInvoiceList(app.Page[*domain.Invoice]{Items: []*domain.Invoice{a, b}, HasMore: true}, now))
	var got InvoiceListResponse
	if err := json.Unmarshal(more, &got); err != nil {
		t.Fatal(err)
	}
	at, id, err := DecodeCursor(got.NextCursor)
	if err != nil || id != b.ID || !at.Equal(b.CreatedAt) {
		t.Fatalf("cursor points at %v %q (%v), want the last item", at, id, err)
	}
}

func TestCustomerResponsesMatchSpec(t *testing.T) {
	c := &domain.Customer{ID: cusID, Name: "Atlas Supply", Email: "ap@atlas.example", CreatedAt: now, Version: 1}
	check(t, http.MethodGet, "/v1/customers/"+cusID, 200, ToCustomerResponse(c))
	check(t, http.MethodPost, "/v1/customers", 201, ToCustomerResponse(c))
	noEmail := &domain.Customer{ID: cusID, Name: "No Mail", CreatedAt: now}
	body := check(t, http.MethodGet, "/v1/customers/"+cusID, 200, ToCustomerResponse(noEmail))
	if strings.Contains(string(body), "email") {
		t.Fatalf("empty email must be omitted: %s", body)
	}
	body = check(t, http.MethodGet, "/v1/customers", 200,
		ToCustomerList(app.Page[*domain.Customer]{Items: []*domain.Customer{c}, HasMore: true}))
	if !strings.Contains(string(body), `"next_cursor"`) {
		t.Fatalf("want a cursor: %s", body)
	}
}

func TestToCreateInvoiceInput(t *testing.T) {
	in, err := ToCreateInvoiceInput(CreateInvoiceRequest{
		CustomerID: cusID, Number: "INV-7", IssueDate: "2026-12-01", DueDate: "2026-12-31", Currency: "USD",
		Lines: []CreateLineRequest{{Description: "Widgets", Quantity: 2, UnitPrice: Money{500, "USD"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if in.CustomerID != cusID || in.Number != "INV-7" || in.Currency != "USD" || in.Draft {
		t.Fatalf("%+v", in)
	}
	if !in.IssueDate.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !in.DueDate.Equal(time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("dates %v %v", in.IssueDate, in.DueDate)
	}
	if len(in.Lines) != 1 || in.Lines[0] != (domain.Line{Description: "Widgets", Quantity: 2, UnitPrice: usd(500)}) {
		t.Fatalf("lines %+v", in.Lines)
	}
}

func TestToCreateInvoiceInputBadDates(t *testing.T) {
	_, err := ToCreateInvoiceInput(CreateInvoiceRequest{IssueDate: "01/12/2026", DueDate: "2026-12-31"})
	ae, ok := errx.As(err)
	if !ok || ae.Kind != errx.KindInvalid || len(ae.Details) != 1 || ae.Details[0].Field != "issue_date" {
		t.Fatalf("got %#v", err)
	}
	_, err = ToCreateInvoiceInput(CreateInvoiceRequest{IssueDate: "x", DueDate: "y"})
	if ae, _ := errx.As(err); ae == nil || len(ae.Details) != 2 {
		t.Fatalf("want both fields reported, got %#v", err)
	}
}

func TestToRecordPaymentInput(t *testing.T) {
	paid := time.Date(2026, 12, 5, 9, 0, 0, 0, time.FixedZone("x", 3600))
	in := ToRecordPaymentInput(invID, RecordPaymentRequest{Amount: Money{100, "USD"}, PaidAt: &paid})
	if in.InvoiceID != invID || in.Amount != usd(100) || !in.PaidAt.Equal(paid) {
		t.Fatalf("%+v", in)
	}
	if in := ToRecordPaymentInput(invID, RecordPaymentRequest{Amount: Money{1, "USD"}}); !in.PaidAt.IsZero() {
		t.Fatal("an absent paid_at must map to the zero time (the use case then uses now)")
	}
}

func TestToCreateCustomerInput(t *testing.T) {
	if in := ToCreateCustomerInput(CreateCustomerRequest{Name: "A", Email: "a@b.co"}); in.Name != "A" || in.Email != "a@b.co" {
		t.Fatalf("%+v", in)
	}
}

func TestRequestJSONNamesAreSnakeCase(t *testing.T) {
	b, _ := json.Marshal(CreateInvoiceRequest{Lines: []CreateLineRequest{{}}})
	for _, k := range []string{`"customer_id"`, `"issue_date"`, `"due_date"`, `"unit_price"`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("%s missing from %s", k, b)
		}
	}
}
