package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/errx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
)

// Env is what every step receives. IDs lets a later step reuse what an earlier one created
// ("customer", "invoice:INV-1042").
type Env struct {
	Invoice    *httpclient.Client
	Dispute    *httpclient.Client
	InvoiceURL string
	DisputeURL string
	IDs        map[string]string
	Log        *slog.Logger
	Now        func() time.Time
}

// Step is one idempotent unit of seed work.
type Step func(ctx context.Context, env *Env) error

type step struct {
	name  string
	order int
	fn    Step
}

var steps []step

// Register adds a step. Later epics call it from init in their own file, so the registry and
// main never change. Steps run by ascending order, then by name.
func Register(name string, order int, fn Step) {
	steps = append(steps, step{name: name, order: order, fn: fn})
}

// Run executes the registered steps in order and stops at the first failure.
func Run(ctx context.Context, env *Env) error {
	sorted := append([]step(nil), steps...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].order != sorted[j].order {
			return sorted[i].order < sorted[j].order
		}
		return sorted[i].name < sorted[j].name
	})
	for _, s := range sorted {
		env.Log.Info("seed step", "step", s.name, "order", s.order)
		if err := s.fn(ctx, env); err != nil {
			return fmt.Errorf("step %q failed: %w", s.name, err)
		}
	}
	return nil
}

// postKeyed sends a POST with a fixed Idempotency-Key, so a second seed run replays the first
// answer instead of creating a second record. dst may be nil.
func postKeyed(ctx context.Context, c *httpclient.Client, url, key string, body, dst any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	resp, err := c.Do(ctx, req)
	if err != nil {
		return err
	}
	if dst == nil || len(bytes.TrimSpace(resp.Body)) == 0 {
		return nil
	}
	return json.Unmarshal(resp.Body, dst)
}

// hasCode reports whether err is a downstream problem with the given machine code.
func hasCode(err error, code string) bool {
	ae, ok := errx.As(err)
	return ok && ae.Code == code
}

func isConflict(err error) bool { return errx.KindOf(err) == errx.KindConflict }
