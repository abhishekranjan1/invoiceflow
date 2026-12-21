package domain

import (
	"errors"
	"fmt"
	"time"
)

// ErrInvalidTransition is returned when a move is not allowed from the reminder's state.
var ErrInvalidTransition = errors.New("collections: invalid reminder state change")

// ReminderState is a reminder's place in its life.
type ReminderState string

const (
	ReminderScheduled  ReminderState = "scheduled"
	ReminderSending    ReminderState = "sending"
	ReminderSent       ReminderState = "sent"
	ReminderSuppressed ReminderState = "suppressed"
	ReminderFailed     ReminderState = "failed"
)

// Terminal reports whether no further move is possible.
func (s ReminderState) Terminal() bool { return s == ReminderSent || s == ReminderFailed }

// Reminder is one step of a plan.
//
// Allowed moves:
//
//	scheduled  -> sending     (MarkSending: the policy chain allowed it)
//	scheduled  -> suppressed  (Suppress)
//	scheduled  -> scheduled   (Lease takes it for a runner; Defer gives it back for a later try)
//	suppressed -> scheduled   (Resume)
//	sending    -> sent | failed (MarkSent, MarkFailed: the notification result)
//	sending    -> scheduled   (Requeue: no result ever arrived)
type Reminder struct {
	ID                string
	TenantID          string
	PlanID            string
	InvoiceID         string
	Step              int
	DueAt             time.Time
	State             ReminderState
	SuppressionReason string    // set while suppressed
	ResumeAt          time.Time // zero when nothing is scheduled to resume it
	LeaseUntil        time.Time // zero when not leased
	Attempts          int       // how many times it was deferred
}

// ReminderID is the id of a plan's reminder for a step. It is derived, so planning the same
// invoice twice produces the same rows instead of duplicates.
func ReminderID(planID string, step int) string { return fmt.Sprintf("%s_r%d", planID, step) }

func (r *Reminder) refuse(action string) error {
	return fmt.Errorf("%w: %s from %s", ErrInvalidTransition, action, r.State)
}

// Lease marks a scheduled reminder as taken by a runner until the given time.
func (r *Reminder) Lease(until time.Time) error {
	if r.State != ReminderScheduled {
		return r.refuse("lease")
	}
	r.LeaseUntil = until
	return nil
}

// Defer gives a leased reminder back to try again at retryAt (the policy chain could not decide).
func (r *Reminder) Defer(retryAt time.Time) error {
	if r.State != ReminderScheduled {
		return r.refuse("defer")
	}
	r.LeaseUntil = time.Time{}
	r.DueAt = retryAt
	r.Attempts++
	return nil
}

// MarkSending records that the send command was handed over.
func (r *Reminder) MarkSending() error {
	if r.State != ReminderScheduled {
		return r.refuse("send")
	}
	r.State = ReminderSending
	r.LeaseUntil = time.Time{}
	return nil
}

// Suppress parks the reminder with a reason. resumeAt may be zero.
func (r *Reminder) Suppress(reason string, resumeAt time.Time) error {
	if reason == "" {
		return errors.New("collections: a suppressed reminder needs a reason")
	}
	if r.State != ReminderScheduled {
		return r.refuse("suppress")
	}
	r.State = ReminderSuppressed
	r.SuppressionReason = reason
	r.ResumeAt = resumeAt
	r.LeaseUntil = time.Time{}
	return nil
}

// Resume puts a suppressed reminder back on the schedule at dueAt and clears the reason.
func (r *Reminder) Resume(dueAt time.Time) error {
	if r.State != ReminderSuppressed {
		return r.refuse("resume")
	}
	r.State = ReminderScheduled
	r.SuppressionReason = ""
	r.ResumeAt = time.Time{}
	r.DueAt = dueAt
	return nil
}

// MarkSent records a delivered result.
func (r *Reminder) MarkSent() error {
	if r.State != ReminderSending {
		return r.refuse("mark sent")
	}
	r.State = ReminderSent
	return nil
}

// MarkFailed records a failed result.
func (r *Reminder) MarkFailed() error {
	if r.State != ReminderSending {
		return r.refuse("mark failed")
	}
	r.State = ReminderFailed
	return nil
}

// Requeue returns a reminder whose send never got a result to the schedule.
func (r *Reminder) Requeue(dueAt time.Time) error {
	if r.State != ReminderSending {
		return r.refuse("requeue")
	}
	r.State = ReminderScheduled
	r.DueAt = dueAt
	return nil
}
