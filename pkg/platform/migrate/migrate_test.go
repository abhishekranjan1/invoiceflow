package migrate

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

func fsOf(names ...string) fstest.MapFS {
	m := fstest.MapFS{}
	for _, n := range names {
		m["migrations/"+n] = &fstest.MapFile{Data: []byte("select 1;")}
	}
	return m
}

func TestLintAcceptsConsecutivePairs(t *testing.T) {
	f := fsOf("0001_init.up.sql", "0001_init.down.sql", "0002_add_x.up.sql", "0002_add_x.down.sql")
	if err := Lint(f, "migrations"); err != nil {
		t.Fatal(err)
	}
}

func TestLintMissingDirIsAnError(t *testing.T) {
	if err := Lint(fsOf(), "migrations"); err == nil {
		// an absent directory is an error; an empty one cannot exist in MapFS
		t.Fatal("missing dir should be an error")
	}
}

func TestLintProblems(t *testing.T) {
	cases := map[string]struct {
		files []string
		want  string
	}{
		"missing down":     {[]string{"0001_a.up.sql"}, "0001"},
		"missing up":       {[]string{"0001_a.down.sql"}, "0001"},
		"gap":              {[]string{"0001_a.up.sql", "0001_a.down.sql", "0003_b.up.sql", "0003_b.down.sql"}, "0002"},
		"bad name":         {[]string{"init.up.sql", "init.down.sql"}, "init"},
		"does not start 1": {[]string{"0002_a.up.sql", "0002_a.down.sql"}, "0001"},
		"name mismatch":    {[]string{"0001_a.up.sql", "0001_b.down.sql"}, "0001"},
		"duplicate number": {[]string{"0001_a.up.sql", "0001_a.down.sql", "0001_b.up.sql", "0001_b.down.sql"}, "0001"},
	}
	for name, c := range cases {
		err := Lint(fsOf(c.files...), "migrations")
		if err == nil {
			t.Errorf("%s: want error", name)
			continue
		}
		if !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: error %q lacks %q", name, err, c.want)
		}
	}
}

func TestSubcommandIgnoresOtherArgs(t *testing.T) {
	for _, args := range [][]string{nil, {}, {"serve"}} {
		handled, err := Subcommand(args, "", fsOf(), "migrations")
		if handled || err != nil {
			t.Fatalf("args %v: handled=%v err=%v", args, handled, err)
		}
	}
}

func TestSubcommandMigrateLintsFirst(t *testing.T) {
	handled, err := Subcommand([]string{"migrate"}, "postgres://unused", fsOf("0001_a.up.sql"), "migrations")
	if !handled || err == nil || !strings.Contains(err.Error(), "0001") {
		t.Fatalf("handled=%v err=%v", handled, err)
	}
}

func TestRunRejectsBadMigrationsBeforeConnecting(t *testing.T) {
	err := Run(context.Background(), "postgres://127.0.0.1:1/none", fsOf("0001_a.up.sql"), "migrations")
	if err == nil || !strings.Contains(err.Error(), "0001") {
		t.Fatalf("%v", err)
	}
}

func TestRunStopsWhenContextDone(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := fsOf("0001_a.up.sql", "0001_a.down.sql")
	if err := Run(ctx, "postgres://127.0.0.1:1/none", f, "migrations"); err == nil {
		t.Fatal("want error")
	}
}

func TestDriverURL(t *testing.T) {
	cases := map[string]string{
		"postgres://u:p@h:5432/d?sslmode=disable": "pgx5://u:p@h:5432/d?sslmode=disable",
		"postgresql://u@h/d":                      "pgx5://u@h/d",
		"pgx5://u@h/d":                            "pgx5://u@h/d",
	}
	for in, want := range cases {
		if got := driverURL(in); got != want {
			t.Errorf("%s -> %s want %s", in, got, want)
		}
	}
}
