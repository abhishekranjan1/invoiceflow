package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
)

// RunService is the part of the application the runner drives.
type RunService interface {
	PlanOverdue(ctx context.Context) (app.PlanResult, error)
	RunDue(ctx context.Context) (app.RunCounts, error)
}

// Runner plans and sends due reminders on a fixed interval of real time. The interval is never
// read from the service clock: in settable mode that clock jumps, and the loop must not.
type Runner struct {
	Service  RunService
	Interval time.Duration
	Tenant   string
	User     string
	Logger   *slog.Logger
	// Sleep waits d or returns ctx's error; nil means a real timer.
	Sleep func(ctx context.Context, d time.Duration) error
}

func sleepReal(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Run does one pass at once and then one per interval, until ctx ends (it then returns nil).
// A failed pass is logged and the loop goes on.
func (r *Runner) Run(ctx context.Context) error {
	log := r.Logger
	if log == nil {
		log = slog.Default()
	}
	sleep := r.Sleep
	if sleep == nil {
		sleep = sleepReal
	}
	ctx = reqctx.WithUserID(reqctx.WithTenantID(ctx, r.Tenant), r.User)
	for ctx.Err() == nil {
		r.once(ctx, log)
		if err := sleep(ctx, r.Interval); err != nil {
			return nil
		}
	}
	return nil
}

// once never lets a failure or a panic end the loop.
func (r *Runner) once(ctx context.Context, log *slog.Logger) {
	defer func() {
		if p := recover(); p != nil {
			log.ErrorContext(ctx, "reminder run panicked", "panic", fmt.Sprint(p))
		}
	}()
	planned, err := r.Service.PlanOverdue(ctx)
	if err != nil {
		log.ErrorContext(ctx, "plan overdue failed", "error", err)
	} else {
		log.InfoContext(ctx, "plan overdue", "planned", planned.Planned, "skipped", planned.Skipped)
	}
	// Run what is due even when planning failed: existing plans must not wait for the invoice service.
	counts, err := r.Service.RunDue(ctx)
	if err != nil {
		log.ErrorContext(ctx, "run due failed", "error", err)
	}
	log.InfoContext(ctx, "run due", "leased", counts.Leased, "allowed", counts.Allowed,
		"suppressed", counts.Suppressed, "deferred", counts.Deferred, "superseded", counts.Superseded)
}
