// Package db builds the Postgres pool, runs work in transactions and offers one Querier type
// that a pool and a transaction both satisfy.
package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/health"
)

// DefaultMaxConns is the pool size used when DB_MAX_CONNS is not positive.
const DefaultMaxConns = 10

// ConnectTimeout bounds opening one connection.
const ConnectTimeout = 5 * time.Second

// Config holds the database settings, loaded with the config package.
type Config struct {
	URL      string `env:"DATABASE_URL" required:"true" secret:"true"`
	MaxConns int    `env:"DB_MAX_CONNS" default:"10"`
	MinConns int    `env:"DB_MIN_CONNS" default:"0"`
}

// Querier is the part of a pool and of a transaction that repositories use, so the same
// repository code runs inside or outside a transaction.
type Querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Beginner starts transactions; *pgxpool.Pool satisfies it.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Pool is what the services keep: something to query, begin transactions on and close.
type Pool interface {
	Querier
	Beginner
	Ping(ctx context.Context) error
	Close()
}

var (
	_ Querier  = (*pgxpool.Pool)(nil)
	_ Querier  = pgx.Tx(nil)
	_ Beginner = (*pgxpool.Pool)(nil)
	_ Pool     = (*pgxpool.Pool)(nil)
)

// poolConfig turns Config into pgx settings without connecting (kept apart so tests can see it).
func poolConfig(cfg Config) (*pgxpool.Config, error) {
	pc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		// The parse error can quote the URL, which holds the password, so it is not wrapped.
		return nil, fmt.Errorf("db: DATABASE_URL is not a valid connection string")
	}
	max := cfg.MaxConns
	if max <= 0 {
		max = DefaultMaxConns
	}
	pc.MaxConns = int32(max)
	if cfg.MinConns > 0 {
		pc.MinConns = int32(min(cfg.MinConns, max))
	}
	pc.ConnConfig.ConnectTimeout = ConnectTimeout
	return pc, nil
}

// NewPool builds the pool with the configured limits and a 5 second connect timeout, and
// checks that the database answers.
func NewPool(ctx context.Context, cfg Config) (*pgxpool.Pool, error) {
	pc, err := poolConfig(cfg)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, fmt.Errorf("db: open pool: %w", err)
	}
	pctx, cancel := context.WithTimeout(ctx, ConnectTimeout)
	defer cancel()
	if err := pool.Ping(pctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("db: ping: %w", err)
	}
	return pool, nil
}

// Pinger is a health.Checker for a database.
type Pinger struct {
	pool interface{ Ping(context.Context) error }
}

// NewPinger returns a checker named "database" that pings pool.
func NewPinger(pool interface{ Ping(context.Context) error }) *Pinger { return &Pinger{pool: pool} }

var _ health.Checker = (*Pinger)(nil)

// Name is the key in the readiness response.
func (*Pinger) Name() string { return "database" }

// Check pings the database.
func (p *Pinger) Check(ctx context.Context) error { return p.pool.Ping(ctx) }
