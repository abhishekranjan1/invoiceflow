package httpapi

import (
	"strconv"

	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
)

func moneyToDomain(m Money) domain.Money { return domain.Money{Amount: m.Amount, Currency: m.Currency} }

func moneyFromDomain(m domain.Money) Money { return Money{Amount: m.Amount, Currency: m.Currency} }

// ToOpenInput maps the open request and the invoice id from the path to the use case input.
func ToOpenInput(invoiceID string, r OpenDisputeRequest) app.OpenInput {
	return app.OpenInput{InvoiceID: invoiceID, Reason: r.Reason, Amount: moneyToDomain(r.Amount)}
}

// ToResolveInput maps the resolve request and the dispute id from the path to the use case input.
// The outcome is passed on as given; the domain rejects an unknown one.
func ToResolveInput(disputeID string, r ResolveRequest) app.ResolveInput {
	in := app.ResolveInput{DisputeID: disputeID, Outcome: domain.Outcome(r.Outcome)}
	if r.Credit != nil {
		c := moneyToDomain(*r.Credit)
		in.Credit = &c
	}
	return in
}

// ToDisputeResponse maps a dispute to its wire form, with times in UTC and Notes never nil.
func ToDisputeResponse(d *domain.Dispute) DisputeResponse {
	r := DisputeResponse{
		ID: d.ID, InvoiceID: d.InvoiceID, Reason: d.Reason, Amount: moneyFromDomain(d.Amount),
		State: string(d.State), Outcome: string(d.Outcome), Notes: make([]NoteResponse, 0, len(d.Notes)),
		OpenedBy: d.OpenedBy, ResolvedBy: d.ResolvedBy,
		CreatedAt: d.CreatedAt.UTC(), UpdatedAt: d.UpdatedAt.UTC(),
	}
	if d.Credit != nil {
		c := moneyFromDomain(*d.Credit)
		r.Credit = &c
	}
	if d.ResolvedAt != nil {
		t := d.ResolvedAt.UTC()
		r.ResolvedAt = &t
	}
	for _, n := range d.Notes {
		r.Notes = append(r.Notes, NoteResponse{ID: n.ID, Text: n.Text, Author: n.Author, CreatedAt: n.CreatedAt.UTC()})
	}
	return r
}

// ToStatusResponse maps the status lookup result to its wire form.
func ToStatusResponse(s app.Status) StatusResponse {
	return StatusResponse{InvoiceID: s.InvoiceID, State: s.State, DisputeID: s.DisputeID}
}

// ETag is the entity tag of a dispute: its version, quoted as HTTP requires.
func ETag(d *domain.Dispute) string { return `"` + strconv.Itoa(d.Version) + `"` }

// ToDisputeList maps a page; the cursor is built from the last item when more remain.
func ToDisputeList(p app.Page) DisputeListResponse {
	out := DisputeListResponse{Items: make([]DisputeResponse, len(p.Items))}
	for i, d := range p.Items {
		out.Items[i] = ToDisputeResponse(d)
	}
	if p.HasMore && len(p.Items) > 0 {
		last := p.Items[len(p.Items)-1]
		out.NextCursor = EncodeCursor(last.CreatedAt, last.ID)
	}
	return out
}
