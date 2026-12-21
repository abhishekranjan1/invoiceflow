package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/abhishekranjan1/invoiceflow/pkg/platform/config"
)

func setValid(t *testing.T) {
	t.Helper()
	t.Setenv("NOTIFICATION_DATABASE_URL", "postgres://u:p@h/notification")
	t.Setenv("NOTIFICATION_NATS_URL", "nats://n:4222")
	t.Setenv("NOTIFICATION_SMTP_ADDR", "mail:1025")
	t.Setenv("NOTIFICATION_FROM", "billing@example.test")
	t.Setenv("NOTIFICATION_DB_MAX_CONNS", "")
	t.Setenv("NOTIFICATION_OUTBOX_POLL_INTERVAL", "")
}

func TestLoadConfigReadsEveryName(t *testing.T) {
	setValid(t)
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.DatabaseURL != "postgres://u:p@h/notification" || c.NATSURL != "nats://n:4222" ||
		c.SMTPAddr != "mail:1025" || c.From != "billing@example.test" || c.DBMaxConns != 10 ||
		c.OutboxPollInterval != 500*time.Millisecond {
		t.Fatalf("got %+v", c)
	}
	if d := c.DB(); d.URL != c.DatabaseURL || d.MaxConns != 10 {
		t.Fatalf("db config %+v", d)
	}
	t.Setenv("NOTIFICATION_DB_MAX_CONNS", "25")
	if c, err = LoadConfig(); err != nil || c.DBMaxConns != 25 {
		t.Fatalf("override: %+v %v", c, err)
	}
}

func TestLoadConfigRequiresEachSetting(t *testing.T) {
	for _, name := range []string{"NOTIFICATION_DATABASE_URL", "NOTIFICATION_NATS_URL", "NOTIFICATION_SMTP_ADDR", "NOTIFICATION_FROM"} {
		setValid(t)
		t.Setenv(name, "")
		if _, err := LoadConfig(); err == nil || !strings.Contains(err.Error(), name) {
			t.Fatalf("%s: got %v", name, err)
		}
	}
}

func TestLoadDatabaseConfigNeedsOnlyTheDatabase(t *testing.T) {
	t.Setenv("NOTIFICATION_DATABASE_URL", "postgres://u:p@h/notification")
	t.Setenv("NOTIFICATION_NATS_URL", "")
	t.Setenv("NOTIFICATION_SMTP_ADDR", "")
	c, err := LoadDatabaseConfig()
	if err != nil || c.DatabaseURL == "" {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestDatabaseURLIsSecretInLogs(t *testing.T) {
	setValid(t)
	t.Setenv("NOTIFICATION_DATABASE_URL", "postgres://u:hunter2@h/notification")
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
		Image string `yaml:"image"`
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
	raw, err := os.ReadFile("../../../../deploy/compose/docker-compose.notification.yml")
	if err != nil {
		t.Fatal(err)
	}
	var f composeFile
	if err := yaml.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	ntf, mig, mp := f.Services["notification"], f.Services["notification-migrate"], f.Services["mailpit"]
	if ntf.Build.Args["SERVICE"] != "notification" || ntf.Build.Context != "../.." ||
		!strings.HasSuffix(ntf.Build.Dockerfile, "deploy/docker/Dockerfile.service") {
		t.Fatalf("build %+v", ntf.Build)
	}
	for name, env := range map[string]map[string]string{"notification": ntf.Environment, "notification-migrate": mig.Environment} {
		u := env["NOTIFICATION_DATABASE_URL"]
		if !strings.Contains(u, "notification:${NOTIFICATION_DB_PASSWORD") || !strings.Contains(u, "@postgres:5432/notification") {
			t.Fatalf("%s NOTIFICATION_DATABASE_URL = %q", name, u)
		}
	}
	if ntf.Environment["NOTIFICATION_SMTP_ADDR"] != "mailpit:1025" || ntf.Environment["NOTIFICATION_NATS_URL"] != "nats://nats:4222" ||
		ntf.Environment["NOTIFICATION_FROM"] == "" || ntf.Environment["SERVICE_ADDR"] != ":8080" {
		t.Fatalf("env %+v", ntf.Environment)
	}
	if len(mig.Command) != 1 || mig.Command[0] != "migrate" {
		t.Fatalf("migrate command %v", mig.Command)
	}
	if len(ntf.Ports) != 1 || ntf.Ports[0] != "127.0.0.1:${INVOICEFLOW_NOTIFICATION_PORT:-8084}:8080" {
		t.Fatalf("ports %v", ntf.Ports)
	}
	if got := strings.Join(ntf.Healthcheck.Test, " "); got != "CMD /app/service healthcheck" {
		t.Fatalf("healthcheck %q", got)
	}
	if ntf.DependsOn["notification-migrate"].Condition != "service_completed_successfully" ||
		ntf.DependsOn["postgres"].Condition != "service_healthy" || ntf.DependsOn["nats"].Condition != "service_healthy" ||
		mig.DependsOn["postgres"].Condition != "service_healthy" || ntf.DependsOn["mailpit"].Condition == "" {
		t.Fatalf("depends_on %+v / %+v", ntf.DependsOn, mig.DependsOn)
	}
	// Mailpit: pinned tag, web page and API published on loopback only, SMTP not published.
	if !strings.HasPrefix(mp.Image, "axllent/mailpit:v") {
		t.Fatalf("mailpit image %q is not pinned to a version tag", mp.Image)
	}
	if len(mp.Ports) != 1 || mp.Ports[0] != "127.0.0.1:${INVOICEFLOW_MAILPIT_PORT:-8025}:8025" {
		t.Fatalf("mailpit ports %v", mp.Ports)
	}
}

func TestEnvExampleHasNewPorts(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/compose/env.example")
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"INVOICEFLOW_NOTIFICATION_PORT=", "INVOICEFLOW_MAILPIT_PORT=", "NOTIFICATION_DB_PASSWORD="} {
		if !strings.Contains(string(raw), n) {
			t.Fatalf("env.example lacks %s", n)
		}
	}
}
