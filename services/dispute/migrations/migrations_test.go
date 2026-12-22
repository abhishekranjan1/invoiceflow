package migrations

import (
	"io/fs"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func read(t *testing.T, name string) string {
	t.Helper()
	b, err := fs.ReadFile(FS, name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

func TestFilesAreEmbeddedAsPairs(t *testing.T) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	want := "0001_init.down.sql,0001_init.up.sql,0002_outbox.down.sql,0002_outbox.up.sql,0003_list_order.down.sql,0003_list_order.up.sql"
	if got := strings.Join(names, ","); got != want {
		t.Fatalf("embedded files = %s, want %s", got, want)
	}
}

func TestUpCreatesTablesIndexAndTrigger(t *testing.T) {
	up := read(t, "0001_init.up.sql")
	for _, table := range []string{"disputes", "dispute_notes", "dispute_audit", "idempotency_keys"} {
		if !regexp.MustCompile(`(?i)CREATE TABLE\s+` + table + `\s*\(`).MatchString(up) {
			t.Errorf("up does not create table %s", table)
		}
	}
	idx := regexp.MustCompile(`(?is)CREATE UNIQUE INDEX one_active_dispute_per_invoice\s+ON disputes\s*\(\s*tenant_id\s*,\s*invoice_id\s*\)\s+WHERE\s+state\s*<>\s*'resolved'`)
	if !idx.MatchString(up) {
		t.Error("partial unique index one_active_dispute_per_invoice on disputes (tenant_id, invoice_id) where state is not resolved is missing")
	}
	for _, want := range []string{"BEFORE UPDATE OR DELETE ON dispute_audit", "RAISE EXCEPTION"} {
		if !strings.Contains(strings.ToUpper(up), strings.ToUpper(want)) {
			t.Errorf("up lacks %q", want)
		}
	}
	if !regexp.MustCompile(`(?i)amount_minor\s+BIGINT`).MatchString(up) {
		t.Error("amount_minor must be a BIGINT column")
	}
	if !regexp.MustCompile(`(?is)idempotency_keys\s*\(.*PRIMARY KEY\s*\(\s*tenant_id\s*,\s*key\s*\)`).MatchString(up) {
		t.Error("idempotency_keys primary key (tenant_id, key) missing")
	}
	for _, col := range []string{"request_hash", "content_type", "body"} {
		if !strings.Contains(up, col) {
			t.Errorf("idempotency_keys lacks %s", col)
		}
	}
}

func TestEveryTableHasTenantAndStateIsConstrained(t *testing.T) {
	up := read(t, "0001_init.up.sql")
	if n := strings.Count(up, "tenant_id"); n < 5 {
		t.Errorf("tenant_id appears %d times, want it on every table and the index", n)
	}
	if !strings.Contains(up, "CHECK (state IN ('open', 'under_review', 'resolved'))") {
		t.Error("state check constraint missing")
	}
	if !strings.Contains(up, "CHECK (outcome IN ('upheld', 'rejected', 'settled'))") {
		t.Error("outcome check constraint missing")
	}
}

func TestDownDropsWhatUpCreates(t *testing.T) {
	for _, n := range []string{"0001_init", "0002_outbox"} {
		checkDown(t, read(t, n+".up.sql"), read(t, n+".down.sql"))
	}
}

func checkDown(t *testing.T, up, down string) {
	t.Helper()
	creates := regexp.MustCompile(`(?i)CREATE (?:UNIQUE )?(TABLE|INDEX|TRIGGER|FUNCTION)\s+(\w+)`).FindAllStringSubmatch(up, -1)
	if len(creates) == 0 {
		t.Fatal("up creates nothing")
	}
	for _, m := range creates {
		kind, name := strings.ToUpper(m[1]), m[2]
		if kind == "TRIGGER" || kind == "INDEX" {
			continue // dropped together with their table
		}
		if !regexp.MustCompile(`(?i)DROP ` + kind + `\s+(IF EXISTS\s+)?` + name + `\b`).MatchString(down) {
			t.Errorf("down does not drop %s %s", kind, name)
		}
	}
}

func TestOutboxMigrationMatchesPlatformTable(t *testing.T) {
	up := read(t, "0002_outbox.up.sql")
	for _, want := range []string{
		"CREATE TABLE outbox (",
		"id           bigserial   PRIMARY KEY",
		"envelope     jsonb       NOT NULL",
		"published_at timestamptz",
		"attempts     integer     NOT NULL DEFAULT 0",
		"last_error   text",
		"CREATE INDEX outbox_pending_idx ON outbox (id) WHERE published_at IS NULL",
	} {
		if !strings.Contains(up, want) {
			t.Errorf("0002 up lacks %q", want)
		}
	}
	if !regexp.MustCompile(`(?is)CREATE TABLE processed_events\s*\(.*PRIMARY KEY\s*\(\s*event_id\s*,\s*consumer\s*\)`).MatchString(up) {
		t.Error("processed_events with primary key (event_id, consumer) missing")
	}
	if !strings.Contains(up, "processed_at") {
		t.Error("processed_events lacks processed_at")
	}
}

func TestListOrderIndexIsAdditive(t *testing.T) {
	up, down := read(t, "0003_list_order.up.sql"), read(t, "0003_list_order.down.sql")
	if !regexp.MustCompile(`(?is)CREATE INDEX disputes_by_created\s+ON disputes\s*\(\s*tenant_id\s*,\s*created_at DESC\s*,\s*id DESC\s*\)`).MatchString(up) {
		t.Error("index disputes_by_created on (tenant_id, created_at DESC, id DESC) missing")
	}
	if regexp.MustCompile(`(?i)\b(DROP|ALTER|UPDATE|DELETE)\b`).MatchString(up) {
		t.Error("an expand-only migration must not drop, alter or rewrite anything")
	}
	if !regexp.MustCompile(`(?i)DROP INDEX\s+(IF EXISTS\s+)?disputes_by_created\b`).MatchString(down) {
		t.Error("down does not drop disputes_by_created")
	}
}
