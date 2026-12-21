package httpapi

import (
	"context"
	"net/http"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
)

// service is the part of app.Service the handlers use.
type service interface {
	OpenDispute(ctx context.Context, in app.OpenInput) (*domain.Dispute, error)
	GetDispute(ctx context.Context, id string) (*domain.Dispute, error)
	AddNote(ctx context.Context, id, text string) (*domain.Dispute, error)
	StartReview(ctx context.Context, id string) (*domain.Dispute, error)
	Resolve(ctx context.Context, in app.ResolveInput) (*domain.Dispute, error)
	StatusOf(ctx context.Context, invoiceID string) (app.Status, error)
}

type handlers struct{ svc service }

// writeDispute answers with the dispute and its ETag.
func writeDispute(w http.ResponseWriter, status int, d *domain.Dispute) error {
	w.Header().Set("ETag", ETag(d))
	return httpx.WriteJSON(w, status, ToDisputeResponse(d))
}

func (h *handlers) open(w http.ResponseWriter, r *http.Request) error {
	var req OpenDisputeRequest
	if err := httpx.DecodeJSON(w, r, &req, 0); err != nil {
		return err
	}
	d, err := h.svc.OpenDispute(r.Context(), ToOpenInput(r.PathValue("invoice_id"), req))
	if err != nil {
		return err
	}
	w.Header().Set("Location", "/v1/disputes/"+d.ID)
	return writeDispute(w, http.StatusCreated, d)
}

func (h *handlers) get(w http.ResponseWriter, r *http.Request) error {
	d, err := h.svc.GetDispute(r.Context(), r.PathValue("dispute_id"))
	if err != nil {
		return err
	}
	return writeDispute(w, http.StatusOK, d)
}

func (h *handlers) addNote(w http.ResponseWriter, r *http.Request) error {
	var req AddNoteRequest
	if err := httpx.DecodeJSON(w, r, &req, 0); err != nil {
		return err
	}
	d, err := h.svc.AddNote(r.Context(), r.PathValue("dispute_id"), req.Text)
	if err != nil {
		return err
	}
	return writeDispute(w, http.StatusCreated, d)
}

func (h *handlers) review(w http.ResponseWriter, r *http.Request) error {
	d, err := h.svc.StartReview(r.Context(), r.PathValue("dispute_id"))
	if err != nil {
		return err
	}
	return writeDispute(w, http.StatusOK, d)
}

func (h *handlers) resolve(w http.ResponseWriter, r *http.Request) error {
	var req ResolveRequest
	if err := httpx.DecodeJSON(w, r, &req, 0); err != nil {
		return err
	}
	d, err := h.svc.Resolve(r.Context(), ToResolveInput(r.PathValue("dispute_id"), req))
	if err != nil {
		return err
	}
	return writeDispute(w, http.StatusOK, d)
}

// status answers the lookup Collections uses. An invoice with no dispute has the state "none".
func (h *handlers) status(w http.ResponseWriter, r *http.Request) error {
	st, err := h.svc.StatusOf(r.Context(), r.PathValue("invoice_id"))
	if err != nil {
		return err
	}
	if st.State == "" {
		st.State = "none"
	}
	return httpx.WriteJSON(w, http.StatusOK, ToStatusResponse(st))
}
