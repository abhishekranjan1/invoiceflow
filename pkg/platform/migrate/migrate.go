// Package migrate applies embedded SQL migrations and checks their naming.
package migrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	gomigrate "github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registers the pgx5 driver
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// Run applies every pending migration in dir of fsys to the database at dsn. Running it
// again with nothing pending is not an error. Bad naming is refused before connecting.
func Run(ctx context.Context, dsn string, fsys fs.FS, dir string) error {
	if err := Lint(fsys, dir); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	src, err := iofs.New(fsys, dir)
	if err != nil {
		return fmt.Errorf("migrate: open source: %w", err)
	}
	m, err := gomigrate.NewWithSourceInstance("iofs", src, driverURL(dsn))
	if err != nil {
		return fmt.Errorf("migrate: connect: %w", err)
	}
	defer m.Close()
	// golang-migrate has no context support; stop it gracefully if ours ends.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			m.GracefulStop <- true
		case <-done:
		}
	}()
	if err := m.Up(); err != nil && !errors.Is(err, gomigrate.ErrNoChange) {
		return fmt.Errorf("migrate: up: %w", err)
	}
	return nil
}

// Subcommand runs the migrations when the first argument is "migrate" and reports that it
// handled the call, so a service main can start with: if handled, err := ...; handled { exit }.
func Subcommand(args []string, dsn string, fsys fs.FS, dir string) (handled bool, err error) {
	if len(args) == 0 || args[0] != "migrate" {
		return false, nil
	}
	return true, Run(context.Background(), dsn, fsys, dir)
}

// driverURL rewrites a postgres:// URL to the scheme golang-migrate's pgx v5 driver registers.
func driverURL(dsn string) string {
	for _, p := range []string{"postgresql://", "postgres://"} {
		if strings.HasPrefix(dsn, p) {
			return "pgx5://" + strings.TrimPrefix(dsn, p)
		}
	}
	return dsn
}
