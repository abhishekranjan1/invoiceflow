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
	b, err := fs.ReadFile(Files, name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(b)
}

var (
	createRe = regexp.MustCompile(`CREATE TABLE (\w+)`)
	dropRe   = regexp.MustCompile(`DROP TABLE IF EXISTS (\w+)`)
)

func names(re *regexp.Regexp, sql string) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(sql, -1) {
		out = append(out, m[1])
	}
	sort.Strings(out)
	return out
}

// tableBlock returns the text of one CREATE TABLE statement, failing cleanly when it is absent.
func tableBlock(t *testing.T, sql, table string) string {
	t.Helper()
	i := strings.Index(sql, "CREATE TABLE "+table+" ")
	if i < 0 {
		t.Fatalf("table %s missing", table)
	}
	rest := sql[i:]
	return rest[:strings.Index(rest, ");")]
}

func TestUpCreatesTables(t *testing.T) {
	up := read(t, "0001_init.up.sql")
	got := strings.Join(names(createRe, up), ",")
	want := "outbox,processed_events,reminder_plans,reminders"
	if got != want {
		t.Fatalf("tables %s, want %s", got, want)
	}
}

func TestPlansAreUniquePerInvoiceAndTenant(t *testing.T) {
	plans := tableBlock(t, read(t, "0001_init.up.sql"), "reminder_plans")
	if !strings.Contains(plans, "UNIQUE (tenant_id, invoice_id)") {
		t.Error("reminder_plans must be unique on (tenant_id, invoice_id)")
	}
}

func TestRemindersShape(t *testing.T) {
	r := tableBlock(t, read(t, "0001_init.up.sql"), "reminders")
	for _, col := range []string{"plan_id", "step", "due_at", "state", "suppression_reason", "lease_until", "attempts", "tenant_id", "version"} {
		if !strings.Contains(r, col) {
			t.Errorf("reminders lacks column %s", col)
		}
	}
	for _, state := range []string{"scheduled", "sending", "sent", "suppressed", "failed"} {
		if !strings.Contains(r, "'"+state+"'") {
			t.Errorf("state %s missing from the check constraint", state)
		}
	}
}

func TestRunnerIndex(t *testing.T) {
	up := read(t, "0001_init.up.sql")
	if !strings.Contains(up, "CREATE INDEX reminders_due_idx ON reminders (state, due_at)") {
		t.Error("reminders_due_idx on (state, due_at) missing")
	}
}

func TestInboxPrimaryKey(t *testing.T) {
	if !strings.Contains(read(t, "0001_init.up.sql"), "PRIMARY KEY (event_id, consumer)") {
		t.Error("processed_events primary key missing")
	}
}

func TestDownDropsExactlyWhatUpCreates(t *testing.T) {
	up, down := read(t, "0001_init.up.sql"), read(t, "0001_init.down.sql")
	if a, b := strings.Join(names(createRe, up), ","), strings.Join(names(dropRe, down), ","); a != b {
		t.Fatalf("up creates %s, down drops %s", a, b)
	}
	if strings.Index(down, "DROP TABLE IF EXISTS reminders;") > strings.Index(down, "DROP TABLE IF EXISTS reminder_plans") {
		t.Error("reminders must be dropped before reminder_plans")
	}
}

func TestReminderListIndexIsAdditive(t *testing.T) {
	up, down := read(t, "0002_reminder_list_order.up.sql"), read(t, "0002_reminder_list_order.down.sql")
	if !regexp.MustCompile(`(?is)CREATE INDEX reminders_list_idx\s+ON reminders\s*\(\s*tenant_id\s*,\s*due_at DESC\s*,\s*id DESC\s*\)`).MatchString(up) {
		t.Error("index reminders_list_idx on (tenant_id, due_at DESC, id DESC) missing")
	}
	if regexp.MustCompile(`(?i)\b(DROP|ALTER|UPDATE|DELETE)\b`).MatchString(up) {
		t.Error("an expand-only migration must not drop, alter or rewrite anything")
	}
	if !regexp.MustCompile(`(?i)DROP INDEX\s+(IF EXISTS\s+)?reminders_list_idx\b`).MatchString(down) {
		t.Error("down does not drop reminders_list_idx")
	}
}
