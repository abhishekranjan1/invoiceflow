// Package app holds the dispute use cases. It depends on ports, never on SQL or HTTP.
package app

import (
	"context"
	"errors"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

// Audit action names written to dispute_audit.
const (
	ActionOpened        = "dispute.opened"
	ActionReviewStarted = "dispute.review_started"
	ActionNoteAdded     = "dispute.note_added"
	ActionResolved      = "dispute.resolved"
)

// StateNone is the status of an invoice that has never been disputed.
const StateNone = "none"

// Deps are the ports a Service needs; all are required.
type Deps struct {
	Repo   ports.DisputeRepo
	Audit  ports.AuditLog
	Events ports.EventRecorder
	UoW    ports.UnitOfWork
	Clock  ports.Clock
	IDs    ports.IDGenerator
}

// Service runs the dispute use cases. Tenant and acting user come from the context (reqctx).
type Service struct{ d Deps }

// New builds a Service.
func New(d Deps) *Service { return &Service{d: d} }

// OpenInput is the request to open a dispute.
type OpenInput struct {
	InvoiceID string
	Reason    string
	Amount    domain.Money
}

// ResolveInput is the request to resolve a dispute; Credit is for settled only.
type ResolveInput struct {
	DisputeID string
	Outcome   domain.Outcome
	Credit    *domain.Money
}

// Status answers whether an invoice is disputed. State is "none", "open", "under_review" or
// "resolved"; DisputeID is empty for "none".
type Status struct {
	InvoiceID string
	State     string
	DisputeID string
}

func tenantOf(ctx context.Context) (string, error) {
	t := reqctx.TenantID(ctx)
	if t == "" {
		return "", errx.NewInvalid(CodeInvalidInput, "tenant is required")
	}
	return t, nil
}

// audit appends one entry for d with who and which request, taken from the context.
func (s *Service) audit(ctx context.Context, d *domain.Dispute, action string, detail map[string]any) error {
	return s.d.Audit.Append(ctx, ports.AuditEntry{
		TenantID: d.TenantID, DisputeID: d.ID, Action: action,
		Actor: reqctx.UserID(ctx), RequestID: reqctx.RequestID(ctx),
		Detail: detail, CreatedAt: s.d.Clock.Now(),
	})
}

// OpenDispute opens a dispute on an invoice. An invoice may have only one active dispute.
func (s *Service) OpenDispute(ctx context.Context, in OpenInput) (*domain.Dispute, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	var out *domain.Dispute
	err = s.d.UoW.Do(ctx, func(ctx context.Context) error {
		if in.InvoiceID != "" {
			if _, err := s.d.Repo.ActiveByInvoice(ctx, tenant, in.InvoiceID); err == nil {
				return errAlreadyOpen()
			} else if !errors.Is(err, ports.ErrNotFound) {
				return err
			}
		}
		d, err := domain.New(s.d.IDs.NewDisputeID(), tenant, in.InvoiceID, in.Reason, in.Amount,
			reqctx.UserID(ctx), s.d.Clock.Now())
		if err != nil {
			return err
		}
		if err := s.d.Repo.Save(ctx, d); err != nil {
			return err
		}
		if err := s.audit(ctx, d, ActionOpened, map[string]any{
			"invoice_id": d.InvoiceID, "reason": d.Reason,
			"amount_minor": d.Amount.Amount, "currency": d.Amount.Currency,
		}); err != nil {
			return err
		}
		if err := s.d.Events.Record(ctx, domain.NewDisputeOpened(d)); err != nil {
			return err
		}
		out = d
		return nil
	})
	if err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// mutate loads a dispute, applies change, saves it and writes the audit entry in one unit of work.
// After runs inside the unit of work too (used to record events).
func (s *Service) mutate(ctx context.Context, id, action string,
	change func(d *domain.Dispute) (map[string]any, error),
	after func(ctx context.Context, d *domain.Dispute) error) (*domain.Dispute, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	var out *domain.Dispute
	err = s.d.UoW.Do(ctx, func(ctx context.Context) error {
		d, err := s.d.Repo.Get(ctx, tenant, id)
		if err != nil {
			return err
		}
		detail, err := change(d)
		if err != nil {
			return err
		}
		if err := s.d.Repo.Save(ctx, d); err != nil {
			return err
		}
		if err := s.audit(ctx, d, action, detail); err != nil {
			return err
		}
		if after != nil {
			if err := after(ctx, d); err != nil {
				return err
			}
		}
		out = d
		return nil
	})
	if err != nil {
		return nil, mapErr(err)
	}
	return out, nil
}

// StartReview moves an open dispute to under_review.
func (s *Service) StartReview(ctx context.Context, id string) (*domain.Dispute, error) {
	return s.mutate(ctx, id, ActionReviewStarted, func(d *domain.Dispute) (map[string]any, error) {
		return map[string]any{}, d.StartReview(reqctx.UserID(ctx), s.d.Clock.Now())
	}, nil)
}

// AddNote adds a note to an unresolved dispute.
func (s *Service) AddNote(ctx context.Context, id, text string) (*domain.Dispute, error) {
	return s.mutate(ctx, id, ActionNoteAdded, func(d *domain.Dispute) (map[string]any, error) {
		noteID := s.d.IDs.NewNoteID()
		if err := d.AddNote(noteID, reqctx.UserID(ctx), text, s.d.Clock.Now()); err != nil {
			return nil, err
		}
		return map[string]any{"note_id": noteID}, nil
	}, nil)
}

// Resolve resolves an open or under-review dispute as upheld, rejected or settled.
func (s *Service) Resolve(ctx context.Context, in ResolveInput) (*domain.Dispute, error) {
	return s.mutate(ctx, in.DisputeID, ActionResolved, func(d *domain.Dispute) (map[string]any, error) {
		if err := d.Resolve(in.Outcome, in.Credit, reqctx.UserID(ctx), s.d.Clock.Now()); err != nil {
			return nil, err
		}
		detail := map[string]any{"outcome": string(d.Outcome)}
		if d.Credit != nil {
			detail["credit_minor"] = d.Credit.Amount
			detail["currency"] = d.Credit.Currency
		}
		return detail, nil
	}, func(ctx context.Context, d *domain.Dispute) error {
		ev, err := domain.NewDisputeResolved(d)
		if err != nil {
			return err
		}
		return s.d.Events.Record(ctx, ev)
	})
}

// GetDispute returns one dispute with its notes.
func (s *Service) GetDispute(ctx context.Context, id string) (*domain.Dispute, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return nil, err
	}
	d, err := s.d.Repo.Get(ctx, tenant, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return d, nil
}

// StatusOf says whether an invoice is disputed: the active dispute if there is one, otherwise the
// latest resolved one, otherwise "none".
func (s *Service) StatusOf(ctx context.Context, invoiceID string) (Status, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return Status{}, err
	}
	d, err := s.d.Repo.LatestByInvoice(ctx, tenant, invoiceID)
	if errors.Is(err, ports.ErrNotFound) {
		return Status{InvoiceID: invoiceID, State: StateNone}, nil
	}
	if err != nil {
		return Status{}, mapErr(err)
	}
	return Status{InvoiceID: invoiceID, State: string(d.State), DisputeID: d.ID}, nil
}

// Paging limits for ListDisputes.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// ListInput filters and pages the dispute list. State is the wire string and is checked here;
// the keyset comes from the decoded cursor. Limit 0 means DefaultLimit.
type ListInput struct {
	State string
	ports.Keyset
	Limit int
}

// Page is one page of disputes, newest first. HasMore means a next page exists: build the cursor
// from the last item.
type Page struct {
	Items   []*domain.Dispute
	HasMore bool
}

// ListDisputes returns a page of the tenant's disputes, newest first. An unknown state is a 400.
func (s *Service) ListDisputes(ctx context.Context, in ListInput) (Page, error) {
	tenant, err := tenantOf(ctx)
	if err != nil {
		return Page{}, err
	}
	f := ports.ListFilter{Keyset: in.Keyset}
	switch st := domain.State(in.State); st {
	case "":
	case domain.StateOpen, domain.StateUnderReview, domain.StateResolved:
		f.State = st
	default:
		return Page{}, errx.NewInvalid(CodeInvalidInput, "state must be open, under_review or resolved",
			errx.FieldError{Field: "state", Code: "invalid_value", Message: "must be open, under_review or resolved"}).WithStatus(400)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	limit = min(limit, MaxLimit)
	f.Limit = limit + 1 // one look-ahead row says whether a next page exists
	rows, err := s.d.Repo.List(ctx, tenant, f)
	if err != nil {
		return Page{}, mapErr(err)
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	return Page{Items: rows, HasMore: more}, nil
}
