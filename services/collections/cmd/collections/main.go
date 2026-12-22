// Command collections runs the collections service. Arguments: none to serve, "migrate" to apply
// the embedded migrations and exit, "healthcheck" to probe /readyz (for the container, which has
// no shell).
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus/nats"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/health"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/migrate"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/server"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/adapters/clients/dispute"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/adapters/clients/invoice"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/adapters/events"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/adapters/httpapi"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/adapters/postgres"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
	"github.com/abhishekranjan1/invoiceflow/services/collections/migrations"
)

const serviceName = "collections"

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "collections:", err)
		os.Exit(1)
	}
}

// buildChain is the one place the policy chain is assembled: a new policy is added here and
// nowhere else.
func buildChain(clk policy.Clock, invoices policy.InvoiceLookup, disputes policy.DisputeLookup, recheck time.Duration, hours policy.BusinessHours) *policy.Chain {
	return policy.NewChain(
		policy.NewInvoiceStillOwedPolicy(invoices),
		policy.NewDisputePolicy(disputes, clk, recheck),
		policy.NewBusinessHoursPolicy(clk, hours),
	)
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
	ladder, _ := cfg.Ladder() // checked by LoadConfig
	hours, _ := cfg.Hours()

	ctx, stop := server.NotifyContext(context.Background())
	defer stop()

	pool, err := db.NewPool(ctx, cfg.DB())
	if err != nil {
		return err
	}
	defer pool.Close()
	txm := db.NewTxManager(pool)

	// The settable clock starts at the real time and is moved by PUT /v1/admin/clock.
	var clk clock.Clock = clock.System{}
	var clockControl httpapi.ClockControl
	if cfg.ClockMode == ClockSettable {
		fake := clock.NewFake(time.Now())
		clk, clockControl = fake, fake
	}

	invoices := invoice.New(invoice.Config{BaseURL: cfg.InvoiceURL, UserID: cfg.PrincipalUser, TenantID: events.DefaultTenant})
	disputes := dispute.New(dispute.Config{BaseURL: cfg.DisputeURL, UserID: cfg.PrincipalUser, TenantID: events.DefaultTenant})
	repo := postgres.NewRepo(pool, txm)
	uow := postgres.NewUnitOfWork(txm, repo, events.NewRecorderFactory(clk))
	// The global meter provider is installed by server.Run; instruments made before it hand over.
	metrics := otelx.GlobalMetrics()
	svc, err := app.New(app.Deps{
		Metrics: metrics,
		Plans:   repo, UoW: uow, Invoices: invoices,
		Policy: buildChain(clk, invoices, disputes, cfg.DisputeRecheck, hours),
		Clock:  clk, Logger: slog.Default(),
	}, app.Options{Ladder: ladder})
	if err != nil {
		return err
	}

	_, js, err := nats.Connect(ctx, nats.Config{URL: cfg.NATSURL, Name: serviceName})
	if err != nil {
		return err
	}
	if err := nats.EnsureStreams(ctx, js); err != nil {
		return err
	}
	bus := nats.New(js)
	if err := events.NewConsumer(svc, inbox.NewPostgres(pool)).Subscribe(ctx, bus); err != nil {
		return err
	}
	setPending, err := metrics.GaugeSetter(outbox.MetricPending)
	if err != nil {
		return err
	}
	relay := outbox.NewRelay(outbox.NewPostgres(pool), bus, outbox.WithTx(txm), outbox.WithGauge(setPending))
	go func() { _ = relay.Run(ctx) }()

	runner := &Runner{Service: svc, Interval: cfg.RunInterval, Tenant: events.DefaultTenant, User: cfg.PrincipalUser}
	go func() { _ = runner.Run(ctx) }()

	// server.Run authenticates too; the router repeats it harmlessly with the same settings, and
	// the tenant comes from the principal headers.
	handler := httpapi.NewRouter(httpapi.Deps{
		Service: svc, Clock: clockControl, Auth: authx.TrustedHeaderAuthenticator{Enabled: true},
	})
	slog.Info("starting", "service", serviceName, "version", version, "clock", cfg.ClockMode)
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
