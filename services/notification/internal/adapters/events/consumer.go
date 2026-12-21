// Package events connects the notification use cases to the event bus: a consumer for the
// send-reminder command and a recorder for the result events.
package events

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventschema"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/app"
)

const (
	// CommandSubject is where Collections sends the send-reminder command.
	CommandSubject = "collections.reminder.send"
	// Durable is this service's consumer name; it is also the inbox consumer key.
	Durable = "notification"
	// CommandSchema is the eventschema type of the command payload.
	CommandSchema = "send-reminder.v1"

	// DefaultTenant and ServiceUser are used when the envelope carries no principal.
	DefaultTenant = "default"
	ServiceUser   = "notification-service"
)

// ReminderHandler is the use case the consumer drives (*app.Service implements it).
type ReminderHandler interface {
	HandleSendReminder(ctx context.Context, cmd app.SendReminder) error
}

// NewHandler returns the bus handler for the command: it validates the payload (a bad one
// is terminal, so it goes straight to the dead letters), restores the trace context, sets the
// tenant and user, and calls the use case.
func NewHandler(h ReminderHandler) eventbus.Handler {
	return func(ctx context.Context, env eventbus.Envelope) error {
		if err := eventschema.Validate(CommandSchema, env.Data); err != nil {
			return fmt.Errorf("%w: %w", eventbus.ErrTerminal, err)
		}
		var cmd app.SendReminder
		if err := json.Unmarshal(env.Data, &cmd); err != nil {
			return fmt.Errorf("%w: %w", eventbus.ErrTerminal, errx.NewInvalid("event.invalid_payload", "send-reminder payload cannot be decoded").WithCause(err))
		}
		ctx = eventbus.Context(ctx, env)
		if reqctx.TenantID(ctx) == "" {
			ctx = reqctx.WithTenantID(ctx, DefaultTenant)
		}
		if reqctx.UserID(ctx) == "" {
			ctx = reqctx.WithUserID(ctx, ServiceUser)
		}
		return h.HandleSendReminder(ctx, cmd)
	}
}

// Subscribe starts the durable consumer on sub. The inbox makes a redelivered envelope a
// no-op (the use case also guards on the command id, for the same command in a new envelope).
func Subscribe(ctx context.Context, sub eventbus.Subscriber, seen inbox.Store, h ReminderHandler) error {
	return sub.Subscribe(ctx, CommandSubject, Durable, inbox.Once(seen, Durable, NewHandler(h)))
}
