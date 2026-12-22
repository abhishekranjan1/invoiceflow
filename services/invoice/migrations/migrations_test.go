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

var createRe = regexp.MustCompile(`CREATE TABLE (\w+)`)

func TestUpCreatesTables(t *testing.T) {
	up := read(t, "0001_init.up.sql")
	var got []string
	for _, m := range createRe.FindAllStringSubmatch(up, -1) {
		got = append(got, m[1])
	}
	sort.Strings(got)
	want := []string{"customers", "idempotency_keys", "invoice_lines", "invoices", "payments"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("tables %v, want %v", got, want)
	}
	if !strings.Contains(up, "CREATE TABLE invoices") {
		t.Fatal("invoices table missing")
	}
}

func TestUpConstraints(t *testing.T) {
	up := read(t, "0001_init.up.sql")
	if !strings.Contains(up, "CHECK (amount_minor >= 0)") {
		t.Error("amount check constraint missing")
	}
	if !strings.Contains(up, "UNIQUE (tenant_id, number)") {
		t.Error("unique (tenant_id, number) missing")
	}
	if !strings.Contains(up, "(tenant_id, customer_id, status, due_date)") {
		t.Error("list index missing")
	}
	// every table carries tenant, created_at and version
	for _, block := range strings.Split(up, "CREATE TABLE ")[1:] {
		name := strings.Fields(block)[0]
		body := block[:strings.Index(block, ");")]
		cols := []string{"tenant_id", "created_at", "version"}
		if name == "idempotency_keys" {
			// the platform idempotency store owns this shape; it has no version column
			cols = []string{"tenant_id", "created_at"}
		}
		for _, col := range cols {
			if !strings.Contains(body, col) {
				t.Errorf("table %s lacks column %s", name, col)
			}
		}
	}
}

func TestDownDropsEveryTable(t *testing.T) {
	up, down := read(t, "0001_init.up.sql"), read(t, "0001_init.down.sql")
	last := -1
	_ = last
	for _, m := range createRe.FindAllStringSubmatch(up, -1) {
		if !strings.Contains(down, "DROP TABLE IF EXISTS "+m[1]) {
			t.Errorf("down does not drop %s", m[1])
		}
	}
	// reverse order: children are dropped before parents
	if strings.Index(down, "DROP TABLE IF EXISTS invoice_lines") > strings.Index(down, "DROP TABLE IF EXISTS invoices") {
		t.Error("invoice_lines must be dropped before invoices")
	}
	if strings.Index(down, "DROP TABLE IF EXISTS invoices") > strings.Index(down, "DROP TABLE IF EXISTS customers") {
		t.Error("invoices must be dropped before customers")
	}
}

func TestCreditsMigration(t *testing.T) {
	up, down := read(t, "0002_credits.up.sql"), read(t, "0002_credits.down.sql")
	for _, want := range []string{"CREATE TABLE credits", "CREATE TABLE processed_events", "UNIQUE (tenant_id, dispute_id)",
		"CHECK (amount_minor > 0)", "REFERENCES invoices (id)"} {
		if !strings.Contains(up, want) {
			t.Errorf("0002 up lacks %q", want)
		}
	}
	// Expand only: no destructive statement in the up migration.
	for _, bad := range []string{"DROP ", "ALTER TABLE", "TRUNCATE", "DELETE "} {
		if strings.Contains(strings.ToUpper(up), bad) {
			t.Errorf("0002 up is not expand-only: contains %q", bad)
		}
	}
	for _, tbl := range []string{"credits", "processed_events"} {
		if !strings.Contains(down, "DROP TABLE IF EXISTS "+tbl) {
			t.Errorf("0002 down does not drop %s", tbl)
		}
	}
}
