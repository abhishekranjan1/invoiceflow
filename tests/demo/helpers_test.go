package demo

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The demo scripts need Docker and a running stack, so these tests run them against stand-in
// curl, docker and make programs placed ahead of the real ones on PATH.

const fakeCurl = `#!/usr/bin/env bash
# Stand-in curl. Reads rules from $FAKE_RULES, one per line:
#   METHOD|URL substring|uses (1 or *)|status|content type|extra header or -|body
# The first rule that matches and still has uses left answers. Every call is logged.
method=GET; hdr=""; out=""; url=""; data=""
while [ $# -gt 0 ]; do
  case "$1" in
    -X) method="$2"; shift 2 ;;
    -D) hdr="$2"; shift 2 ;;
    -o) out="$2"; shift 2 ;;
    -w|-H) shift 2 ;;
    -d) data="$2"; shift 2 ;;
    -*) shift ;;
    *) url="$1"; shift ;;
  esac
done
echo "$method $url $data" >>"$FAKE_STATE/log"
n=0
while IFS='|' read -r m sub uses status ctype extra body; do
  n=$((n+1))
  [ "$m" = "$method" ] || continue
  case "$url" in *"$sub"*) ;; *) continue ;; esac
  used=$(cat "$FAKE_STATE/used.$n" 2>/dev/null || echo 0)
  if [ "$uses" != "*" ] && [ "$used" -ge "$uses" ]; then continue; fi
  echo $((used+1)) >"$FAKE_STATE/used.$n"
  [ -z "$hdr" ] || { printf 'HTTP/1.1 %s\r\nContent-Type: %s\r\n' "$status" "$ctype" >"$hdr"; [ "$extra" = "-" ] || printf '%s\r\n' "$extra" >>"$hdr"; printf '\r\n' >>"$hdr"; }
  [ -z "$out" ] || printf '%s' "$body" >"$out"
  printf '%s' "$status"
  exit 0
done <"$FAKE_RULES"
echo "fake curl: no rule for $method $url" >&2
exit 22
`

const fakeDocker = `#!/usr/bin/env bash
echo "docker $*" >>"$FAKE_STATE/log"
cat "$FAKE_DOCKER_OUT"
exit "${FAKE_DOCKER_CODE:-0}"
`

const fakeMake = `#!/usr/bin/env bash
echo "make $*" >>"$FAKE_STATE/log"
case "$1" in
  test-feature) cat "$FAKE_FEATURE_OUT"; exit "${FAKE_FEATURE_CODE:-0}" ;;
  *) exit 0 ;;
esac
`

// rule builds one fake curl rule line.
func rule(method, sub, uses string, status int, ctype, extra, body string) string {
	if extra == "" {
		extra = "-"
	}
	return strings.Join([]string{method, sub, uses, fmt.Sprint(status), ctype, extra, body}, "|")
}

type result struct {
	out  string
	code int
	log  string
}

type env struct {
	rules       []string
	dockerOut   string
	dockerCode  string
	featureOut  string
	featureCode string
	extraEnv    []string
}

// run executes the real script (never a copy) with the stand-ins ahead on PATH.
func run(t *testing.T, script string, e env) result {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	state := filepath.Join(dir, "state")
	for _, d := range []string{bin, state} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, content string, mode os.FileMode) {
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(bin, "curl"), fakeCurl, 0o755)
	write(filepath.Join(bin, "docker"), fakeDocker, 0o755)
	write(filepath.Join(bin, "make"), fakeMake, 0o755)
	write(filepath.Join(dir, "rules"), strings.Join(e.rules, "\n")+"\n", 0o644)
	write(filepath.Join(dir, "docker.out"), e.dockerOut, 0o644)
	write(filepath.Join(dir, "feature.out"), e.featureOut, 0o644)

	path, err := filepath.Abs(filepath.Join("..", "..", "scripts", script))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", path)
	cmd.Env = append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"FAKE_RULES="+filepath.Join(dir, "rules"),
		"FAKE_STATE="+state,
		"FAKE_DOCKER_OUT="+filepath.Join(dir, "docker.out"),
		"FAKE_DOCKER_CODE="+e.dockerCode,
		"FAKE_FEATURE_OUT="+filepath.Join(dir, "feature.out"),
		"FAKE_FEATURE_CODE="+e.featureCode,
		"MAIL_WAIT_SECONDS=2", "MAIL_POLL_SECONDS=1",
	)
	cmd.Env = append(cmd.Env, e.extraEnv...)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	code := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("cannot run %s: %v", script, err)
		}
		code = ee.ExitCode()
	}
	logb, _ := os.ReadFile(filepath.Join(state, "log"))
	return result{out: buf.String(), code: code, log: string(logb)}
}

func mustPass(t *testing.T, r result, want string) {
	t.Helper()
	if r.code != 0 || !strings.Contains(r.out, want) {
		t.Fatalf("want exit 0 with %q, got exit %d:\n%s", want, r.code, r.out)
	}
}

func mustFail(t *testing.T, r result, reason string) {
	t.Helper()
	if r.code == 0 {
		t.Fatalf("want a non-zero exit mentioning %q, got exit 0:\n%s", reason, r.out)
	}
	if !strings.Contains(r.out, "FAIL:") || !strings.Contains(r.out, reason) {
		t.Fatalf("want a FAIL line mentioning %q, got exit %d:\n%s", reason, r.code, r.out)
	}
}
