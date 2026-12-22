// Command gateway runs the InvoiceFlow edge: sign-in check, rate limits, routing and the
// invoice view. Arguments: none to serve, "healthcheck" to probe /readyz (for the container,
// which has no shell).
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
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpclient"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/server"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/auth"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/edge"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/httpapi"
	"github.com/abhishekranjan1/invoiceflow/services/gateway/internal/routes"
)

const serviceName = "gateway"

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "gateway:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && args[0] == "healthcheck" {
		return healthcheck()
	}
	cfg, err := LoadConfig()
	if err != nil {
		return err
	}
	dir, err := auth.LoadDirectory(cfg.PrincipalsFile, cfg.DefaultTenant)
	if err != nil {
		return err
	}
	ctx, stop := server.NotifyContext(context.Background())
	defer stop()

	clk := clock.System{}
	// The provider may start after the gateway, so keys load in the background and retry.
	keys := auth.NewKeySet(cfg.OIDCJWKSURL, &http.Client{Timeout: 5 * time.Second}, clk, cfg.JWKSMinRefresh)
	go keys.Run(ctx, cfg.JWKSRefresh, cfg.JWKSRetry)

	handler := httpapi.NewRouter(httpapi.Deps{
		Verifier:  &auth.Verifier{Keys: keys, Issuer: cfg.OIDCIssuer, Audience: cfg.OIDCAudience, Leeway: cfg.Leeway, Clock: clk},
		Directory: dir,
		Client:    httpclient.New(httpclient.WithTimeout(cfg.UpstreamTimeout)),
		Upstreams: map[string]string{
			routes.Invoice: cfg.InvoiceURL, routes.Dispute: cfg.DisputeURL, routes.Collections: cfg.CollectionsURL,
		},
		SectionTimeout: cfg.SectionTimeout,
		CORSOrigins:    cfg.CORSOrigins,
		HSTS:           cfg.HSTS,
		MaxBodyBytes:   int64(cfg.MaxBodyBytes),
		IPLimiter:      edge.NewLimiter(edge.LimiterConfig{PerMinute: cfg.IPPerMinute, Burst: cfg.IPBurst, MaxKeys: cfg.RateMaxKeys, Clock: clk}),
		UserLimiter:    edge.NewLimiter(edge.LimiterConfig{PerMinute: cfg.UserPerMinute, Burst: cfg.UserBurst, MaxKeys: cfg.RateMaxKeys, Clock: clk}),
	})
	slog.Info("starting", "service", serviceName, "version", version)
	return server.Run(ctx, server.Options{Name: serviceName, Version: version, Handler: handler})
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
