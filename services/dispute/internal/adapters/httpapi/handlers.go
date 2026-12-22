package httpapi

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

// CodeInvalidLimit is the stable error code for a limit outside 1..maxLimit.
const CodeInvalidLimit = "request.invalid_limit"

const maxLimit = 200

// service is the part of app.Service the handlers use.
type service interface {
	OpenDispute(ctx context.Context, in app.OpenInput) (*domain.Dispute, error)
	GetDispute(ctx context.Context, id string) (*domain.Dispute, error)
	ListDisputes(ctx context.Context, in app.ListInput) (app.Page, error)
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

func (h *handlers) list(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	limit, err := parseLimit(q)
	if err != nil {
		return err
	}
	ks, err := parseKeyset(q)
	if err != nil {
		return err
	}
	page, err := h.svc.ListDisputes(r.Context(), app.ListInput{State: q.Get("state"), Keyset: ks, Limit: limit})
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, ToDisputeList(page))
}

// parseLimit reads ?limit: absent means the service default (0); anything but a whole number in
// 1..maxLimit is request.invalid_limit (422).
func parseLimit(q url.Values) (int, error) {
	raw := q.Get("limit")
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxLimit {
		return 0, errx.NewInvalid(CodeInvalidLimit, "limit must be a whole number from 1 to 200",
			errx.FieldError{Field: "limit", Code: "out_of_range", Message: "must be between 1 and 200"})
	}
	return n, nil
}

// parseKeyset decodes ?cursor; absent means from the start.
func parseKeyset(q url.Values) (ports.Keyset, error) {
	raw := q.Get("cursor")
	if raw == "" {
		return ports.Keyset{}, nil
	}
	at, id, err := DecodeCursor(raw)
	if err != nil {
		return ports.Keyset{}, err
	}
	return ports.Keyset{BeforeCreatedAt: at, BeforeID: id}, nil
}
