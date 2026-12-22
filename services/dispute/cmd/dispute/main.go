// Command dispute runs the dispute service. Arguments: none to serve, "migrate" to apply the
// embedded migrations and exit, "healthcheck" to probe /readyz (for the container, which has no shell).
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	natsgo "github.com/nats-io/nats.go"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/clock"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/eventbus/nats"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/health"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/idempotency"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/migrate"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/server"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/adapters/events"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/adapters/httpapi"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/adapters/postgres"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/dispute/migrations"
)

const serviceName = "dispute"

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "dispute:", err)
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
		_, err = migrate.Subcommand(args, dc.DatabaseURL, migrations.FS, ".")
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
	txm := db.NewTxManager(pool)

	nc, js, err := nats.Connect(ctx, nats.Config{URL: cfg.NATSURL, Name: serviceName})
	if err != nil {
		return err
	}
	if err := nats.EnsureStreams(ctx, js); err != nil {
		return err
	}

	clk := clock.System{}
	store := postgres.New(pool)
	outboxStore := outbox.NewPostgres(pool) // joins the unit of work's transaction through the context
	svc := app.New(app.Deps{
		Repo: store, Audit: store, UoW: store,
		Events: events.NewRecorder(outboxStore, clk),
		Clock:  clk,
		IDs:    app.ULIDGenerator{},
	})

	metrics := otelx.GlobalMetrics()
	setPending, err := metrics.GaugeSetter(outbox.MetricPending)
	if err != nil {
		return err
	}
	if err := metrics.Gauge(MetricDisputesOpen, openDisputes(store, disputeCountTimeout)); err != nil {
		return err
	}
	// The relay runs beside the server and is stopped and awaited on shutdown.
	relayCtx, stopRelay := context.WithCancel(ctx)
	var relayDone sync.WaitGroup
	relayDone.Add(1)
	relay := outbox.NewRelay(outboxStore, nats.New(js),
		outbox.WithTx(txm), outbox.WithPollInterval(cfg.OutboxPollInterval), outbox.WithGauge(setPending))
	go func() {
		defer relayDone.Done()
		_ = relay.Run(relayCtx)
	}()
	defer func() {
		stopRelay()
		relayDone.Wait()
	}()

	// server.Run applies authentication and the request context; the router must not wrap them again.
	handler := httpapi.NewRouter(svc, idempotency.NewPostgres(pool, clk))
	slog.Info("starting", "service", serviceName, "version", version)
	return server.Run(ctx, server.Options{
		Name:        serviceName,
		Version:     version,
		Handler:     handler,
		ReadyChecks: []health.Checker{db.NewPinger(pool), natsChecker{nc}},
	})
}

// natsChecker reports the broker connection in /readyz.
type natsChecker struct{ nc *natsgo.Conn }

func (natsChecker) Name() string { return "nats" }

func (c natsChecker) Check(context.Context) error {
	if !c.nc.IsConnected() {
		return errors.New("nats: not connected")
	}
	return nil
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
