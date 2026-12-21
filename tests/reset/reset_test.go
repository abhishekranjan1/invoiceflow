package reset

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const root = "../.."

var createTable = regexp.MustCompile(`(?im)^\s*CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-z_][a-z0-9_]*)`)

func read(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(b)
}

// createdTables lists every table the services' up migrations create, per service.
func createdTables(t *testing.T) map[string][]string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "services", "*", "migrations", "*.up.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no migrations found (err %v)", err)
	}
	out := map[string][]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		svc := filepath.Base(filepath.Dir(filepath.Dir(f)))
		for _, m := range createTable.FindAllStringSubmatch(string(b), -1) {
			if m[1] != "schema_migrations" {
				out[svc] = append(out[svc], m[1])
			}
		}
	}
	return out
}

func word(name string) *regexp.Regexp {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`)
}

func TestResetNamesEveryTableTheServicesCreate(t *testing.T) {
	sql := read(t, "scripts/reset/reset.sql")
	tables := createdTables(t)
	if len(tables) != 4 {
		t.Fatalf("expected tables from 4 services, found %v", tables)
	}
	for svc, names := range tables {
		for _, name := range names {
			if !word(name).MatchString(sql) {
				t.Errorf("reset.sql does not name %s.%s", svc, name)
			}
		}
	}
}

func TestResetSQLShape(t *testing.T) {
	sql := read(t, "scripts/reset/reset.sql")
	if !regexp.MustCompile(`(?is)TRUNCATE\s+TABLE.*RESTART\s+IDENTITY\s+CASCADE`).MatchString(sql) {
		t.Error("reset.sql must TRUNCATE ... RESTART IDENTITY CASCADE")
	}
	if got := len(word("dispute_audit").FindAllString(sql, -1)); got != 1 {
		t.Errorf("dispute_audit is named %d times in reset.sql, want exactly 1", got)
	}
	if strings.Contains(sql, "schema_migrations") {
		t.Error("reset.sql must not touch schema_migrations")
	}
	if regexp.MustCompile(`(?i)DISABLE\s+TRIGGER|session_replication_role`).MatchString(sql) {
		t.Error("reset.sql must not switch triggers off; TRUNCATE does not fire row triggers")
	}
}

func TestResetScript(t *testing.T) {
	sh := read(t, "scripts/demo-reset.sh")
	for _, want := range []string{"make seed", "GO_NETWORK=host", "docker compose", "reset.sql", "exec -T postgres psql"} {
		if !strings.Contains(sh, want) {
			t.Errorf("demo-reset.sh does not contain %q", want)
		}
	}
	for _, db := range []string{"invoice", "dispute", "collections", "notification"} {
		if !word(db).MatchString(sh) {
			t.Errorf("demo-reset.sh does not name database %s", db)
		}
	}
}

func TestResetScriptSyntax(t *testing.T) {
	// A cheap guard that the script is not left half written.
	sh := read(t, "scripts/demo-reset.sh")
	if !strings.HasPrefix(sh, "#!/usr/bin/env bash\n") || !strings.Contains(sh, "set -euo pipefail") {
		t.Error("demo-reset.sh must start with the bash shebang and set -euo pipefail")
	}
}
