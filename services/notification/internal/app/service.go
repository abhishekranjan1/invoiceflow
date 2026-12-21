// Package app holds the notification use cases.
package app

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
	"github.com/oklog/ulid/v2"
)

// Money is whole minor units plus an ISO 4217 currency.
type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

// SendReminder is the send-reminder command.
type SendReminder struct {
	CommandID     string `json:"command_id"`
	InvoiceID     string `json:"invoice_id"`
	InvoiceNumber string `json:"invoice_number"`
	CustomerID    string `json:"customer_id"`
	CustomerName  string `json:"customer_name"`
	CustomerEmail string `json:"customer_email"`
	Step          int    `json:"step"`
	AmountDue     Money  `json:"amount_due"`
	DueDate       string `json:"due_date"` // YYYY-MM-DD
	DaysOverdue   int    `json:"days_overdue"`
}

// Service is the notification use case set.
type Service struct {
	mailer     ports.Mailer
	deliveries ports.DeliveryRepo
	processed  ports.ProcessedStore
	events     ports.EventRecorder
	uow        ports.UnitOfWork
	clock      clock.Clock
	newID      func() string
	log        *slog.Logger
}

// Deps are the Service's collaborators. NewID and Log are optional.
type Deps struct {
	Mailer     ports.Mailer
	Deliveries ports.DeliveryRepo
	Processed  ports.ProcessedStore
	Events     ports.EventRecorder
	UnitOfWork ports.UnitOfWork
	Clock      clock.Clock
	NewID      func() string
	Log        *slog.Logger
}

// NewService wires a Service.
func NewService(d Deps) *Service {
	s := &Service{
		mailer: d.Mailer, deliveries: d.Deliveries, processed: d.Processed, events: d.Events,
		uow: d.UnitOfWork, clock: d.Clock, newID: d.NewID, log: d.Log,
	}
	if s.newID == nil {
		s.newID = func() string { return "dlv_" + ulid.Make().String() }
	}
	if s.log == nil {
		s.log = slog.Default()
	}
	if s.clock == nil {
		s.clock = clock.System{}
	}
	return s
}

// HandleSendReminder renders and sends one reminder, records the delivery and the result
// event, all in one transaction. A command seen before is a no-op, so a redelivered command
// never sends twice. A send failure is recorded as a failed result (retryable as errx says)
// and the command is still marked handled; the sender decides whether to issue a new one.
func (s *Service) HandleSendReminder(ctx context.Context, cmd SendReminder) error {
	if cmd.CommandID == "" {
		return errx.NewInvalid("notification.command_id_required", "command_id is required")
	}
	return s.uow.Do(ctx, func(ctx context.Context) error {
		alreadyProcessed, err := s.processed.Seen(ctx, cmd.CommandID)
		if err != nil {
			return fmt.Errorf("check processed command: %w", err)
		}
		if alreadyProcessed {
			s.log.InfoContext(ctx, "send-reminder already processed", "command_id", cmd.CommandID)
			return nil
		}

		now := s.clock.Now()
		masked := maskEmail(cmd.CustomerEmail)
		d := ports.Delivery{
			ID: s.newID(), TenantID: reqctx.TenantID(ctx), CommandID: cmd.CommandID,
			InvoiceID: cmd.InvoiceID, Step: cmd.Step, RecipientMasked: masked,
			CreatedAt: now, UpdatedAt: now, Version: 1,
		}

		sendErr := s.send(ctx, cmd)
		if sendErr == nil {
			d.Status, d.SentAt = ports.StatusSent, &now
			if err := s.deliveries.Insert(ctx, d); err != nil {
				return fmt.Errorf("record delivery: %w", err)
			}
			if err := s.events.RecordDelivered(ctx, ports.ReminderDelivered{
				CommandID: cmd.CommandID, InvoiceID: cmd.InvoiceID, Step: cmd.Step, DeliveredAt: now,
			}); err != nil {
				return fmt.Errorf("record delivered event: %w", err)
			}
			s.log.InfoContext(ctx, "reminder sent", "command_id", cmd.CommandID, "to", masked)
		} else {
			retryable := errx.IsRetryable(sendErr)
			d.Status, d.Error = ports.StatusFailed, sendErr.Error()
			if err := s.deliveries.Insert(ctx, d); err != nil {
				return fmt.Errorf("record delivery: %w", err)
			}
			if err := s.events.RecordFailed(ctx, ports.ReminderFailed{
				CommandID: cmd.CommandID, InvoiceID: cmd.InvoiceID, Step: cmd.Step,
				Reason: sendErr.Error(), Retryable: retryable,
			}); err != nil {
				return fmt.Errorf("record failed event: %w", err)
			}
			s.log.WarnContext(ctx, "reminder failed", "command_id", cmd.CommandID, "to", masked, "retryable", retryable)
		}
		if err := s.processed.Mark(ctx, cmd.CommandID); err != nil {
			return fmt.Errorf("mark command processed: %w", err)
		}
		return nil
	})
}

// send renders the message for the step and mails it. Render errors count as failed sends
// (not retryable: the same command would render the same way).
func (s *Service) send(ctx context.Context, cmd SendReminder) error {
	msg, err := domain.Render(cmd.Step, domain.Data{
		Number:       cmd.InvoiceNumber,
		CustomerName: cmd.CustomerName,
		Amount:       domain.FormatAmount(cmd.AmountDue.Amount, cmd.AmountDue.Currency),
		DueDate:      cmd.DueDate,
		DaysOverdue:  cmd.DaysOverdue,
	})
	if err != nil {
		return err
	}
	return s.mailer.Send(ctx, msg, cmd.CustomerEmail)
}

// maskEmail keeps the first letter and the domain: "alice@example.com" -> "a***@example.com".
// pkg/platform/logx did not exist when this was written; swap to logx.MaskEmail when it does.
func maskEmail(email string) string {
	at := strings.LastIndex(email, "@")
	if at <= 0 {
		return "***"
	}
	return email[:1] + "***" + email[at:]
}
