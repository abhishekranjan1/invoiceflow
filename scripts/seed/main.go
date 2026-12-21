// Command seed loads the demo data (Atlas Supply, its invoices and the open dispute) through
// the public APIs. It is safe to run twice: every POST carries a fixed Idempotency-Key.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
)

type settings struct {
	InvoiceURL string `env:"SEED_INVOICE_URL" default:"http://127.0.0.1:8081"`
	DisputeURL string `env:"SEED_DISPUTE_URL" default:"http://127.0.0.1:8082"`
	Tenant     string `env:"SEED_TENANT" default:"default"`
}

// newEnv builds the clients; each sends the trusted principal headers as role admin.
func newEnv(invoiceURL, disputeURL, tenant string, now func() time.Time, log *slog.Logger) *Env {
	h := make(map[string][]string)
	httpclient.SetPrincipal(h, "seed", tenant, []string{"admin"})
	opts := make([]httpclient.Option, 0, len(h))
	for k, v := range h {
		opts = append(opts, httpclient.WithHeader(k, v[0]))
	}
	return &Env{
		Invoice:    httpclient.New(opts...),
		Dispute:    httpclient.New(opts...),
		InvoiceURL: invoiceURL,
		DisputeURL: disputeURL,
		IDs:        map[string]string{},
		Log:        log,
		Now:        now,
	}
}

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	var cfg settings
	if err := config.Load(&cfg); err != nil {
		fmt.Fprintln(os.Stderr, "seed: bad settings:", err)
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	env := newEnv(cfg.InvoiceURL, cfg.DisputeURL, cfg.Tenant, time.Now, log)
	if err := Run(ctx, env); err != nil {
		fmt.Fprintln(os.Stderr, "seed: FAILED:", err)
		os.Exit(1)
	}
	fmt.Fprintln(os.Stderr, "seed: done")
}
