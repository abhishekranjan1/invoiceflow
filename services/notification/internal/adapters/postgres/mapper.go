// Package postgres stores notification deliveries and processed commands in Postgres.
package postgres

import (
	"time"

	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
)

// DefaultTenant is the tenant used when neither the delivery nor the context names one.
const DefaultTenant = "default"

// DeliveryRow is the storage shape of one deliveries row (nullable columns are pointers).
type DeliveryRow struct {
	ID              string
	TenantID        string
	CommandID       string
	InvoiceID       string
	Step            int
	RecipientMasked string
	Status          string
	Error           *string
	SentAt          *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
	Version         int
}

// ToRow maps a delivery to its row. An empty error is stored as NULL.
func ToRow(d ports.Delivery, tenantID string) DeliveryRow {
	r := DeliveryRow{
		ID: d.ID, TenantID: tenantID, CommandID: d.CommandID, InvoiceID: d.InvoiceID,
		Step: d.Step, RecipientMasked: d.RecipientMasked, Status: d.Status,
		SentAt: d.SentAt, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, Version: d.Version,
	}
	if d.Error != "" {
		e := d.Error
		r.Error = &e
	}
	return r
}

// FromRow maps a row back to a delivery. A NULL error becomes "".
func FromRow(r DeliveryRow) ports.Delivery {
	d := ports.Delivery{
		ID: r.ID, TenantID: r.TenantID, CommandID: r.CommandID, InvoiceID: r.InvoiceID,
		Step: r.Step, RecipientMasked: r.RecipientMasked, Status: string(r.Status),
		SentAt: r.SentAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, Version: r.Version,
	}
	if r.Error != nil {
		d.Error = *r.Error
	}
	return d
}
