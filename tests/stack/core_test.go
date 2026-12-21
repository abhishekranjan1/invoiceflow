package stack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// composeDir is deploy/compose relative to this package.
const composeDir = "../../deploy/compose"

func readFile(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(composeDir, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return b
}

func readYAML(t *testing.T, rel string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := yaml.Unmarshal(readFile(t, rel), &m); err != nil {
		t.Fatalf("parse %s: %v", rel, err)
	}
	return m
}

func asMap(t *testing.T, v any, what string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s is not a mapping (got %T)", what, v)
	}
	return m
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func service(t *testing.T, file, name string) map[string]any {
	t.Helper()
	doc := readYAML(t, file)
	return asMap(t, asMap(t, doc["services"], "services")[name], "service "+name)
}

// assertLoopbackPorts fails when any published port of any service is not bound to 127.0.0.1.
func assertLoopbackPorts(t *testing.T, file string) {
	t.Helper()
	doc := readYAML(t, file)
	for name, s := range asMap(t, doc["services"], "services") {
		for _, p := range asList(asMap(t, s, name)["ports"]) {
			ps, ok := p.(string)
			if !ok || !strings.HasPrefix(ps, "127.0.0.1:") {
				t.Errorf("%s: service %s publishes %v, want a 127.0.0.1: prefix", file, name, p)
			}
		}
	}
}

func TestComposeProjectName(t *testing.T) {
	if got := readYAML(t, "docker-compose.yml")["name"]; got != "invoiceflow" {
		t.Fatalf("project name = %v, want invoiceflow", got)
	}
}

func TestPostgresService(t *testing.T) {
	s := service(t, "docker-compose.yml", "postgres")
	if img, _ := s["image"].(string); !strings.HasPrefix(img, "postgres:16") {
		t.Errorf("image = %v, want a postgres:16 tag", s["image"])
	}
	hc := asMap(t, s["healthcheck"], "postgres healthcheck")
	if !strings.Contains(strings.Join(toStrings(hc["test"]), " "), "pg_isready") {
		t.Errorf("healthcheck does not use pg_isready: %v", hc["test"])
	}
	ports := toStrings(s["ports"])
	if len(ports) != 1 || ports[0] != "127.0.0.1:${INVOICEFLOW_PG_PORT:-55433}:5432" {
		t.Errorf("ports = %v", ports)
	}
	var initMounted, volMounted bool
	for _, v := range toStrings(s["volumes"]) {
		if strings.Contains(v, "init.sql") && strings.Contains(v, "/docker-entrypoint-initdb.d/") {
			initMounted = true
		}
		if !strings.HasPrefix(v, ".") && !strings.HasPrefix(v, "/") && strings.Contains(v, ":/var/lib/postgresql") {
			volMounted = true
		}
	}
	if !initMounted {
		t.Error("init.sql is not mounted into /docker-entrypoint-initdb.d/")
	}
	if !volMounted {
		t.Error("no named volume for the data directory")
	}
	vols := asMap(t, readYAML(t, "docker-compose.yml")["volumes"], "top-level volumes")
	if _, ok := vols["postgres-data"]; !ok {
		t.Error("named volume postgres-data is not declared")
	}
}

func TestPostgresInitCreatesDatabases(t *testing.T) {
	sql := string(readFile(t, "postgres/init.sql"))
	for _, db := range []string{"invoice", "dispute", "collections", "notification"} {
		if !strings.Contains(sql, "CREATE DATABASE "+db+" OWNER "+db) {
			t.Errorf("init.sql does not create database %s owned by role %s", db, db)
		}
		if !strings.Contains(sql, "CREATE ROLE "+db+" LOGIN") {
			t.Errorf("init.sql does not create login role %s", db)
		}
	}
	if strings.Count(sql, "\\getenv") != 4 {
		t.Error("init.sql must read the four passwords from the environment with \\getenv")
	}
}

func TestPostgresPasswordsPassedToContainer(t *testing.T) {
	env := toStrings(service(t, "docker-compose.yml", "postgres")["environment"])
	joined := strings.Join(env, "\n")
	for _, v := range []string{"INVOICE_DB_PASSWORD", "DISPUTE_DB_PASSWORD", "COLLECTIONS_DB_PASSWORD", "NOTIFICATION_DB_PASSWORD"} {
		if !strings.Contains(joined, v) {
			t.Errorf("postgres environment lacks %s", v)
		}
	}
}

func TestNatsService(t *testing.T) {
	s := service(t, "docker-compose.yml", "nats")
	if img, _ := s["image"].(string); !strings.HasPrefix(img, "nats:2") {
		t.Errorf("image = %v, want a nats:2 tag", s["image"])
	}
	cmd := strings.Join(toStrings(s["command"]), " ")
	if !strings.Contains(cmd, "-js") || !strings.Contains(cmd, "-m 8222") {
		t.Errorf("command %q must enable JetStream (-js) and monitoring (-m 8222)", cmd)
	}
	if _, ok := s["healthcheck"]; !ok {
		t.Error("nats has no healthcheck")
	}
	if len(toStrings(s["ports"])) == 0 {
		t.Error("nats publishes no ports")
	}
}

func TestCorePortsLoopbackOnly(t *testing.T) {
	assertLoopbackPorts(t, "docker-compose.yml")
}

func TestNeverPublishesHostPort5432(t *testing.T) {
	for _, p := range toStrings(service(t, "docker-compose.yml", "postgres")["ports"]) {
		if strings.HasPrefix(p, "127.0.0.1:5432:") || strings.HasPrefix(p, "5432:") {
			t.Errorf("publishes host port 5432: %s", p)
		}
	}
	if !strings.Contains(string(readFile(t, "env.example")), "INVOICEFLOW_PG_PORT=55433") {
		t.Error("env.example must set INVOICEFLOW_PG_PORT=55433")
	}
}

func TestEnvExample(t *testing.T) {
	env := string(readFile(t, "env.example"))
	for _, k := range []string{"INVOICEFLOW_PG_PORT", "INVOICE_DB_PASSWORD", "DISPUTE_DB_PASSWORD",
		"COLLECTIONS_DB_PASSWORD", "NOTIFICATION_DB_PASSWORD", "INVOICEFLOW_NATS_PORT"} {
		if !strings.Contains(env, k+"=") {
			t.Errorf("env.example lacks %s", k)
		}
	}
}

func toStrings(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
	case map[string]any:
		for k, e := range x {
			out = append(out, k+"="+toString(e))
		}
	}
	return out
}

func toString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
