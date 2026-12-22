# collections service

Decides which overdue invoices are reminded and when. It plans a reminder at 1, 7 and 14 days
overdue (configurable) for each invoice still owed, finds the ones that are due, leases them so two
replicas never send the same one, runs each through the **policy chain**, and sends approved ones to
the notification service as `send-reminder` commands. See `docs/DESIGN.md` section 7.3.

## Layout

| Package | What it holds |
|---|---|
| `internal/domain` | Ladder, plan, reminder and its allowed state moves, and `Decision`. Pure: no I/O, no clock, no platform imports. |
| `internal/policy` | `ReminderPolicy`, the `Chain`, and the `InvoiceLookup` port. No I/O of its own. |

## The policy seam

Every due reminder is judged by one question, asked **at send time**: *should this go out now?*
The answer is a `domain.Decision`:

- `Allow{}`: send it.
- `Suppress{Reason, ResumeAt}`: do not send; park it with a reason (shown by the API, used as a
  metric label). `ResumeAt` is when to try again; zero means "wait until something re-evaluates it".
- `Defer{Reason}`: could not decide; do not send; retry later.

A policy is one type with one method (`internal/policy/policy.go`):

```go
type ReminderPolicy interface {
    Evaluate(ctx context.Context, r domain.Reminder) (domain.Decision, error)
}
```

`policy.Chain` runs its policies **in the order given** and returns the first decision that is not
`Allow`; later policies do not run. If every policy allows, the chain allows. A chain is itself a
`ReminderPolicy`, so chains nest.

**Errors never become sends.** When a policy returns an error (or no decision), the chain stops and
returns `Defer{Reason: domain.ReasonPolicyError}`. Use `Chain.ObserveErrors` to log and count the
cause; the decision does not depend on it.

### Where the chain is built

In **one place**: the constructor that wires the service (the baseline chain, next to the baseline
policies; the file is fixed when the baseline policies and the service wiring land). The runner receives a `ReminderPolicy` and never names a concrete
policy, so it does not change when a policy is added.

```go
chain := policy.NewChain(
    NewInvoiceStillOwedPolicy(lookup),
    NewDisputePolicy(disputes, clock, recheck),
    NewBusinessHoursPolicy(clock, hours),
    // new policies go here, one line each
).ObserveErrors(logAndCount)
```

### How to add a policy: one file plus one line

1. Write a new file in `internal/policy/` with a type that implements `ReminderPolicy`. If it needs
   data from another service, define a small port (an interface) in that file and take it in the
   constructor; do not import a client package.
2. Add one line to the chain constructor above. Order matters: put cheap, local checks before ones
   that call another service.

Rules for a policy:

- Return `Allow{}` when it has no objection, so the next policy runs.
- Return `Suppress` for a business reason (use a new `Reason...` constant in `internal/domain/decision.go`
  and, when known, a `ResumeAt`).
- Return an error when it cannot decide (a lookup failed). Do not guess `Allow`.
- Read the time only from the `policy.Clock` it is given (`Now() time.Time`), never `time.Now()`.

### Why at send time

Policies run when the reminder is about to be sent, not when it is planned. A reminder queued days
ago is therefore judged by today's facts: a rule added later (or a state that changed since, such as
a payment) covers reminders that were already waiting in the queue.

## Ports

`policy.InvoiceLookup` is the only way this service learns about invoices (`Get`, `ListOverdue`). Its
adapter is an HTTP client for the invoice service; this service never reads another service's
database.
