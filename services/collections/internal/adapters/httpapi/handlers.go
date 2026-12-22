package httpapi

import (
	"context"
	"encoding/base64"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// Service is the part of app.Service the handlers use (*app.Service satisfies it).
type Service interface {
	PlanOverdue(ctx context.Context) (app.PlanResult, error)
	RunDue(ctx context.Context) (app.RunCounts, error)
	ListForInvoice(ctx context.Context, invoiceID string) ([]domain.Reminder, error)
	ListPlans(ctx context.Context, status domain.PlanStatus) ([]domain.Plan, error)
	ListReminders(ctx context.Context, in app.ListRemindersInput) (app.ReminderPage, error)
}

// ClockControl sets the service clock. Only a settable fake clock implements it in practice
// (*clock.Fake); the router gets nil in system mode.
type ClockControl interface {
	Set(t time.Time)
}

const (
	defaultLimit = 50
	maxLimit     = 200
)

var invoiceIDPattern = regexp.MustCompile(`^inv_[0-9A-Za-z]{26}$`)

type handlers struct {
	svc   Service
	clock ClockControl
}

func badRequest(code, msg string) error {
	return errx.NewInvalid(code, msg).WithStatus(http.StatusBadRequest)
}

func (h *handlers) startRun(w http.ResponseWriter, r *http.Request) error {
	planned, err := h.svc.PlanOverdue(r.Context())
	if err != nil {
		return err
	}
	run, err := h.svc.RunDue(r.Context())
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, toRunResultDTO(planned, run))
}

func (h *handlers) listInvoiceReminders(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("invoice_id")
	if !invoiceIDPattern.MatchString(id) {
		return badRequest("request.invalid_invoice_id", "invoice_id is not a valid invoice id")
	}
	rs, err := h.svc.ListForInvoice(r.Context(), id)
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, toReminderListDTO(id, rs))
}

func (h *handlers) listReminders(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	state := domain.ReminderState(q.Get("state"))
	switch state {
	case "", domain.ReminderScheduled, domain.ReminderSending, domain.ReminderSent, domain.ReminderSuppressed, domain.ReminderFailed:
	default:
		return badRequest("request.invalid_state", "state must be scheduled, sending, sent, suppressed or failed")
	}
	limit, err := parseLimit(q.Get("limit"))
	if err != nil {
		return err
	}
	ks, err := parseReminderCursor(q.Get("cursor"))
	if err != nil {
		return err
	}
	page, err := h.svc.ListReminders(r.Context(), app.ListRemindersInput{State: state, Keyset: ks, Limit: limit})
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, toReminderPageDTO(page))
}

func (h *handlers) listPlans(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	status := domain.PlanStatus(q.Get("status"))
	switch status {
	case "", domain.PlanActive, domain.PlanCompleted, domain.PlanCancelled:
	default:
		return badRequest("request.invalid_status", "status must be active, completed or cancelled")
	}
	limit, err := parseLimit(q.Get("limit"))
	if err != nil {
		return err
	}
	offset, err := parseCursor(q.Get("cursor"))
	if err != nil {
		return err
	}
	plans, err := h.svc.ListPlans(r.Context(), status)
	if err != nil {
		return err
	}
	page, next := paginate(plans, offset, limit)
	items := make([]PlanDTO, 0, len(page))
	for _, p := range page {
		items = append(items, toPlanDTO(p))
	}
	return httpx.WriteJSON(w, http.StatusOK, PlanListDTO{Items: httpx.NonNil(items), NextCursor: next})
}

func (h *handlers) setClock(w http.ResponseWriter, r *http.Request) error {
	if h.clock == nil {
		return errx.NewNotFound("clock.not_settable", "the clock cannot be set in this mode")
	}
	var body struct {
		Now *time.Time `json:"now"`
	}
	if err := httpx.DecodeJSON(w, r, &body, 0); err != nil {
		return err
	}
	if body.Now == nil {
		return errx.NewInvalid("request.invalid", "now is required",
			errx.FieldError{Field: "now", Code: "required", Message: "now is required"})
	}
	t := body.Now.UTC()
	h.clock.Set(t)
	return httpx.WriteJSON(w, http.StatusOK, SetClockDTO{Now: rfc3339(t)})
}

func parseLimit(s string) (int, error) {
	if s == "" {
		return defaultLimit, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > maxLimit {
		return 0, badRequest("request.invalid_limit", "limit must be a whole number from 1 to 200")
	}
	return n, nil
}

// The cursor is the offset of the next plan, encoded so clients treat it as opaque.
func parseCursor(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err == nil {
		var n int
		if n, err = strconv.Atoi(string(b)); err == nil && n >= 0 {
			return n, nil
		}
	}
	return 0, badRequest("request.invalid_cursor", "cursor is not valid")
}

func paginate(plans []domain.Plan, offset, limit int) ([]domain.Plan, string) {
	if offset >= len(plans) {
		return nil, ""
	}
	end := offset + limit
	if end >= len(plans) {
		return plans[offset:], ""
	}
	return plans[offset:end], base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(end)))
}
