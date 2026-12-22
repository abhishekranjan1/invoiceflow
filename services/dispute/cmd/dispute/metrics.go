package main

import (
	"context"
	"log/slog"
	"time"
)

// MetricDisputesOpen is the gauge behind the business dashboard's open-disputes panel.
const MetricDisputesOpen = "invoiceflow_disputes_open"

// disputeCountTimeout bounds one gauge read so a slow database cannot stall metric collection.
const disputeCountTimeout = 2 * time.Second

// unresolvedCounter is the one repository call the gauge needs.
type unresolvedCounter interface {
	CountUnresolved(ctx context.Context) (int64, error)
}

// openDisputes returns the gauge reader: the number of disputes not yet resolved, across all
// tenants (a service-level gauge, not a per-tenant figure). On error it reports nothing, so a
// failed read never shows as zero.
func openDisputes(c unresolvedCounter, timeout time.Duration) func(context.Context) (int64, bool) {
	return func(ctx context.Context) (int64, bool) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		n, err := c.CountUnresolved(ctx)
		if err != nil {
			slog.Debug("open disputes gauge: count failed", "err", err)
			return 0, false
		}
		return n, true
	}
}
