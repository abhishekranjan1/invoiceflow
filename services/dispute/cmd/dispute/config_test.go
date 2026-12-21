package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
)

func TestLoadConfigRequiresDatabaseURL(t *testing.T) {
	t.Setenv("DISPUTE_DATABASE_URL", "")
	t.Setenv("DISPUTE_NATS_URL", "nats://n:4222")
	_, err := LoadConfig()
	if err == nil || !strings.Contains(err.Error(), "DISPUTE_DATABASE_URL") {
		t.Fatalf("want a missing DISPUTE_DATABASE_URL error, got %v", err)
	}
}

func TestLoadConfigRequiresNATSURL(t *testing.T) {
	t.Setenv("DISPUTE_DATABASE_URL", "postgres://u:p@h/dispute")
	t.Setenv("DISPUTE_NATS_URL", "")
	_, err := LoadConfig()
	if err == nil || !strings.Contains(err.Error(), "DISPUTE_NATS_URL") {
		t.Fatalf("want a missing DISPUTE_NATS_URL error, got %v", err)
	}
}

func TestLoadConfigDefaultsAndOverrides(t *testing.T) {
	t.Setenv("DISPUTE_DATABASE_URL", "postgres://u:p@h/dispute")
	t.Setenv("DISPUTE_NATS_URL", "nats://n:4222")
	t.Setenv("DISPUTE_DB_MAX_CONNS", "")
	t.Setenv("DISPUTE_OUTBOX_POLL_INTERVAL", "")
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != "postgres://u:p@h/dispute" || c.NATSURL != "nats://n:4222" ||
		c.DBMaxConns != 10 || c.OutboxPollInterval != 500*time.Millisecond {
		t.Fatalf("got %+v", c)
	}
	if d := c.DB(); d.URL != c.DatabaseURL || d.MaxConns != 10 {
		t.Fatalf("db config %+v", d)
	}
	t.Setenv("DISPUTE_DB_MAX_CONNS", "25")
	t.Setenv("DISPUTE_OUTBOX_POLL_INTERVAL", "2s")
	if c, err = LoadConfig(); err != nil || c.DBMaxConns != 25 || c.OutboxPollInterval != 2*time.Second {
		t.Fatalf("override: %+v %v", c, err)
	}
}

func TestLoadConfigRejectsBadValues(t *testing.T) {
	t.Setenv("DISPUTE_DATABASE_URL", "postgres://u:p@h/dispute")
	t.Setenv("DISPUTE_NATS_URL", "nats://n:4222")
	t.Setenv("DISPUTE_DB_MAX_CONNS", "many")
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "DISPUTE_DB_MAX_CONNS") {
		t.Fatalf("got %v", err)
	}
	t.Setenv("DISPUTE_DB_MAX_CONNS", "")
	t.Setenv("DISPUTE_OUTBOX_POLL_INTERVAL", "soon")
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "DISPUTE_OUTBOX_POLL_INTERVAL") {
		t.Fatalf("got %v", err)
	}
}

func TestLoadDatabaseConfigNeedsNoBroker(t *testing.T) {
	t.Setenv("DISPUTE_DATABASE_URL", "postgres://u:p@h/dispute")
	t.Setenv("DISPUTE_NATS_URL", "")
	d, err := LoadDatabaseConfig()
	if err != nil || d.DatabaseURL != "postgres://u:p@h/dispute" {
		t.Fatalf("got %+v %v", d, err)
	}
}

func TestSecretsAreHiddenInLogs(t *testing.T) {
	t.Setenv("DISPUTE_DATABASE_URL", "postgres://u:hunter2@h/dispute")
	t.Setenv("DISPUTE_NATS_URL", "nats://n:4222")
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if s := config.String(c); strings.Contains(s, "hunter2") {
		t.Fatalf("secret leaked: %s", s)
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
	raw, err := os.ReadFile("../../../../deploy/compose/docker-compose.dispute.yml")
	if err != nil {
		t.Fatal(err)
	}
	var f composeFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	svc, ok := f.Services["dispute"]
	if !ok {
		t.Fatal("no dispute service")
	}
	mig, ok := f.Services["dispute-migrate"]
	if !ok {
		t.Fatal("no dispute-migrate service")
	}
	if svc.Build.Args["SERVICE"] != "dispute" || !strings.HasSuffix(svc.Build.Dockerfile, "deploy/docker/Dockerfile.service") {
		t.Fatalf("build %+v", svc.Build)
	}
	if svc.Environment["TRUST_PRINCIPAL_HEADERS"] != "true" || svc.Environment["SERVICE_ADDR"] != ":8080" ||
		svc.Environment["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://otel-collector:4318" ||
		svc.Environment["DISPUTE_NATS_URL"] != "nats://nats:4222" {
		t.Fatalf("env %+v", svc.Environment)
	}
	for name, env := range map[string]map[string]string{"dispute": svc.Environment, "dispute-migrate": mig.Environment} {
		u := env["DISPUTE_DATABASE_URL"]
		if !strings.Contains(u, "@postgres:5432/dispute") || !strings.Contains(u, "${DISPUTE_DB_PASSWORD") {
			t.Fatalf("%s DISPUTE_DATABASE_URL = %q", name, u)
		}
	}
	if len(svc.Ports) != 1 || !strings.HasPrefix(svc.Ports[0], "127.0.0.1:") || !strings.HasSuffix(svc.Ports[0], ":8080") ||
		!strings.Contains(svc.Ports[0], "INVOICEFLOW_DISPUTE_PORT:-8082") {
		t.Fatalf("ports %v", svc.Ports)
	}
	if got := strings.Join(svc.Healthcheck.Test, " "); got != "CMD /app/service healthcheck" {
		t.Fatalf("healthcheck %q", got)
	}
	if len(mig.Command) != 1 || mig.Command[0] != "migrate" {
		t.Fatalf("migrate command %v", mig.Command)
	}
	if svc.DependsOn["dispute-migrate"].Condition != "service_completed_successfully" ||
		svc.DependsOn["postgres"].Condition != "service_healthy" ||
		svc.DependsOn["nats"].Condition != "service_healthy" ||
		mig.DependsOn["postgres"].Condition != "service_healthy" {
		t.Fatalf("depends_on %+v / %+v", svc.DependsOn, mig.DependsOn)
	}
}

func TestEnvExampleHasDisputePort(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/compose/env.example")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "INVOICEFLOW_DISPUTE_PORT=") {
		t.Fatal("env.example lacks INVOICEFLOW_DISPUTE_PORT")
	}
}
