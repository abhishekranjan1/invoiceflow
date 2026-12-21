// Package server is the one place a service main starts its HTTP server: logger, telemetry,
// the fixed middleware order, health probes and graceful shutdown.
package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/authx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/health"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/httpx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/logx"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/otelx"
)

// Options describe one service.
type Options struct {
	Name        string
	Version     string
	Settings    Settings // the zero value means "load from the environment"
	Handler     http.Handler
	ReadyChecks []health.Checker
	// OnReady is called once, with the real listen address, when the server accepts connections.
	OnReady func(addr string)
	Logger  *slog.Logger // optional; built from Settings when nil
}

// NotifyContext returns a context cancelled on SIGTERM or SIGINT, for use in main.
func NotifyContext(parent context.Context) (context.Context, context.CancelFunc) {
	return signal.NotifyContext(parent, syscall.SIGTERM, syscall.SIGINT)
}

// Run serves until ctx is cancelled or a stop signal arrives, then drains in-flight requests
// within Settings.ShutdownTimeout and flushes telemetry. A bad setting returns before listening.
func Run(ctx context.Context, o Options) error {
	s := o.Settings
	if s == (Settings{}) {
		var err error
		if s, err = LoadSettings(); err != nil {
			return err
		}
	} else if err := s.validate(); err != nil {
		return err
	}
	lvl, _ := s.level() // validated above

	log := o.Logger
	if log == nil {
		log = logx.New(logx.Config{Service: o.Name, Version: o.Version, Env: s.Env, Level: lvl})
	}
	flush, err := otelx.Setup(ctx, otelx.Config{Service: o.Name, Version: o.Version, Env: s.Env, Endpoint: s.OTelEndpoint})
	if err != nil {
		return err
	}

	app := o.Handler
	if app == nil {
		app = http.NotFoundHandler()
	}
	// Outermost first: Recover, otelhttp, RequestContext, AccessLog, SecurityHeaders, Authenticate.
	app = httpx.Chain(app,
		httpx.Recover,
		func(next http.Handler) http.Handler {
			// Name each span "<service> <METHOD> <path>"; the mux has not routed yet at this layer,
			// so the route pattern is not known here.
			return otelhttp.NewHandler(next, o.Name, otelhttp.WithSpanNameFormatter(func(op string, r *http.Request) string {
				return op + " " + r.Method + " " + r.URL.Path
			}))
		},
		httpx.RequestContext,
		httpx.AccessLog(log),
		httpx.SecurityHeaders,
		authx.Authenticate(authx.TrustedHeaderAuthenticator{Enabled: s.TrustPrincipalHeader}),
	)
	// Probes skip auth, tracing and access logs (they are noise) but still sit inside Recover.
	mux := http.NewServeMux()
	health.Mount(mux, o.ReadyChecks, nil)
	mux.Handle("/", app)
	root := httpx.Recover(mux)

	srv := &http.Server{
		Handler:           root,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		// Gives Recover and every request the logger through the context.
		BaseContext: func(net.Listener) context.Context { return logx.WithLogger(context.Background(), log) },
	}
	ln, err := net.Listen("tcp", s.Addr)
	if err != nil {
		_ = flush(context.Background())
		return err
	}

	ctx, stop := NotifyContext(ctx)
	defer stop()
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	log.Info("listening", "addr", ln.Addr().String())
	if o.OnReady != nil {
		o.OnReady(ln.Addr().String())
	}

	select {
	case err := <-serveErr:
		_ = flush(context.Background())
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	return drain(srv, serveErr, flush, s.ShutdownTimeout)
}

// drain stops accepting, lets in-flight requests finish within timeout, then flushes telemetry.
func drain(srv *http.Server, serveErr <-chan error, flush func(context.Context) error, timeout time.Duration) error {
	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := srv.Shutdown(shutdownCtx)
	if serr := <-serveErr; serr != nil && !errors.Is(serr, http.ErrServerClosed) {
		err = errors.Join(err, serr)
	}
	return errors.Join(err, flush(shutdownCtx))
}
