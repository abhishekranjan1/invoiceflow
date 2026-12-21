package invoiceflow

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The scaffold test guards the repository contract: the module path and the
// Makefile targets that the demo, CI and other tasks rely on.

func TestMakefileHasRequiredTargets(t *testing.T) {
	raw, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatalf("cannot read Makefile: %v", err)
	}
	required := []string{
		"up", "down", "test", "lint", "seed", "test-integration", "test-feature",
		"demo-reset", "demo-check", "events-tail", "docker-test",
	}
	for _, name := range required {
		re := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(name) + `:`)
		if !re.Match(raw) {
			t.Errorf("Makefile has no target %q", name)
		}
	}
}

func TestMakefileGoVariable(t *testing.T) {
	raw, err := os.ReadFile("Makefile")
	if err != nil {
		t.Fatalf("cannot read Makefile: %v", err)
	}
	if !strings.Contains(string(raw), "scripts/go-container.sh") {
		t.Error("Makefile does not fall back to scripts/go-container.sh")
	}
	if !strings.Contains(string(raw), "CONTAINER") {
		t.Error("Makefile does not support CONTAINER=1")
	}
}

func TestModulePath(t *testing.T) {
	raw, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatalf("cannot read go.mod: %v", err)
	}
	const want = "module github.com/abhishekranjan1/invoiceflow"
	first := strings.SplitN(string(raw), "\n", 2)[0]
	if strings.TrimSpace(first) != want {
		t.Errorf("go.mod first line = %q, want %q", first, want)
	}
}

func TestRepositoryFilesExist(t *testing.T) {
	for _, f := range []string{".gitignore", ".dockerignore", ".env.example", "CODEOWNERS", ".shiva/setup", "README.md"} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("missing %s: %v", f, err)
		}
	}
}
