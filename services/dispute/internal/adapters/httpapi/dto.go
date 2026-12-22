// Package httpapi is the HTTP edge of the dispute service: wire models, mappers, handlers and routes.
// Wire models are never reused as domain or storage types.
package httpapi

import "time"

// Money is whole minor units plus an ISO 4217 code.
type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// OpenDisputeRequest is the body of POST /v1/invoices/{invoice_id}/disputes.
type OpenDisputeRequest struct {
	Reason string `json:"reason"`
	Amount Money  `json:"amount"`
}

// AddNoteRequest is the body of POST /v1/disputes/{dispute_id}/notes.
type AddNoteRequest struct {
	Text string `json:"text"`
}

// ResolveRequest is the body of POST /v1/disputes/{dispute_id}/resolve.
type ResolveRequest struct {
	Outcome string `json:"outcome"`
	Credit  *Money `json:"credit,omitempty"`
}

// NoteResponse is one note of a dispute.
type NoteResponse struct {
	ID        string    `json:"id"`
	Text      string    `json:"text"`
	Author    string    `json:"author"`
	CreatedAt time.Time `json:"created_at"`
}

// DisputeResponse is a dispute with its notes. Notes is always an array.
type DisputeResponse struct {
	ID         string         `json:"id"`
	InvoiceID  string         `json:"invoice_id"`
	Reason     string         `json:"reason"`
	Amount     Money          `json:"amount"`
	State      string         `json:"state"`
	Outcome    string         `json:"outcome,omitempty"`
	Credit     *Money         `json:"credit,omitempty"`
	Notes      []NoteResponse `json:"notes"`
	OpenedBy   string         `json:"opened_by"`
	ResolvedBy string         `json:"resolved_by,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	ResolvedAt *time.Time     `json:"resolved_at,omitempty"`
}

// StatusResponse answers GET /v1/invoices/{invoice_id}/dispute-status. State is "none" when the
// invoice has no dispute, and then DisputeID is left out.
type StatusResponse struct {
	InvoiceID string `json:"invoice_id"`
	State     string `json:"state"`
	DisputeID string `json:"dispute_id,omitempty"`
}

// DisputeListResponse is the DisputeList schema; Items is never null, NextCursor is absent on the
// last page.
type DisputeListResponse struct {
	Items      []DisputeResponse `json:"items"`
	NextCursor string            `json:"next_cursor,omitempty"`
}
