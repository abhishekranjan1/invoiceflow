package postgres

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/ports"
)

const (
	pgUniqueViolation = "23505"
	activeIndexName   = "one_active_dispute_per_invoice"
)

// toDisputeRow maps a domain dispute to its storage row. The table keeps one currency per
// dispute, so a credit in another currency is refused here rather than stored wrongly.
func toDisputeRow(d *domain.Dispute) (disputeRow, error) {
	if d.Version < 0 || d.Version > math.MaxInt32 {
		return disputeRow{}, fmt.Errorf("dispute %s: version %d does not fit the database column", d.ID, d.Version)
	}
	r := disputeRow{
		ID: d.ID, TenantID: d.TenantID, InvoiceID: d.InvoiceID, Reason: d.Reason,
		AmountMinor: d.Amount.Amount, Currency: d.Amount.Currency, State: string(d.State),
		Outcome: string(d.Outcome), OpenedBy: d.OpenedBy, ResolvedBy: d.ResolvedBy,
		CreatedAt: d.CreatedAt.UTC(), UpdatedAt: d.UpdatedAt.UTC(), Version: int32(d.Version), // #nosec G115 -- range checked above
	}
	if d.Credit != nil {
		if d.Credit.Currency != d.Amount.Currency {
			return disputeRow{}, fmt.Errorf("postgres: credit currency %q differs from dispute currency %q", d.Credit.Currency, d.Amount.Currency)
		}
		c := d.Credit.Amount
		r.CreditMinor = &c
	}
	if d.ResolvedAt != nil {
		t := d.ResolvedAt.UTC()
		r.ResolvedAt = &t
	}
	return r, nil
}

func toNoteRow(tenantID, disputeID string, n domain.Note) noteRow {
	return noteRow{ID: n.ID, TenantID: tenantID, DisputeID: disputeID, Author: n.Author, Text: n.Text, CreatedAt: n.CreatedAt.UTC()}
}

// toDispute maps rows back to the aggregate. Notes is never nil.
func toDispute(r disputeRow, notes []noteRow) *domain.Dispute {
	d := &domain.Dispute{
		ID: r.ID, TenantID: r.TenantID, InvoiceID: r.InvoiceID, Reason: r.Reason,
		Amount: domain.Money{Amount: r.AmountMinor, Currency: r.Currency},
		State:  domain.State(r.State), Outcome: domain.Outcome(r.Outcome),
		Notes: make([]domain.Note, 0, len(notes)), OpenedBy: r.OpenedBy, ResolvedBy: r.ResolvedBy,
		CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC(), Version: int(r.Version),
	}
	if r.CreditMinor != nil {
		d.Credit = &domain.Money{Amount: *r.CreditMinor, Currency: r.Currency}
	}
	if r.ResolvedAt != nil {
		t := r.ResolvedAt.UTC()
		d.ResolvedAt = &t
	}
	for _, n := range notes {
		d.Notes = append(d.Notes, domain.Note{ID: n.ID, Author: n.Author, Text: n.Text, CreatedAt: n.CreatedAt.UTC()})
	}
	return d
}

// detailJSON renders an audit detail as JSON text; no detail is the empty object.
func detailJSON(detail map[string]any) (string, error) {
	if len(detail) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(detail)
	if err != nil {
		return "", fmt.Errorf("postgres: audit detail: %w", err)
	}
	return string(b), nil
}

// mapWriteError turns the unique violation of the one-active-dispute index into
// ports.ErrActiveExists. Any other error passes through unchanged.
func mapWriteError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == pgUniqueViolation && pg.ConstraintName == activeIndexName {
		return ports.ErrActiveExists
	}
	return err
}
