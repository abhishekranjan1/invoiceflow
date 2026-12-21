// Package domain holds the invoice service's rules. It imports no platform package and does no
// I/O: every function is deterministic, and time is passed in by the caller.
package domain

import (
	"errors"
	"fmt"
	"math"
)

// Errors are sentinels; callers match with errors.Is. Functions wrap them with context.
var (
	ErrInvalidAmount     = errors.New("invalid amount")
	ErrInvalidCurrency   = errors.New("invalid currency")
	ErrCurrencyMismatch  = errors.New("currency mismatch")
	ErrNegativeResult    = errors.New("result would be negative")
	ErrOverflow          = errors.New("amount overflow")
	ErrNoLines           = errors.New("invoice has no lines")
	ErrInvalidLine       = errors.New("invalid invoice line")
	ErrInvalidDates      = errors.New("invalid dates")
	ErrInvalidStatus     = errors.New("invalid status")
	ErrInvalidTransition = errors.New("transition not allowed")
	ErrOverpayment       = errors.New("payment exceeds balance")
	ErrInvalidName       = errors.New("invalid name")
	ErrInvalidEmail      = errors.New("invalid email")
)

// Money is whole minor units (cents for USD) plus an ISO 4217 code. No floating point.
type Money struct {
	Amount   int64
	Currency string
}

// Validate checks the amount is not negative and the currency is three capital letters.
func (m Money) Validate() error {
	if !validCurrency(m.Currency) {
		return fmt.Errorf("%w: %q", ErrInvalidCurrency, m.Currency)
	}
	if m.Amount < 0 {
		return fmt.Errorf("%w: %d is negative", ErrInvalidAmount, m.Amount)
	}
	return nil
}

// IsZero reports whether the amount is zero.
func (m Money) IsZero() bool { return m.Amount == 0 }

// Add returns m+o. It refuses mixed currencies and overflow.
func (m Money) Add(o Money) (Money, error) {
	if err := m.pair(o); err != nil {
		return Money{}, err
	}
	if m.Amount > math.MaxInt64-o.Amount {
		return Money{}, ErrOverflow
	}
	return Money{Amount: m.Amount + o.Amount, Currency: m.Currency}, nil
}

// Sub returns m-o. It refuses mixed currencies and a negative result.
func (m Money) Sub(o Money) (Money, error) {
	if err := m.pair(o); err != nil {
		return Money{}, err
	}
	if o.Amount > m.Amount {
		return Money{}, fmt.Errorf("%w: %d - %d", ErrNegativeResult, m.Amount, o.Amount)
	}
	return Money{Amount: m.Amount - o.Amount, Currency: m.Currency}, nil
}

// Times returns m multiplied by a whole quantity, refusing overflow.
func (m Money) Times(q int64) (Money, error) {
	if q < 0 {
		return Money{}, fmt.Errorf("%w: quantity %d", ErrInvalidAmount, q)
	}
	if q != 0 && m.Amount > math.MaxInt64/q {
		return Money{}, ErrOverflow
	}
	return Money{Amount: m.Amount * q, Currency: m.Currency}, nil
}

func (m Money) pair(o Money) error {
	if err := m.Validate(); err != nil {
		return err
	}
	if err := o.Validate(); err != nil {
		return err
	}
	if m.Currency != o.Currency {
		return fmt.Errorf("%w: %s and %s", ErrCurrencyMismatch, m.Currency, o.Currency)
	}
	return nil
}

func validCurrency(c string) bool {
	if len(c) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if c[i] < 'A' || c[i] > 'Z' {
			return false
		}
	}
	return true
}
