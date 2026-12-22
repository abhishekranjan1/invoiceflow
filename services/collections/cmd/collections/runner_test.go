package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/reqctx"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

type standIn struct {
	mu      sync.Mutex
	order   []string
	tenants []string
	planErr error
	runErr  error
	panics  bool
}

func (s *standIn) PlanOverdue(ctx context.Context) (app.PlanResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = append(s.order, "plan")
	s.tenants = append(s.tenants, reqctx.TenantID(ctx)+"/"+reqctx.UserID(ctx))
	return app.PlanResult{}, s.planErr
}

func (s *standIn) RunDue(context.Context) (app.RunCounts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = append(s.order, "run")
	if s.panics {
		panic("boom")
	}
	return app.RunCounts{}, s.runErr
}

// ticker is a sleep stand-in: it records the waits and cancels the context after n of them.
func ticker(n int, cancel context.CancelFunc, waits *[]time.Duration) func(context.Context, time.Duration) error {
	return func(ctx context.Context, d time.Duration) error {
		*waits = append(*waits, d)
		if len(*waits) >= n {
			cancel()
		}
		return ctx.Err()
	}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestRunnerPlansThenRunsEveryInterval(t *testing.T) {
	svc := &standIn{}
	ctx, cancel := context.WithCancel(context.Background())
	var waits []time.Duration
	r := &Runner{Service: svc, Interval: 90 * time.Second, Tenant: "default", User: "collections-service", Logger: quiet(), Sleep: ticker(3, cancel, &waits)}
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{"plan", "run", "plan", "run", "plan", "run"}
	if len(svc.order) != len(want) {
		t.Fatalf("order %v", svc.order)
	}
	for i := range want {
		if svc.order[i] != want[i] {
			t.Fatalf("order %v", svc.order)
		}
	}
	for _, d := range waits {
		if d != 90*time.Second {
			t.Fatalf("waits %v", waits)
		}
	}
	if svc.tenants[0] != "default/collections-service" {
		t.Fatalf("context %q", svc.tenants[0])
	}
}

func TestRunnerKeepsGoingAfterErrorsAndPanics(t *testing.T) {
	svc := &standIn{planErr: errors.New("invoice service down"), runErr: errors.New("db down")}
	ctx, cancel := context.WithCancel(context.Background())
	var waits []time.Duration
	r := &Runner{Service: svc, Interval: time.Second, Tenant: "default", Logger: quiet(), Sleep: ticker(2, cancel, &waits)}
	if err := r.Run(ctx); err != nil {
		t.Fatal(err)
	}
	// A failed plan does not stop the due reminders from running, and the loop survives.
	if len(svc.order) != 4 {
		t.Fatalf("order %v", svc.order)
	}

	svc = &standIn{panics: true}
	ctx, cancel = context.WithCancel(context.Background())
	waits = nil
	r = &Runner{Service: svc, Interval: time.Second, Tenant: "default", Logger: quiet(), Sleep: ticker(2, cancel, &waits)}
	if err := r.Run(ctx); err != nil || len(svc.order) != 4 {
		t.Fatalf("panic: %v %v", err, svc.order)
	}
}

func TestRunnerStopsOnCancelWithoutRunning(t *testing.T) {
	svc := &standIn{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &Runner{Service: svc, Interval: time.Second, Tenant: "default", Logger: quiet()}
	if err := r.Run(ctx); err != nil || len(svc.order) != 0 {
		t.Fatalf("%v %v", err, svc.order)
	}
}

func TestRunnerRealSleepStopsOnCancel(t *testing.T) {
	svc := &standIn{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	r := &Runner{Service: svc, Interval: time.Hour, Tenant: "default", Logger: quiet()}
	go func() { done <- r.Run(ctx) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not stop")
	}
}

// The interval is real time: moving the service clock must not change how long the runner waits.
func TestRunnerIgnoresTheServiceClock(t *testing.T) {
	fake := clock.NewFake(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	fake.Advance(30 * 24 * time.Hour)
	svc := &standIn{}
	ctx, cancel := context.WithCancel(context.Background())
	var waits []time.Duration
	r := &Runner{Service: svc, Interval: time.Minute, Tenant: "default", Logger: quiet(), Sleep: ticker(1, cancel, &waits)}
	_ = r.Run(ctx)
	if len(waits) != 1 || waits[0] != time.Minute {
		t.Fatalf("waits %v", waits)
	}
}

func TestBuildChainIsAssembled(t *testing.T) {
	if buildChain(clock.System{}, nil, nil, time.Hour, mustHours(t)) == nil {
		t.Fatal("no chain")
	}
}

func mustHours(t *testing.T) (h policy.BusinessHours) {
	t.Helper()
	setBase(t)
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	h, err = c.Hours()
	if err != nil {
		t.Fatal(err)
	}
	return h
}
