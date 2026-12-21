// Package domain holds the dispute rules. It imports no platform package and does no I/O:
// failures are plain sentinel errors that the app layer maps to errx values.
package domain

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

// State is where a dispute is in its life: open, then under_review, then resolved.
type State string

const (
	StateOpen        State = "open"
	StateUnderReview State = "under_review"
	StateResolved    State = "resolved"
)

// Outcome is how a resolved dispute ended.
type Outcome string

const (
	OutcomeUpheld   Outcome = "upheld"   // customer is right
	OutcomeRejected Outcome = "rejected" // invoice stands
	OutcomeSettled  Outcome = "settled"  // partial credit
)

// Sentinel errors. Callers match them with errors.Is.
var (
	ErrIDRequired          = errors.New("dispute id is required")
	ErrInvoiceRequired     = errors.New("invoice id is required")
	ErrReasonRequired      = errors.New("reason is required")
	ErrActorRequired       = errors.New("acting user is required")
	ErrAmountInvalid       = errors.New("amount must be positive minor units with a three letter upper case currency")
	ErrNoteEmpty           = errors.New("note text is required")
	ErrInvalidTransition   = errors.New("step not allowed from the current state")
	ErrAlreadyResolved     = errors.New("dispute is already resolved")
	ErrNotResolved         = errors.New("dispute is not resolved")
	ErrOutcomeInvalid      = errors.New("outcome must be upheld, rejected or settled")
	ErrCreditRequired      = errors.New("a settled dispute needs a credit")
	ErrCreditNotAllowed    = errors.New("only a settled dispute carries a credit")
	ErrCreditInvalid       = errors.New("credit must be positive minor units")
	ErrCurrencyMismatch    = errors.New("credit currency differs from the disputed amount")
	ErrCreditExceedsAmount = errors.New("credit is larger than the disputed amount")
)

var currencyRE = regexp.MustCompile(`^[A-Z]{3}$`)

// Money is whole minor units plus an ISO 4217 code; never floating point.
type Money struct {
	Amount   int64
	Currency string
}

// Note is one comment on a dispute.
type Note struct {
	ID        string
	Author    string
	Text      string
	CreatedAt time.Time
}

// Dispute is the aggregate. Change it only through its methods so the rules hold.
type Dispute struct {
	ID         string
	TenantID   string
	InvoiceID  string
	Reason     string
	Amount     Money
	State      State
	Outcome    Outcome // empty until resolved
	Credit     *Money  // set only for settled
	Notes      []Note
	OpenedBy   string
	ResolvedBy string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	ResolvedAt *time.Time
	Version    int // optimistic locking; managed by the repository
}

// New opens a dispute. The caller supplies the id and the time so the domain stays pure.
func New(id, tenantID, invoiceID, reason string, amount Money, openedBy string, now time.Time) (*Dispute, error) {
	switch {
	case id == "":
		return nil, ErrIDRequired
	case invoiceID == "":
		return nil, ErrInvoiceRequired
	case strings.TrimSpace(reason) == "":
		return nil, ErrReasonRequired
	case amount.Amount <= 0 || !currencyRE.MatchString(amount.Currency):
		return nil, ErrAmountInvalid
	case openedBy == "":
		return nil, ErrActorRequired
	}
	return &Dispute{
		ID: id, TenantID: tenantID, InvoiceID: invoiceID, Reason: strings.TrimSpace(reason),
		Amount: amount, State: StateOpen, Notes: []Note{}, OpenedBy: openedBy,
		CreatedAt: now, UpdatedAt: now, Version: 1,
	}, nil
}

// IsActive is true until the dispute is resolved; an invoice may have at most one active dispute.
func (d *Dispute) IsActive() bool { return d.State != StateResolved }

// StartReview moves an open dispute to under_review.
func (d *Dispute) StartReview(by string, now time.Time) error {
	if by == "" {
		return ErrActorRequired
	}
	if d.State == StateResolved {
		return ErrAlreadyResolved
	}
	if d.State != StateOpen {
		return ErrInvalidTransition
	}
	d.State = StateUnderReview
	d.UpdatedAt = now
	return nil
}

// AddNote appends a note to an unresolved dispute.
func (d *Dispute) AddNote(id, author, text string, now time.Time) error {
	if author == "" {
		return ErrActorRequired
	}
	if strings.TrimSpace(text) == "" {
		return ErrNoteEmpty
	}
	if d.State == StateResolved {
		return ErrAlreadyResolved
	}
	d.Notes = append(d.Notes, Note{ID: id, Author: author, Text: strings.TrimSpace(text), CreatedAt: now})
	d.UpdatedAt = now
	return nil
}

// Resolve ends a dispute that is open or under review. A settled outcome needs a credit that is positive,
// in the disputed currency and not larger than the disputed amount; other outcomes take none.
// A failed Resolve leaves the dispute unchanged.
func (d *Dispute) Resolve(outcome Outcome, credit *Money, by string, now time.Time) error {
	if d.State == StateResolved {
		return ErrAlreadyResolved
	}
	if by == "" {
		return ErrActorRequired
	}
	switch outcome {
	case OutcomeUpheld, OutcomeRejected:
		if credit != nil {
			return ErrCreditNotAllowed
		}
	case OutcomeSettled:
		if credit == nil {
			return ErrCreditRequired
		}
		if credit.Amount <= 0 {
			return ErrCreditInvalid
		}
		if credit.Currency != d.Amount.Currency {
			return ErrCurrencyMismatch
		}
		if credit.Amount > d.Amount.Amount {
			return ErrCreditExceedsAmount
		}
	default:
		return ErrOutcomeInvalid
	}
	d.State = StateResolved
	d.Outcome = outcome
	d.Credit = nil
	if credit != nil {
		c := *credit
		d.Credit = &c
	}
	d.ResolvedBy = by
	t := now
	d.ResolvedAt = &t
	d.UpdatedAt = now
	return nil
}
