package domain

import "time"

// Reasons a reminder is suppressed or deferred. They are stable strings: they are stored on the
// reminder, shown by the API and used as a metric label.
const (
	ReasonInvoiceSettled       = "invoice_settled"
	ReasonInvoiceDisputed      = "invoice_disputed"
	ReasonOutsideBusinessHours = "outside_business_hours"
	ReasonPolicyError          = "policy_error"
	// ReasonSuperseded marks a lower step that was due in the same run as a higher step of its
	// plan: only the highest goes out, so a late-planned invoice gets one reminder, not a burst.
	ReasonSuperseded = "superseded"
)

// DecisionKind names the three outcomes of evaluating a reminder.
type DecisionKind string

const (
	KindAllow    DecisionKind = "allow"
	KindSuppress DecisionKind = "suppress"
	KindDefer    DecisionKind = "defer"
)

// Decision is the outcome of a policy. It is a closed set: Allow, Suppress or Defer. Nothing
// outside this package can add a fourth, so the runner's switch over them stays complete.
type Decision interface {
	Kind() DecisionKind
	isDecision()
}

// Allow means send the reminder.
type Allow struct{}

// Suppress means do not send: the reminder is parked with a reason. ResumeAt, when not zero, is
// when to try again; when zero the reminder waits until something re-evaluates it.
type Suppress struct {
	Reason   string
	ResumeAt time.Time
}

// Defer means "could not decide": the reminder is not sent and is retried later. Used when a
// policy fails, so an error never turns into a send.
type Defer struct {
	Reason string
}

func (Allow) Kind() DecisionKind    { return KindAllow }
func (Suppress) Kind() DecisionKind { return KindSuppress }
func (Defer) Kind() DecisionKind    { return KindDefer }
func (Allow) isDecision()           {}
func (Suppress) isDecision()        {}
func (Defer) isDecision()           {}

// IsAllow reports whether d is Allow. A nil decision is not an allow.
func IsAllow(d Decision) bool {
	_, ok := d.(Allow)
	return ok
}
