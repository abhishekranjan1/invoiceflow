package main

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
)

func TestLoadConfigRequiresNATSURL(t *testing.T) {
	t.Setenv("INVOICE_DATABASE_URL", "postgres://u:p@h/invoice")
	t.Setenv("INVOICE_NATS_URL", "")
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "INVOICE_NATS_URL") {
		t.Fatalf("want a missing INVOICE_NATS_URL error, got %v", err)
	}
	// The migration job has no broker and must not need one.
	if _, err := LoadDatabaseConfig(); err != nil {
		t.Fatalf("LoadDatabaseConfig: %v", err)
	}
}

func TestLoadConfigRequiresDatabaseURL(t *testing.T) {
	t.Setenv("INVOICE_DATABASE_URL", "")
	_, err := LoadConfig()
	if err == nil || !strings.Contains(err.Error(), "INVOICE_DATABASE_URL") {
		t.Fatalf("want a missing INVOICE_DATABASE_URL error, got %v", err)
	}
}

func TestLoadConfigDefaultsAndDBConfig(t *testing.T) {
	t.Setenv("INVOICE_DATABASE_URL", "postgres://u:p@h/invoice")
	t.Setenv("INVOICE_DB_MAX_CONNS", "")
	t.Setenv("INVOICE_NATS_URL", "nats://nats:4222")
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != "postgres://u:p@h/invoice" || c.DBMaxConns != 10 {
		t.Fatalf("got %+v", c)
	}
	d := c.DB()
	if d.URL != c.DatabaseURL || d.MaxConns != 10 {
		t.Fatalf("db config %+v", d)
	}
	t.Setenv("INVOICE_DB_MAX_CONNS", "25")
	if c, err = LoadConfig(); err != nil || c.DBMaxConns != 25 {
		t.Fatalf("override: %+v %v", c, err)
	}
}

func TestLoadConfigRejectsBadMaxConns(t *testing.T) {
	t.Setenv("INVOICE_DATABASE_URL", "postgres://u:p@h/invoice")
	t.Setenv("INVOICE_NATS_URL", "nats://nats:4222")
	t.Setenv("INVOICE_DB_MAX_CONNS", "many")
	if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), "INVOICE_DB_MAX_CONNS") {
		t.Fatalf("got %v", err)
	}
}

func TestDatabaseURLIsSecretInLogs(t *testing.T) {
	t.Setenv("INVOICE_DATABASE_URL", "postgres://u:hunter2@h/invoice")
	t.Setenv("INVOICE_NATS_URL", "nats://nats:4222")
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
	raw, err := os.ReadFile("../../../../deploy/compose/docker-compose.invoice.yml")
	if err != nil {
		t.Fatal(err)
	}
	var f composeFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	inv, ok := f.Services["invoice"]
	if !ok {
		t.Fatal("no invoice service")
	}
	mig, ok := f.Services["invoice-migrate"]
	if !ok {
		t.Fatal("no invoice-migrate service")
	}
	if inv.Build.Args["SERVICE"] != "invoice" || !strings.HasSuffix(inv.Build.Dockerfile, "deploy/docker/Dockerfile.service") {
		t.Fatalf("build %+v", inv.Build)
	}
	if inv.Environment["TRUST_PRINCIPAL_HEADERS"] != "true" || inv.Environment["SERVICE_ADDR"] != ":8080" ||
		inv.Environment["OTEL_EXPORTER_OTLP_ENDPOINT"] != "http://otel-collector:4318" ||
		inv.Environment["INVOICE_NATS_URL"] != "nats://nats:4222" {
		t.Fatalf("env %+v", inv.Environment)
	}
	for name, env := range map[string]map[string]string{"invoice": inv.Environment, "invoice-migrate": mig.Environment} {
		u := env["INVOICE_DATABASE_URL"]
		if !strings.Contains(u, "@postgres:5432/invoice") || !strings.Contains(u, "${INVOICE_DB_PASSWORD") {
			t.Fatalf("%s INVOICE_DATABASE_URL = %q", name, u)
		}
	}
	if len(inv.Ports) != 1 || !strings.HasPrefix(inv.Ports[0], "127.0.0.1:") || !strings.HasSuffix(inv.Ports[0], ":8080") ||
		!strings.Contains(inv.Ports[0], "INVOICEFLOW_INVOICE_PORT:-8081") {
		t.Fatalf("ports %v", inv.Ports)
	}
	if got := strings.Join(inv.Healthcheck.Test, " "); got != "CMD /app/service healthcheck" {
		t.Fatalf("healthcheck %q", got)
	}
	if len(mig.Command) != 1 || mig.Command[0] != "migrate" {
		t.Fatalf("migrate command %v", mig.Command)
	}
	if inv.DependsOn["invoice-migrate"].Condition != "service_completed_successfully" ||
		inv.DependsOn["postgres"].Condition != "service_healthy" ||
		inv.DependsOn["nats"].Condition != "service_healthy" ||
		mig.DependsOn["postgres"].Condition != "service_healthy" {
		t.Fatalf("depends_on %+v / %+v", inv.DependsOn, mig.DependsOn)
	}
}

func TestEnvExampleHasInvoicePort(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/compose/env.example")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "INVOICEFLOW_INVOICE_PORT=") {
		t.Fatal("env.example lacks INVOICEFLOW_INVOICE_PORT")
	}
}
