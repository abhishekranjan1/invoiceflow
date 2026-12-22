// Package httpapi is the HTTP face of the collections service: routes, handlers and the response
// shapes of api/openapi/collections.yaml. It calls the app Service and holds no business rules.
package httpapi

import (
	"strings"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// ReminderDTO is one reminder of the timeline.
type ReminderDTO struct {
	ID                string  `json:"id"`
	Step              int     `json:"step"`
	DueAt             string  `json:"due_at"`
	State             string  `json:"state"`
	SuppressionReason string  `json:"suppression_reason,omitempty"`
	ResumeAt          *string `json:"resume_at,omitempty"`
}

// ReminderItemDTO is a reminder with the invoice it belongs to, for the cross-invoice list.
type ReminderItemDTO struct {
	ReminderDTO
	InvoiceID string `json:"invoice_id"`
}

// ReminderPageDTO is a page of reminders; NextCursor is absent on the last page.
type ReminderPageDTO struct {
	Items      []ReminderItemDTO `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
}

// ReminderListDTO is the timeline of one invoice.
type ReminderListDTO struct {
	InvoiceID string        `json:"invoice_id"`
	Items     []ReminderDTO `json:"items"`
}

// PlanDTO is one reminder plan.
type PlanDTO struct {
	ID         string  `json:"id"`
	InvoiceID  string  `json:"invoice_id"`
	Status     string  `json:"status"`
	NextStep   int     `json:"next_step"`
	NextSendAt *string `json:"next_send_at,omitempty"`
}

// PlanListDTO is a page of plans.
type PlanListDTO struct {
	Items      []PlanDTO `json:"items"`
	NextCursor string    `json:"next_cursor,omitempty"`
}

// RunResultDTO is what a manual run did.
type RunResultDTO struct {
	Planned    int `json:"planned"`
	Allowed    int `json:"allowed"`
	Suppressed int `json:"suppressed"`
	Deferred   int `json:"deferred"`
}

// SetClockDTO is the body and the answer of PUT /v1/admin/clock.
type SetClockDTO struct {
	Now string `json:"now"`
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func optTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := rfc3339(t)
	return &s
}

func toReminderDTO(r domain.Reminder) ReminderDTO {
	d := ReminderDTO{ID: r.ID, Step: r.Step, DueAt: rfc3339(r.DueAt), State: string(r.State)}
	if r.State == domain.ReminderSuppressed { // the reason is only meaningful while parked
		d.SuppressionReason = r.SuppressionReason
		d.ResumeAt = optTime(r.ResumeAt)
	}
	return d
}

func toReminderListDTO(invoiceID string, rs []domain.Reminder) ReminderListDTO {
	items := make([]ReminderDTO, 0, len(rs))
	for _, r := range rs {
		items = append(items, toReminderDTO(r))
	}
	return ReminderListDTO{InvoiceID: invoiceID, Items: httpx.NonNil(items)}
}

// planRef is the plan id the API shows. The service derives plan ids as "plan_"+invoice id
// (app.PlanID); the contract says "pln_" followed by the 26 characters of the invoice id's
// suffix. Both directions are deterministic, so the API id stays stable per invoice.
func planRef(id string) string {
	if rest, ok := strings.CutPrefix(id, "plan_inv_"); ok {
		return "pln_" + rest
	}
	return id
}

func toPlanDTO(p domain.Plan) PlanDTO {
	d := PlanDTO{ID: planRef(p.ID), InvoiceID: p.InvoiceID, Status: string(p.Status), NextStep: p.NextStep}
	if p.Status == domain.PlanActive {
		d.NextSendAt = optTime(p.NextSendAt)
	}
	return d
}

func toRunResultDTO(planned app.PlanResult, run app.RunCounts) RunResultDTO {
	return RunResultDTO{Planned: planned.Planned, Allowed: run.Allowed, Suppressed: run.Suppressed, Deferred: run.Deferred}
}

func toReminderPageDTO(p app.ReminderPage) ReminderPageDTO {
	items := make([]ReminderItemDTO, 0, len(p.Items))
	for _, r := range p.Items {
		items = append(items, ReminderItemDTO{ReminderDTO: toReminderDTO(r), InvoiceID: r.InvoiceID})
	}
	out := ReminderPageDTO{Items: httpx.NonNil(items)}
	if p.HasMore && len(p.Items) > 0 {
		last := p.Items[len(p.Items)-1]
		out.NextCursor = encodeReminderCursor(last.DueAt, last.ID)
	}
	return out
}
