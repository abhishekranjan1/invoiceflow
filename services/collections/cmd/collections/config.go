package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
	"github.com/abhishekranjan1/invoiceflow/pkg/platform/db"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/domain"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

// Clock modes.
const (
	ClockSystem   = "system"
	ClockSettable = "settable"
)

// DatabaseConfig is the only setting the migrate job needs.
type DatabaseConfig struct {
	DatabaseURL string `env:"COLLECTIONS_DATABASE_URL" required:"true" secret:"true"`
}

// Config holds the collections service's own settings. The shared ones (address, log level,
// telemetry, TRUST_PRINCIPAL_HEADERS) come from server.LoadSettings.
type Config struct {
	DatabaseURL    string        `env:"COLLECTIONS_DATABASE_URL" required:"true" secret:"true"`
	DBMaxConns     int           `env:"COLLECTIONS_DB_MAX_CONNS" default:"10"`
	NATSURL        string        `env:"COLLECTIONS_NATS_URL" required:"true"`
	InvoiceURL     string        `env:"COLLECTIONS_INVOICE_URL" required:"true"`
	DisputeURL     string        `env:"COLLECTIONS_DISPUTE_URL" required:"true"`
	DisputeRecheck time.Duration `env:"COLLECTIONS_DISPUTE_RECHECK" default:"1h"`
	LadderDays     []string      `env:"COLLECTIONS_LADDER_DAYS" default:"1,7,14"`
	RunInterval    time.Duration `env:"COLLECTIONS_RUN_INTERVAL" default:"1m"`
	HoursStart     int           `env:"COLLECTIONS_HOURS_START" default:"9"`
	HoursEnd       int           `env:"COLLECTIONS_HOURS_END" default:"17"`
	HoursTZ        string        `env:"COLLECTIONS_HOURS_TZ" default:"UTC"`
	HoursDays      []string      `env:"COLLECTIONS_HOURS_DAYS" default:"mon,tue,wed,thu,fri"`
	ClockMode      string        `env:"COLLECTIONS_CLOCK_MODE" default:"system"`
	PrincipalUser  string        `env:"COLLECTIONS_PRINCIPAL_USER" default:"collections-service"`
}

// LoadConfig reads Config from the environment and checks it; every problem of the first kind
// that fails comes back in one error.
func LoadConfig() (Config, error) {
	var c Config
	if err := config.Load(&c); err != nil {
		return Config{}, err
	}
	if c.RunInterval <= 0 {
		return Config{}, fmt.Errorf("config: COLLECTIONS_RUN_INTERVAL: must be positive")
	}
	if c.ClockMode != ClockSystem && c.ClockMode != ClockSettable {
		return Config{}, fmt.Errorf("config: COLLECTIONS_CLOCK_MODE: %q is not %s or %s", c.ClockMode, ClockSystem, ClockSettable)
	}
	if _, err := c.Ladder(); err != nil {
		return Config{}, err
	}
	if _, err := c.Hours(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// LoadDatabaseConfig reads only the database URL, for the migrate job.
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

// Ladder builds the cadence ladder from COLLECTIONS_LADDER_DAYS.
func (c Config) Ladder() (domain.Ladder, error) {
	days := make([]int, 0, len(c.LadderDays))
	for _, s := range c.LadderDays {
		n, err := strconv.Atoi(s)
		if err != nil {
			return domain.Ladder{}, fmt.Errorf("config: COLLECTIONS_LADDER_DAYS: %q is not a whole number of days", s)
		}
		days = append(days, n)
	}
	l, err := domain.NewLadder(days)
	if err != nil {
		return domain.Ladder{}, fmt.Errorf("config: COLLECTIONS_LADDER_DAYS: %w", err)
	}
	return l, nil
}

var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// Hours builds the business-hours window from the COLLECTIONS_HOURS_* settings.
func (c Config) Hours() (policy.BusinessHours, error) {
	h := policy.BusinessHours{StartHour: c.HoursStart, EndHour: c.HoursEnd, TimeZone: c.HoursTZ}
	for _, d := range c.HoursDays {
		w, ok := weekdays[strings.ToLower(d)]
		if !ok {
			return policy.BusinessHours{}, fmt.Errorf("config: COLLECTIONS_HOURS_DAYS: %q is not one of sun,mon,tue,wed,thu,fri,sat", d)
		}
		h.Weekdays = append(h.Weekdays, w)
	}
	if err := h.Validate(); err != nil {
		return policy.BusinessHours{}, fmt.Errorf("config: COLLECTIONS_HOURS_*: %w", err)
	}
	return h, nil
}
