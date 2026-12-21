// Package domain holds the collections service's pure rules: the reminder ladder, plans,
// reminders and the decisions a policy can return. It does no I/O, reads no clock (callers pass
// times in) and imports no platform package.
package domain

import (
	"errors"
	"fmt"
	"time"
)

// ErrUnknownStep is returned for a step number outside the ladder (steps start at 1).
var ErrUnknownStep = errors.New("collections: unknown reminder step")

// Ladder is the cadence: days[i] is how many days after the invoice became overdue that step i+1
// is sent. The default is 1, 7 and 14 days.
type Ladder struct {
	days []int
}

// DefaultLadder is the friendly reminder at 1 day overdue, firm at 7, final at 14.
func DefaultLadder() Ladder { return Ladder{days: []int{1, 7, 14}} }

// NewLadder validates a configured cadence: at least one step, every value positive, strictly
// increasing. The slice is copied.
func NewLadder(days []int) (Ladder, error) {
	if len(days) == 0 {
		return Ladder{}, errors.New("collections: ladder needs at least one step")
	}
	prev := 0
	for i, d := range days {
		if d <= prev {
			return Ladder{}, fmt.Errorf("collections: ladder day %d (step %d) must be greater than %d", d, i+1, prev)
		}
		prev = d
	}
	return Ladder{days: append([]int(nil), days...)}, nil
}

// Steps is the number of reminders on the ladder.
func (l Ladder) Steps() int { return len(l.days) }

// Days returns a copy of the days-overdue list.
func (l Ladder) Days() []int { return append([]int(nil), l.days...) }

// DueAt is when a step is due. overdueSince is the invoice's due date: step n falls days[n-1]
// calendar days after it.
func (l Ladder) DueAt(overdueSince time.Time, step int) (time.Time, error) {
	days := l.days
	if step < 1 || step > len(days) {
		return time.Time{}, fmt.Errorf("%w: %d (ladder has %d)", ErrUnknownStep, step, len(days))
	}
	return overdueSince.AddDate(0, 0, days[step-1]), nil
}
