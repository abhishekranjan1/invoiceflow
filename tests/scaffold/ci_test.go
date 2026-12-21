package scaffold

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

type workflow struct {
	Name string                 `yaml:"name"`
	On   map[string]interface{} `yaml:"on"`
	Jobs map[string]job         `yaml:"jobs"`
}

type job struct {
	Needs interface{} `yaml:"needs"`
	Steps []step      `yaml:"steps"`
}

type step struct {
	Name string `yaml:"name"`
	Run  string `yaml:"run"`
	Uses string `yaml:"uses"`
}

func loadWorkflow(t *testing.T) workflow {
	t.Helper()
	raw, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatalf("cannot read workflow: %v", err)
	}
	var w workflow
	if err := yaml.Unmarshal(raw, &w); err != nil {
		t.Fatalf("workflow is not valid YAML: %v", err)
	}
	return w
}

func TestCIWorkflowTriggersAndJobs(t *testing.T) {
	w := loadWorkflow(t)
	if w.Name != "ci" {
		t.Errorf("workflow name = %q, want ci", w.Name)
	}
	for _, trig := range []string{"push", "pull_request"} {
		if _, ok := w.On[trig]; !ok {
			t.Errorf("workflow is not triggered on %s", trig)
		}
	}
	for _, name := range []string{"test", "integration"} {
		if _, ok := w.Jobs[name]; !ok {
			t.Errorf("workflow has no job %q", name)
		}
	}
}

func TestCITestJobStepNames(t *testing.T) {
	w := loadWorkflow(t)
	have := map[string]bool{}
	for _, s := range w.Jobs["test"].Steps {
		have[s.Name] = true
	}
	for _, name := range []string{"format", "vet", "unit tests", "vulnerabilities"} {
		if !have[name] {
			t.Errorf("job test has no step named %q", name)
		}
	}
}

func TestCIIntegrationRunsAfterTest(t *testing.T) {
	w := loadWorkflow(t)
	switch n := w.Jobs["integration"].Needs.(type) {
	case string:
		if n != "test" {
			t.Errorf("integration needs %q, want test", n)
		}
	case []interface{}:
		if len(n) != 1 || n[0] != "test" {
			t.Errorf("integration needs %v, want [test]", n)
		}
	default:
		t.Errorf("integration job does not depend on test")
	}
}
