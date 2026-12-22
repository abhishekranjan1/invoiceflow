// Command notification runs the notification service. Arguments: none to serve, "migrate" to
// apply the embedded migrations and exit, "healthcheck" to probe /readyz (for the container,
// which has no shell).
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
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/inbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/migrate"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/outbox"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/server"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/adapters/events"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/adapters/postgres"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/adapters/smtp"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/app"
	"github.com/abhishekranjan1/invoiceflow/services/notification/internal/ports"
	"github.com/abhishekranjan1/invoiceflow/services/notification/migrations"
)

const serviceName = "notification"

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "notification:", err)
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
	txm := db.NewTxManager(pool)

	nc, js, err := nats.Connect(ctx, nats.Config{URL: cfg.NATSURL, Name: serviceName})
	if err != nil {
		return err
	}
	if err := nats.EnsureStreams(ctx, js); err != nil {
		return err
	}
	bus := nats.New(js)

	clk := clock.System{}
	mailer, err := smtp.NewMailer(cfg.SMTPAddr, cfg.From)
	if err != nil {
		return err
	}
	repo := postgres.NewRepo(pool)
	outboxStore := outbox.NewPostgres(pool) // joins the unit of work's transaction through the context
	svc := app.NewService(app.Deps{
		Mailer:     mailer,
		Deliveries: repo,
		Processed:  repo,
		// Built per call on the transaction in the context, so the event commits with the delivery.
		Events: postgres.NewContextRecorder(pool, func(q db.Querier) ports.EventRecorder {
			return events.NewRecorder(outbox.NewPostgres(q), clk)
		}),
		UnitOfWork: postgres.NewUnitOfWork(txm),
		Clock:      clk,
	})
	if err := events.Subscribe(ctx, bus, inbox.NewPostgres(pool), svc); err != nil {
		return err
	}

	setPending, err := otelx.GlobalMetrics().GaugeSetter(outbox.MetricPending)
	if err != nil {
		return err
	}
	// The relay runs beside the server and is stopped and awaited on shutdown.
	relayCtx, stopRelay := context.WithCancel(ctx)
	var relayDone sync.WaitGroup
	relayDone.Add(1)
	relay := outbox.NewRelay(outboxStore, bus,
		outbox.WithTx(txm), outbox.WithPollInterval(cfg.OutboxPollInterval), outbox.WithGauge(setPending))
	go func() {
		defer relayDone.Done()
		_ = relay.Run(relayCtx)
	}()
	defer func() {
		stopRelay()
		relayDone.Wait()
	}()

	slog.Info("starting", "service", serviceName, "version", version)
	// The service has no business HTTP API: only the probes the server mounts.
	return server.Run(ctx, server.Options{
		Name:        serviceName,
		Version:     version,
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
