// Package postgres implements the collections ports (ports.PlanRepo, ports.UnitOfWork) over pgx.
package postgres

import (
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// planRow and reminderRow are the stored shapes. They never leave this package. A zero time in
// the domain is NULL in the table, so optional columns are pointers.
type planRow struct {
	ID           string
	TenantID     string
	InvoiceID    string
	OverdueSince time.Time // a date column
	NextStep     int
	NextSendAt   *time.Time
	Status       string
}

type reminderRow struct {
	ID                string
	TenantID          string
	PlanID            string
	InvoiceID         string
	Step              int
	DueAt             time.Time
	State             string
	SuppressionReason *string
	ResumeAt          *time.Time
	LeaseUntil        *time.Time
	Attempts          int
}

func timePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	u := t.UTC()
	return &u
}

func timeVal(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

func planToRow(p domain.Plan) planRow {
	y, m, d := p.OverdueSince.UTC().Date()
	return planRow{
		ID: p.ID, TenantID: p.TenantID, InvoiceID: p.InvoiceID,
		OverdueSince: time.Date(y, m, d, 0, 0, 0, 0, time.UTC),
		NextStep:     p.NextStep, NextSendAt: timePtr(p.NextSendAt), Status: string(p.Status),
	}
}

func planFromRow(r planRow) domain.Plan {
	return domain.Plan{
		ID: r.ID, TenantID: r.TenantID, InvoiceID: r.InvoiceID,
		OverdueSince: r.OverdueSince.UTC(), NextStep: r.NextStep, NextSendAt: timeVal(r.NextSendAt),
		Status: domain.PlanStatus(r.Status),
	}
}

func reminderToRow(r domain.Reminder) reminderRow {
	var reason *string
	if r.SuppressionReason != "" {
		s := r.SuppressionReason
		reason = &s
	}
	return reminderRow{
		ID: r.ID, TenantID: r.TenantID, PlanID: r.PlanID, InvoiceID: r.InvoiceID, Step: r.Step,
		DueAt: r.DueAt.UTC(), State: string(r.State), SuppressionReason: reason,
		ResumeAt: timePtr(r.ResumeAt), LeaseUntil: timePtr(r.LeaseUntil), Attempts: r.Attempts,
	}
}

func reminderFromRow(r reminderRow) domain.Reminder {
	reason := ""
	if r.SuppressionReason != nil {
		reason = *r.SuppressionReason
	}
	return domain.Reminder{
		ID: r.ID, TenantID: r.TenantID, PlanID: r.PlanID, InvoiceID: r.InvoiceID, Step: r.Step,
		DueAt: r.DueAt.UTC(), State: domain.ReminderState(r.State), SuppressionReason: reason,
		ResumeAt: timeVal(r.ResumeAt), LeaseUntil: timeVal(r.LeaseUntil), Attempts: r.Attempts,
	}
}
