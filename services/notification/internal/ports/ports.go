// Package ports declares what the notification use cases need from the outside world.
package ports

import (
	"context"
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/domain"
)

// Delivery statuses, matching the deliveries.status check in the migration.
const (
	StatusSent   = "sent"
	StatusFailed = "failed"
)

// Delivery is one reminder attempt that reached a final outcome (table deliveries).
// Only the masked recipient is kept, never the full address.
type Delivery struct {
	ID              string
	TenantID        string
	CommandID       string
	InvoiceID       string
	Step            int
	RecipientMasked string
	Status          string
	Error           string // empty when sent
	SentAt          *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int
}

// ReminderDelivered is the payload of the reminder.delivered event.
type ReminderDelivered struct {
	CommandID   string    `json:"command_id"`
	InvoiceID   string    `json:"invoice_id"`
	Step        int       `json:"step"`
	DeliveredAt time.Time `json:"delivered_at"`
}

// ReminderFailed is the payload of the reminder.failed event.
type ReminderFailed struct {
	CommandID string `json:"command_id"`
	InvoiceID string `json:"invoice_id"`
	Step      int    `json:"step"`
	Reason    string `json:"reason"`
	Retryable bool   `json:"retryable"`
}

// Mailer sends one rendered message to one address.
type Mailer interface {
	Send(ctx context.Context, msg domain.Message, to string) error
}

// DeliveryRepo stores delivery rows. Calls made inside UnitOfWork.Do join its transaction.
type DeliveryRepo interface {
	Insert(ctx context.Context, d Delivery) error
}

// ProcessedStore is the idempotency guard on command ids.
type ProcessedStore interface {
	// Seen reports whether the command was already handled.
	Seen(ctx context.Context, commandID string) (bool, error)
	// Mark records the command as handled.
	Mark(ctx context.Context, commandID string) error
}

// EventRecorder writes result events (to the outbox) in the current transaction.
type EventRecorder interface {
	RecordDelivered(ctx context.Context, e ReminderDelivered) error
	RecordFailed(ctx context.Context, e ReminderFailed) error
}

// UnitOfWork runs fn in one transaction: all repo, store and recorder calls made with the
// context passed to fn commit together or not at all.
type UnitOfWork interface {
	Do(ctx context.Context, fn func(ctx context.Context) error) error
}
