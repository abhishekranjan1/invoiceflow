package policy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
)

// BusinessHours is the window in which reminders may go out: from StartHour (inclusive) to
// EndHour (exclusive, 24 means midnight) on the listed weekdays, in the named time zone.
type BusinessHours struct {
	StartHour int
	EndHour   int
	Weekdays  []time.Weekday
	TimeZone  string // an IANA name such as "UTC" or "Europe/London"
}

// DefaultBusinessHours is 09:00 to 17:00, Monday to Friday, UTC.
func DefaultBusinessHours() BusinessHours {
	return BusinessHours{
		StartHour: 9, EndHour: 17, TimeZone: "UTC",
		Weekdays: []time.Weekday{time.Monday, time.Tuesday, time.Wednesday, time.Thursday, time.Friday},
	}
}

// Validate reports why the settings cannot define a window.
func (h BusinessHours) Validate() error {
	_, err := h.location()
	return err
}

func (h BusinessHours) location() (*time.Location, error) {
	if h.StartHour < 0 || h.StartHour > 23 || h.EndHour < 1 || h.EndHour > 24 || h.StartHour >= h.EndHour {
		return nil, fmt.Errorf("business hours: need 0 <= start < end <= 24, got %d and %d", h.StartHour, h.EndHour)
	}
	if len(h.Weekdays) == 0 {
		return nil, errors.New("business hours: at least one weekday is needed")
	}
	for _, d := range h.Weekdays {
		if d < time.Sunday || d > time.Saturday {
			return nil, fmt.Errorf("business hours: unknown weekday %d", int(d))
		}
	}
	loc, err := time.LoadLocation(h.TimeZone)
	if err != nil {
		return nil, fmt.Errorf("business hours: time zone %q: %w", h.TimeZone, err)
	}
	return loc, nil
}

func (h BusinessHours) allowsDay(d time.Weekday) bool {
	for _, w := range h.Weekdays {
		if w == d {
			return true
		}
	}
	return false
}

// BusinessHoursPolicy holds reminders back outside the window.
type BusinessHoursPolicy struct {
	clock Clock
	hours BusinessHours
}

// NewBusinessHoursPolicy builds the policy. Settings are checked on use: invalid settings make
// Evaluate return an error (so the chain defers), never an allow. Call Validate at start-up to
// fail early.
func NewBusinessHoursPolicy(clock Clock, hours BusinessHours) *BusinessHoursPolicy {
	return &BusinessHoursPolicy{clock: clock, hours: hours}
}

// Evaluate allows inside the window. Outside it, it suppresses with ReasonOutsideBusinessHours and
// a ResumeAt at the next window start. The time comes only from the clock.
func (p *BusinessHoursPolicy) Evaluate(_ context.Context, _ domain.Reminder) (domain.Decision, error) {
	loc, err := p.hours.location()
	if err != nil {
		return nil, err
	}
	now := p.clock.Now().In(loc)
	// Day 0 is today; a window start later today or on any of the next 7 days is found.
	for offset := 0; offset <= 7; offset++ {
		day := now.AddDate(0, 0, offset)
		if !p.hours.allowsDay(day.Weekday()) {
			continue
		}
		y, m, d := day.Date()
		start := time.Date(y, m, d, p.hours.StartHour, 0, 0, 0, loc)
		end := time.Date(y, m, d, p.hours.EndHour, 0, 0, 0, loc)
		if offset == 0 && !now.Before(start) && now.Before(end) {
			return domain.Allow{}, nil
		}
		if now.Before(start) {
			return domain.Suppress{Reason: domain.ReasonOutsideBusinessHours, ResumeAt: start.UTC()}, nil
		}
	}
	return nil, errors.New("business hours: no window found in the next week")
}
