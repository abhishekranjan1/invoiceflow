package main

import (
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
)

// DatabaseConfig is all the migrate subcommand needs.
type DatabaseConfig struct {
	DatabaseURL string `env:"NOTIFICATION_DATABASE_URL" required:"true" secret:"true"`
}

// Config holds the notification service's own settings. The shared ones (address, log level,
// telemetry) come from server.LoadSettings. db.Config and the NATS config use generic names,
// so the service has its own prefixed names and converts.
type Config struct {
	DatabaseURL        string        `env:"NOTIFICATION_DATABASE_URL" required:"true" secret:"true"`
	DBMaxConns         int           `env:"NOTIFICATION_DB_MAX_CONNS" default:"10"`
	NATSURL            string        `env:"NOTIFICATION_NATS_URL" required:"true"`
	SMTPAddr           string        `env:"NOTIFICATION_SMTP_ADDR" required:"true"` // host:port
	From               string        `env:"NOTIFICATION_FROM" required:"true"`      // sender address
	OutboxPollInterval time.Duration `env:"NOTIFICATION_OUTBOX_POLL_INTERVAL" default:"500ms"`
}

// LoadConfig reads Config from the environment; every problem comes back in one error.
func LoadConfig() (Config, error) {
	var c Config
	if err := config.Load(&c); err != nil {
		return Config{}, err
	}
	return c, nil
}

// LoadDatabaseConfig reads only the database setting, so the migration job needs no broker.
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
