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
	want := "deliveries,outbox,processed_commands,processed_events"
	if got != want {
		t.Fatalf("tables %s, want %s", got, want)
	}
	if !strings.Contains(up, "CREATE TABLE deliveries") {
		t.Fatal("deliveries table missing")
	}
}

func TestDeliveriesShape(t *testing.T) {
	up := read(t, "0001_init.up.sql")
	block := tableBlock(t, up, "deliveries")
	for _, col := range []string{"id ", "tenant_id", "command_id", "invoice_id", "step", "recipient_masked", "status", "error", "sent_at"} {
		if !strings.Contains(block, col) {
			t.Errorf("deliveries lacks column %s", col)
		}
	}
	if !regexp.MustCompile(`command_id\s+text\s+NOT NULL UNIQUE`).MatchString(block) {
		t.Error("command_id must be unique")
	}
	pc := tableBlock(t, up, "processed_commands")
	if !regexp.MustCompile(`command_id\s+text\s+PRIMARY KEY`).MatchString(pc) || !strings.Contains(pc, "processed_at") {
		t.Error("processed_commands needs command_id primary key and processed_at")
	}
	if !strings.Contains(up, "PRIMARY KEY (event_id, consumer)") {
		t.Error("processed_events primary key missing")
	}
}

func TestDownDropsExactlyWhatUpCreates(t *testing.T) {
	up, down := read(t, "0001_init.up.sql"), read(t, "0001_init.down.sql")
	if a, b := strings.Join(names(createRe, up), ","), strings.Join(names(dropRe, down), ","); a != b {
		t.Fatalf("up creates %s, down drops %s", a, b)
	}
}
