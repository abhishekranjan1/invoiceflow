package server

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
)

// Settings are the process-wide settings every service shares, read from the environment.
type Settings struct {
	Addr                 string        `env:"SERVICE_ADDR" default:":8080"`
	LogLevel             string        `env:"LOG_LEVEL" default:"info"`
	Env                  string        `env:"ENV" default:"local"`
	OTelEndpoint         string        `env:"OTEL_EXPORTER_OTLP_ENDPOINT"`
	TrustPrincipalHeader bool          `env:"TRUST_PRINCIPAL_HEADERS" default:"false"`
	ShutdownTimeout      time.Duration `env:"SHUTDOWN_TIMEOUT" default:"10s"`
}

// LoadSettings reads Settings from the environment and validates them; every problem comes
// back in one error.
func LoadSettings() (Settings, error) {
	var s Settings
	if err := config.Load(&s); err != nil {
		return Settings{}, err
	}
	return s, s.validate()
}

func (s Settings) level() (slog.Level, error) {
	var l slog.Level
	if err := l.UnmarshalText([]byte(s.LogLevel)); err != nil {
		return 0, fmt.Errorf("config: LOG_LEVEL: %q is not debug, info, warn or error", s.LogLevel)
	}
	return l, nil
}

func (s Settings) validate() error {
	if _, err := s.level(); err != nil {
		return err
	}
	if s.ShutdownTimeout <= 0 {
		return fmt.Errorf("config: SHUTDOWN_TIMEOUT: must be positive")
	}
	if s.Addr == "" {
		return fmt.Errorf("config: SERVICE_ADDR: must not be empty")
	}
	return nil
}
