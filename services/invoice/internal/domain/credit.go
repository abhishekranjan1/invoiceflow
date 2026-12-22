package domain

import (
	"fmt"
	"time"
)

// Credit is money taken off an invoice because a dispute was upheld or settled. It is linked to
// the dispute, which makes it idempotent: one credit per dispute per invoice.
type Credit struct {
	ID        string
	DisputeID string
	Amount    Money
	Outcome   string // the dispute outcome that caused it: upheld or settled
	CreatedAt time.Time
}

// Credited is the sum of the recorded credits.
func (i *Invoice) Credited() Money {
	sum := Money{Currency: i.Currency}
	for _, c := range i.Credits {
		if t, err := sum.Add(c.Amount); err == nil {
			sum = t
		}
	}
	return sum
}

// ApplyCredit credits the invoice for a dispute. It returns applied=false and no error when
// there is nothing to do: the invoice is draft or void, the balance is already zero, or this
// dispute was credited before. An amount above the balance is cut to the balance (the clamped
// amount is what is recorded). A refused credit changes nothing.
func (i *Invoice) ApplyCredit(id, disputeID, outcome string, m Money, at time.Time) (Credit, bool, error) {
	if disputeID == "" {
		return Credit{}, false, fmt.Errorf("%w: a credit needs a dispute id", ErrInvalidAmount)
	}
	if err := m.Validate(); err != nil {
		return Credit{}, false, err
	}
	if m.Currency != i.Currency {
		return Credit{}, false, fmt.Errorf("%w: %s credit on a %s invoice", ErrCurrencyMismatch, m.Currency, i.Currency)
	}
	if m.IsZero() {
		return Credit{}, false, fmt.Errorf("%w: credit must be above zero", ErrInvalidAmount)
	}
	for _, c := range i.Credits {
		if c.DisputeID == disputeID {
			return Credit{}, false, nil
		}
	}
	if i.Status != StatusOpen && i.Status != StatusPartiallyPaid {
		return Credit{}, false, nil
	}
	balance := i.Balance()
	if balance.IsZero() {
		return Credit{}, false, nil
	}
	if m.Amount > balance.Amount {
		m.Amount = balance.Amount
	}
	c := Credit{ID: id, DisputeID: disputeID, Amount: m, Outcome: outcome, CreatedAt: at}
	i.Credits = append(i.Credits, c)
	if m.Amount == balance.Amount {
		i.Status = StatusPaid
	} else {
		i.Status = StatusPartiallyPaid
	}
	return c, true, nil
}
