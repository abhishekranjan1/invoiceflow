// Command invoice runs the invoice service. Arguments: none to serve, "migrate" to apply the
// embedded migrations and exit, "healthcheck" to probe /readyz (for the container, which has no shell).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus/nats"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/health"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/idempotency"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/migrate"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/server"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/adapters/events"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/adapters/httpapi"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/adapters/postgres"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/invoice/migrations"
)

const serviceName = "invoice"

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "invoice:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && args[0] == "healthcheck" {
		return healthcheck()
	}
	if len(args) > 0 && args[0] == "migrate" {
		dc, err := LoadDatabaseConfig()
		if err != nil {
			return err
		}
		_, err = migrate.Subcommand(args, dc.DatabaseURL, migrations.Files, ".")
		return err
	}
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}

	ctx, stop := server.NotifyContext(context.Background())
	defer stop()

	pool, err := db.NewPool(ctx, cfg.DB())
	if err != nil {
		return err
	}
	defer pool.Close()

	clk := clock.System{}
	svc := app.New(app.Deps{
		Invoices:  postgres.NewStore(pool),
		Customers: postgres.NewStore(pool),
		UoW:       postgres.NewUnitOfWork(pool),
		Clock:     clk,
		IDs:       app.ULIDs{},
	})
	_, js, err := nats.Connect(ctx, nats.Config{URL: cfg.NATSURL, Name: serviceName})
	if err != nil {
		return err
	}
	if err := nats.EnsureStreams(ctx, js); err != nil {
		return err
	}
	// Dispute outcomes credit invoices; the inbox makes each event count once.
	if err := events.NewConsumer(svc, inbox.NewPostgres(pool)).Subscribe(ctx, nats.New(js)); err != nil {
		return err
	}
	// server.Run applies authentication; the router must not wrap it again.
	handler := httpapi.NewRouter(svc, idempotency.NewPostgres(pool, clk), clk)
	slog.Info("starting", "service", serviceName, "version", version)
	return server.Run(ctx, server.Options{
		Name:        serviceName,
		Version:     version,
		Handler:     handler,
		ReadyChecks: []health.Checker{db.NewPinger(pool)},
	})
}

// healthcheck does one GET of /readyz on the configured port and succeeds only on 200.
func healthcheck() error {
	s, err := server.LoadSettings()
	if err != nil {
		return err
	}
	_, port, err := net.SplitHostPort(s.Addr)
	if err != nil {
		return fmt.Errorf("SERVICE_ADDR %q: %w", s.Addr, err)
	}
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/readyz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readyz returned %d", resp.StatusCode)
	}
	return nil
}
