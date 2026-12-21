package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventschema"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
)

// Subjects, durable names and schemas of the notification results.
const (
	SubjectDelivered = "notification.reminder.delivered"
	SubjectFailed    = "notification.reminder.failed"
	DurableDelivered = "collections-delivered"
	DurableFailed    = "collections-failed"
	InboxConsumer    = "collections"

	DefaultTenant = "default"
	DefaultUser   = "collections-service"
)

// ResultHandler is the use case the consumer calls; *app.Service implements it.
type ResultHandler interface {
	HandleResult(ctx context.Context, res app.ReminderResult) error
}

// Consumer applies reminder.delivered and reminder.failed events.
type Consumer struct {
	svc   ResultHandler
	inbox inbox.Store
}

// NewConsumer returns a Consumer. The inbox store makes each event count once.
func NewConsumer(svc ResultHandler, store inbox.Store) *Consumer {
	return &Consumer{svc: svc, inbox: store}
}

// Subscribe registers the two durable subscriptions on sub.
func (c *Consumer) Subscribe(ctx context.Context, sub eventbus.Subscriber) error {
	if err := sub.Subscribe(ctx, SubjectDelivered, DurableDelivered,
		inbox.Once(c.inbox, InboxConsumer, c.handle("reminder.delivered.v1", true))); err != nil {
		return err
	}
	return sub.Subscribe(ctx, SubjectFailed, DurableFailed,
		inbox.Once(c.inbox, InboxConsumer, c.handle("reminder.failed.v1", false)))
}

type resultPayload struct {
	CommandID string `json:"command_id"`
}

func (c *Consumer) handle(schema string, delivered bool) eventbus.Handler {
	return func(ctx context.Context, env eventbus.Envelope) error {
		if err := eventschema.Validate(schema, env.Data); err != nil {
			return fmt.Errorf("%w: %w", eventbus.ErrTerminal, err)
		}
		var p resultPayload
		if err := json.Unmarshal(env.Data, &p); err != nil {
			return fmt.Errorf("%w: %w", eventbus.ErrTerminal, err)
		}
		id, err := ReminderIDFromCommand(p.CommandID)
		if err != nil {
			return fmt.Errorf("%w: %w", eventbus.ErrTerminal, err)
		}
		if reqctx.TenantID(ctx) == "" {
			ctx = reqctx.WithTenantID(ctx, DefaultTenant)
		}
		if reqctx.UserID(ctx) == "" {
			ctx = reqctx.WithUserID(ctx, DefaultUser)
		}
		err = c.svc.HandleResult(ctx, app.ReminderResult{ReminderID: id, Delivered: delivered})
		if errx.KindOf(err) == errx.KindNotFound && err != nil {
			return fmt.Errorf("%w: %w", eventbus.ErrTerminal, err)
		}
		return err
	}
}

// ReminderIDFromCommand strips the "_a<N>" attempt suffix that app.CommandID adds.
func ReminderIDFromCommand(commandID string) (string, error) {
	i := strings.LastIndex(commandID, "_a")
	if i <= 0 || i+2 >= len(commandID) {
		return "", errors.New("events: command id has no attempt suffix: " + commandID)
	}
	n := commandID[i+2:]
	if _, err := strconv.ParseUint(n, 10, 32); err != nil {
		return "", errors.New("events: command id has a bad attempt suffix: " + commandID)
	}
	return commandID[:i], nil
}
