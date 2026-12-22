package main

import (
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
)

// DatabaseConfig is all the migrate subcommand needs, so the migration job needs no broker.
type DatabaseConfig struct {
	DatabaseURL string `env:"INVOICE_DATABASE_URL" required:"true" secret:"true"`
}

// Config holds the invoice service's own settings. The shared ones (address, log level,
// telemetry, TRUST_PRINCIPAL_HEADERS) come from server.LoadSettings. db.Config uses the
// generic DATABASE_URL names, so the service has its own prefixed names and converts.
type Config struct {
	DatabaseURL string `env:"INVOICE_DATABASE_URL" required:"true" secret:"true"`
	DBMaxConns  int    `env:"INVOICE_DB_MAX_CONNS" default:"10"`
	NATSURL     string `env:"INVOICE_NATS_URL" required:"true"`
}

// LoadConfig reads Config from the environment; every problem comes back in one error.
func LoadConfig() (Config, error) {
	var c Config
	if err := config.Load(&c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// LoadDatabaseConfig reads only the database setting.
func LoadDatabaseConfig() (DatabaseConfig, error) {
	var c DatabaseConfig
	if err := config.Load(&c); err != nil {
		return DatabaseConfig{}, err
	}
	return c, nil
}

// DB converts the settings into the pool configuration.
func (c Config) DB() db.Config {
	return db.Config{URL: c.DatabaseURL, MaxConns: c.DBMaxConns}
}
