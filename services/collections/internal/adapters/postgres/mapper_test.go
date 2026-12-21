package postgres

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

var t0 = time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)

func TestReminderRoundTrip(t *testing.T) {
	cases := []domain.Reminder{
		{ID: "p_r1", TenantID: "ten", PlanID: "p", InvoiceID: "i1", Step: 1, DueAt: t0, State: domain.ReminderScheduled},
		{ID: "p_r2", TenantID: "ten", PlanID: "p", InvoiceID: "i1", Step: 2, DueAt: t0, State: domain.ReminderScheduled,
			LeaseUntil: t0.Add(5 * time.Minute), Attempts: 3},
		{ID: "p_r3", TenantID: "ten", PlanID: "p", InvoiceID: "i1", Step: 3, DueAt: t0, State: domain.ReminderSuppressed,
			SuppressionReason: domain.ReasonOutsideBusinessHours, ResumeAt: t0.Add(24 * time.Hour)},
		{ID: "p_r4", TenantID: "ten", PlanID: "p", InvoiceID: "i1", Step: 4, DueAt: t0, State: domain.ReminderSending},
	}
	for _, want := range cases {
		got := reminderFromRow(reminderToRow(want))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("round trip of %s:\n got %+v\nwant %+v", want.ID, got, want)
		}
	}
}

func TestReminderZeroTimesAreNull(t *testing.T) {
	row := reminderToRow(domain.Reminder{ID: "r", DueAt: t0, State: domain.ReminderScheduled})
	if row.ResumeAt != nil || row.LeaseUntil != nil || row.SuppressionReason != nil {
		t.Fatalf("row = %+v, want NULL optional columns", row)
	}
}

func TestReminderStateMapsFromTheRow(t *testing.T) {
	for _, s := range []domain.ReminderState{domain.ReminderScheduled, domain.ReminderSending, domain.ReminderSent,
		domain.ReminderSuppressed, domain.ReminderFailed} {
		if got := reminderFromRow(reminderRow{State: string(s)}).State; got != s {
			t.Errorf("State = %q, want %q", got, s)
		}
	}
}

func TestReminderTimesComeBackInUTC(t *testing.T) {
	zone := time.FixedZone("x", 3*3600)
	got := reminderFromRow(reminderRow{DueAt: t0.In(zone), ResumeAt: func() *time.Time { v := t0.In(zone); return &v }()})
	if got.DueAt.Location() != time.UTC || got.ResumeAt.Location() != time.UTC || !got.DueAt.Equal(t0) {
		t.Fatalf("got %+v", got)
	}
}

func TestPlanRoundTrip(t *testing.T) {
	cases := []domain.Plan{
		{ID: "p", TenantID: "ten", InvoiceID: "i1", OverdueSince: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			NextStep: 1, NextSendAt: t0, Status: domain.PlanActive},
		{ID: "p2", TenantID: "ten", InvoiceID: "i2", OverdueSince: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
			NextStep: 4, Status: domain.PlanCompleted}, // NextSendAt zero <-> NULL
	}
	for _, want := range cases {
		row := planToRow(want)
		if want.NextSendAt.IsZero() != (row.NextSendAt == nil) {
			t.Errorf("%s: NextSendAt NULL mismatch: %+v", want.ID, row)
		}
		if got := planFromRow(row); !reflect.DeepEqual(got, want) {
			t.Errorf("round trip of %s:\n got %+v\nwant %+v", want.ID, got, want)
		}
	}
}

func TestPlanOverdueSinceIsADate(t *testing.T) {
	row := planToRow(domain.Plan{OverdueSince: time.Date(2026, 12, 1, 15, 4, 0, 0, time.UTC)})
	if want := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC); !row.OverdueSince.Equal(want) {
		t.Fatalf("OverdueSince = %s, want %s", row.OverdueSince, want)
	}
}

func TestEverySQLStatementIsScopedByTenant(t *testing.T) {
	for name, s := range map[string]string{
		"lease": sqlLeaseDue, "save": sqlSaveReminder, "get": sqlGetReminder, "list": sqlListForInvoice,
		"getPlan": sqlGetPlan, "savePlan": sqlSavePlan, "listPlans": sqlListPlans,
	} {
		if !strings.Contains(s, "tenant_id = $1") {
			t.Errorf("%s statement is not scoped by tenant_id = $1", name)
		}
	}
	if !strings.Contains(sqlLeaseDue, "FOR UPDATE SKIP LOCKED") {
		t.Error("lease statement lacks FOR UPDATE SKIP LOCKED")
	}
}
