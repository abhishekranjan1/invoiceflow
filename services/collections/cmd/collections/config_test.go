package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
	"github.com/abhishekranjan1/invoiceflow/services/collections/internal/policy"
)

// setBase sets the required variables and clears every optional one.
func setBase(t *testing.T) {
	t.Helper()
	for _, k := range []string{"COLLECTIONS_DB_MAX_CONNS", "COLLECTIONS_LADDER_DAYS", "COLLECTIONS_RUN_INTERVAL",
		"COLLECTIONS_HOURS_START", "COLLECTIONS_HOURS_END", "COLLECTIONS_HOURS_TZ", "COLLECTIONS_HOURS_DAYS",
		"COLLECTIONS_CLOCK_MODE", "COLLECTIONS_PRINCIPAL_USER"} {
		t.Setenv(k, "")
	}
	t.Setenv("COLLECTIONS_DATABASE_URL", "postgres://u:p@h/collections")
	t.Setenv("COLLECTIONS_NATS_URL", "nats://n:4222")
	t.Setenv("COLLECTIONS_INVOICE_URL", "http://invoice:8080")
	t.Setenv("COLLECTIONS_DISPUTE_URL", "http://dispute:8080")
}

func TestLoadConfigRequiresURLs(t *testing.T) {
	for _, name := range []string{"COLLECTIONS_DATABASE_URL", "COLLECTIONS_NATS_URL", "COLLECTIONS_INVOICE_URL", "COLLECTIONS_DISPUTE_URL"} {
		setBase(t)
		t.Setenv(name, "")
		if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	setBase(t)
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	l, _ := c.Ladder()
	h, _ := c.Hours()
	if !reflect.DeepEqual(l.Days(), []int{1, 7, 14}) || c.RunInterval != time.Minute || c.ClockMode != "system" ||
		c.PrincipalUser != "collections-service" || c.DBMaxConns != 10 {
		t.Fatalf("defaults %+v", c)
	}
	if h.StartHour != 9 || h.EndHour != 17 || h.TimeZone != "UTC" || len(h.Weekdays) != 5 || h.Weekdays[0] != time.Monday {
		t.Fatalf("hours %+v", h)
	}
	if d := c.DB(); d.URL != c.DatabaseURL || d.MaxConns != 10 {
		t.Fatalf("db %+v", d)
	}
}

func TestLadderDaysComeFromTheNamedVariable(t *testing.T) {
	setBase(t)
	t.Setenv("COLLECTIONS_LADDER_DAYS", "2,8,20")
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if l, _ := c.Ladder(); !reflect.DeepEqual(l.Days(), []int{2, 8, 20}) {
		t.Fatalf("ladder %v", l.Days())
	}
}

func TestLoadConfigOverrides(t *testing.T) {
	setBase(t)
	t.Setenv("COLLECTIONS_RUN_INTERVAL", "5s")
	t.Setenv("COLLECTIONS_HOURS_START", "8")
	t.Setenv("COLLECTIONS_HOURS_END", "20")
	t.Setenv("COLLECTIONS_HOURS_TZ", "Europe/London")
	t.Setenv("COLLECTIONS_HOURS_DAYS", "Sat,sun")
	t.Setenv("COLLECTIONS_CLOCK_MODE", "settable")
	t.Setenv("COLLECTIONS_PRINCIPAL_USER", "robot")
	t.Setenv("COLLECTIONS_DB_MAX_CONNS", "25")
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	h, _ := c.Hours()
	want := policy.BusinessHours{StartHour: 8, EndHour: 20, TimeZone: "Europe/London", Weekdays: []time.Weekday{time.Saturday, time.Sunday}}
	if !reflect.DeepEqual(h, want) || c.RunInterval != 5*time.Second || c.ClockMode != "settable" ||
		c.PrincipalUser != "robot" || c.DBMaxConns != 25 {
		t.Fatalf("got %+v hours %+v", c, h)
	}
}

func TestLoadConfigRejectsBadValues(t *testing.T) {
	cases := map[string]string{
		"COLLECTIONS_LADDER_DAYS":  "1,x",
		"COLLECTIONS_RUN_INTERVAL": "0s",
		"COLLECTIONS_CLOCK_MODE":   "fast",
		"COLLECTIONS_HOURS_DAYS":   "mon,funday",
		"COLLECTIONS_HOURS_TZ":     "Mars/Base",
		"COLLECTIONS_HOURS_END":    "5",
	}
	for name, val := range cases {
		setBase(t)
		t.Setenv(name, val)
		if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "COLLECTIONS_") {
			t.Fatalf("%s=%s: got %v", name, val, err)
		}
	}
}

func TestDatabaseURLIsSecretInLogs(t *testing.T) {
	setBase(t)
	t.Setenv("COLLECTIONS_DATABASE_URL", "postgres://u:hunter2@h/collections")
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if s := config.String(c); strings.Contains(s, "hunter2") {
		t.Fatalf("secret leaked: %s", s)
	}
}

func TestLoadDatabaseConfigNeedsOnlyTheURL(t *testing.T) {
	t.Setenv("COLLECTIONS_NATS_URL", "")
	t.Setenv("COLLECTIONS_DATABASE_URL", "")
	if _, err := LoadDatabaseConfig(); err == nil {
		t.Fatal("want a missing URL error")
	}
	t.Setenv("COLLECTIONS_DATABASE_URL", "postgres://u:p@h/collections")
	if c, err := LoadDatabaseConfig(); err != nil || c.DatabaseURL == "" {
		t.Fatalf("%+v %v", c, err)
	}
}

type composeFile struct {
	Services map[string]struct {
		Build struct {
			Context    string            `yaml:"context"`
			Dockerfile string            `yaml:"dockerfile"`
			Args       map[string]string `yaml:"args"`
		} `yaml:"build"`
		Command     []string          `yaml:"command"`
		Environment map[string]string `yaml:"environment"`
		Ports       []string          `yaml:"ports"`
		DependsOn   map[string]struct {
			Condition string `yaml:"condition"`
		} `yaml:"depends_on"`
		Healthcheck struct {
			Test []string `yaml:"test"`
		} `yaml:"healthcheck"`
	} `yaml:"services"`
}

func TestComposeFile(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/compose/docker-compose.collections.yml")
	if err != nil {
		t.Fatal(err)
	}
	var f composeFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	col, ok := f.Services["collections"]
	if !ok {
		t.Fatal("no collections service")
	}
	mig, ok := f.Services["collections-migrate"]
	if !ok {
		t.Fatal("no collections-migrate service")
	}
	if col.Build.Args["SERVICE"] != "collections" || !strings.HasSuffix(col.Build.Dockerfile, "deploy/docker/Dockerfile.service") {
		t.Fatalf("build %+v", col.Build)
	}
	e := col.Environment
	if e["COLLECTIONS_INVOICE_URL"] != "http://invoice:8080" || e["COLLECTIONS_DISPUTE_URL"] != "http://dispute:8080" || e["COLLECTIONS_CLOCK_MODE"] != "settable" ||
		e["TRUST_PRINCIPAL_HEADERS"] != "true" || e["SERVICE_ADDR"] != ":8080" ||
		!strings.HasPrefix(e["COLLECTIONS_NATS_URL"], "nats://nats:4222") {
		t.Fatalf("env %+v", e)
	}
	for _, d := range []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"} {
		if !strings.Contains(e["COLLECTIONS_HOURS_DAYS"], d) {
			t.Fatalf("hours days %q lacks %s", e["COLLECTIONS_HOURS_DAYS"], d)
		}
	}
	for name, env := range map[string]map[string]string{"collections": e, "collections-migrate": mig.Environment} {
		u := env["COLLECTIONS_DATABASE_URL"]
		if !strings.Contains(u, "@postgres:5432/collections") || !strings.Contains(u, "${COLLECTIONS_DB_PASSWORD") {
			t.Fatalf("%s COLLECTIONS_DATABASE_URL = %q", name, u)
		}
	}
	if len(col.Ports) != 1 || !strings.HasPrefix(col.Ports[0], "127.0.0.1:") || !strings.HasSuffix(col.Ports[0], ":8080") ||
		!strings.Contains(col.Ports[0], "INVOICEFLOW_COLLECTIONS_PORT:-8083") {
		t.Fatalf("ports %v", col.Ports)
	}
	if got := strings.Join(col.Healthcheck.Test, " "); got != "CMD /app/service healthcheck" {
		t.Fatalf("healthcheck %q", got)
	}
	if len(mig.Command) != 1 || mig.Command[0] != "migrate" {
		t.Fatalf("migrate command %v", mig.Command)
	}
	if col.DependsOn["collections-migrate"].Condition != "service_completed_successfully" ||
		col.DependsOn["postgres"].Condition != "service_healthy" || col.DependsOn["nats"].Condition != "service_healthy" ||
		mig.DependsOn["postgres"].Condition != "service_healthy" {
		t.Fatalf("depends_on %+v / %+v", col.DependsOn, mig.DependsOn)
	}
}
