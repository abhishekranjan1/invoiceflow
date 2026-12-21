package policy

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

type stubLookup struct {
	info InvoiceInfo
	err  error
	got  string
}

func (s *stubLookup) Get(_ context.Context, id string) (InvoiceInfo, error) {
	s.got = id
	return s.info, s.err
}
func (s *stubLookup) ListOverdue(context.Context, time.Time) ([]InvoiceInfo, error) { return nil, nil }

type stubClock struct{ now time.Time }

func (c stubClock) Now() time.Time { return c.now }

func owedInvoice(status InvoiceStatus, amount int64) InvoiceInfo {
	return InvoiceInfo{ID: "inv1", Status: status, Balance: Money{Amount: amount, Currency: "USD"}}
}

func TestInvoiceStillOwed(t *testing.T) {
	cases := []struct {
		name     string
		info     InvoiceInfo
		suppress bool
	}{
		{"open with balance", owedInvoice(InvoiceOpen, 500), false},
		{"partially paid with balance", owedInvoice(InvoicePartiallyPaid, 1), false},
		{"paid", owedInvoice(InvoicePaid, 0), true},
		{"paid but balance left", owedInvoice(InvoicePaid, 100), true},
		{"void", owedInvoice(InvoiceVoid, 100), true},
		{"open with zero balance", owedInvoice(InvoiceOpen, 0), true},
		{"open with negative balance", owedInvoice(InvoiceOpen, -5), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			lk := &stubLookup{info: c.info}
			d, err := NewInvoiceStillOwedPolicy(lk).Evaluate(context.Background(), domain.Reminder{InvoiceID: "inv1"})
			if err != nil {
				t.Fatal(err)
			}
			if lk.got != "inv1" {
				t.Fatalf("looked up %q, want inv1", lk.got)
			}
			if !c.suppress {
				if !domain.IsAllow(d) {
					t.Fatalf("got %#v, want Allow", d)
				}
				return
			}
			s, ok := d.(domain.Suppress)
			if !ok || s.Reason != domain.ReasonInvoiceSettled || !s.ResumeAt.IsZero() {
				t.Fatalf("got %#v, want Suppress{invoice_settled} with no resume time", d)
			}
		})
	}
}

func TestInvoiceStillOwedLookupErrorIsAnError(t *testing.T) {
	boom := errors.New("down")
	d, err := NewInvoiceStillOwedPolicy(&stubLookup{err: boom}).Evaluate(context.Background(), domain.Reminder{InvoiceID: "inv1"})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want it to wrap the lookup error", err)
	}
	if d != nil && domain.IsAllow(d) {
		t.Fatal("a lookup error must never allow")
	}
}

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func evalHours(t *testing.T, h BusinessHours, now string) domain.Decision {
	t.Helper()
	d, err := NewBusinessHoursPolicy(stubClock{at(now)}, h).Evaluate(context.Background(), domain.Reminder{})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestBusinessHoursDefaults(t *testing.T) {
	h := DefaultBusinessHours()
	if h.StartHour != 9 || h.EndHour != 17 || h.TimeZone != "UTC" || len(h.Weekdays) != 5 ||
		h.Weekdays[0] != time.Monday || h.Weekdays[4] != time.Friday {
		t.Fatalf("defaults = %+v", h)
	}
}

func TestBusinessHoursWindow(t *testing.T) {
	// 2026-12-21 is a Monday.
	h := DefaultBusinessHours()
	cases := []struct {
		name, now, resume string // resume empty means Allow
	}{
		{"start is inside", "2026-12-21T09:00:00Z", ""},
		{"middle of day", "2026-12-23T12:30:00Z", ""},
		{"last minute", "2026-12-21T16:59:59Z", ""},
		{"end is outside", "2026-12-21T17:00:00Z", "2026-12-22T09:00:00Z"},
		{"before start", "2026-12-21T08:59:59Z", "2026-12-21T09:00:00Z"},
		{"friday evening waits for monday", "2026-12-25T18:00:00Z", "2026-12-28T09:00:00Z"},
		{"saturday", "2026-12-26T10:00:00Z", "2026-12-28T09:00:00Z"},
		{"sunday", "2026-12-27T10:00:00Z", "2026-12-28T09:00:00Z"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := evalHours(t, h, c.now)
			if c.resume == "" {
				if !domain.IsAllow(d) {
					t.Fatalf("got %#v, want Allow", d)
				}
				return
			}
			s, ok := d.(domain.Suppress)
			if !ok || s.Reason != domain.ReasonOutsideBusinessHours {
				t.Fatalf("got %#v, want Suppress{outside_business_hours}", d)
			}
			if !s.ResumeAt.Equal(at(c.resume)) {
				t.Fatalf("ResumeAt = %s, want %s", s.ResumeAt, c.resume)
			}
		})
	}
}

func TestBusinessHoursTimeZone(t *testing.T) {
	h := DefaultBusinessHours()
	h.TimeZone = "America/New_York"                                       // UTC-5 in December
	if d := evalHours(t, h, "2026-12-21T14:00:00Z"); !domain.IsAllow(d) { // 09:00 local
		t.Fatalf("09:00 local = %#v, want Allow", d)
	}
	s, ok := evalHours(t, h, "2026-12-21T13:59:00Z").(domain.Suppress) // 08:59 local
	if !ok || !s.ResumeAt.Equal(at("2026-12-21T14:00:00Z")) {
		t.Fatalf("08:59 local = %#v, want resume 14:00Z", s)
	}
}

func TestBusinessHoursCustomDays(t *testing.T) {
	h := BusinessHours{StartHour: 8, EndHour: 12, Weekdays: []time.Weekday{time.Wednesday}, TimeZone: "UTC"}
	s, ok := evalHours(t, h, "2026-12-21T09:00:00Z").(domain.Suppress) // Monday
	if !ok || !s.ResumeAt.Equal(at("2026-12-23T08:00:00Z")) {
		t.Fatalf("got %#v, want resume Wednesday 08:00Z", s)
	}
}

func TestBusinessHoursInvalidSettingsErrorNeverAllow(t *testing.T) {
	bad := []BusinessHours{
		{StartHour: 17, EndHour: 9, Weekdays: []time.Weekday{time.Monday}, TimeZone: "UTC"},
		{StartHour: 9, EndHour: 25, Weekdays: []time.Weekday{time.Monday}, TimeZone: "UTC"},
		{StartHour: 9, EndHour: 17, Weekdays: nil, TimeZone: "UTC"},
		{StartHour: 9, EndHour: 17, Weekdays: []time.Weekday{time.Monday}, TimeZone: "Not/AZone"},
	}
	for i, h := range bad {
		if err := h.Validate(); err == nil {
			t.Errorf("case %d: Validate accepted %+v", i, h)
		}
		d, err := NewBusinessHoursPolicy(stubClock{at("2026-12-21T10:00:00Z")}, h).Evaluate(context.Background(), domain.Reminder{})
		if err == nil || (d != nil && domain.IsAllow(d)) {
			t.Errorf("case %d: got (%#v, %v), want an error and no Allow", i, d, err)
		}
	}
}
