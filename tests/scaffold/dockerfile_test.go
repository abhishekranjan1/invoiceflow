package scaffold

import (
	"os"
	"regexp"
	"testing"
)

func readDockerfile(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../../deploy/docker/Dockerfile.service")
	if err != nil {
		t.Fatalf("cannot read Dockerfile.service: %v", err)
	}
	return string(raw)
}

func TestDockerfileServiceArgHasNoDefault(t *testing.T) {
	df := readDockerfile(t)
	if !regexp.MustCompile(`(?m)^ARG SERVICE\s*$`).MatchString(df) {
		t.Error("Dockerfile needs a line `ARG SERVICE` with no default")
	}
}

func TestDockerfileBase(t *testing.T) {
	df := readDockerfile(t)
	if !regexp.MustCompile(`(?m)^FROM gcr\.io/distroless/static-debian12:nonroot\b`).MatchString(df) {
		t.Error("final stage must be gcr.io/distroless/static-debian12:nonroot")
	}
}

func TestDockerfileRunsAsNonRoot(t *testing.T) {
	df := readDockerfile(t)
	if !regexp.MustCompile(`(?m)^USER nonroot:nonroot\s*$`).MatchString(df) {
		t.Error("Dockerfile must contain `USER nonroot:nonroot`")
	}
}

func TestDockerfileEntrypointAndBuild(t *testing.T) {
	df := readDockerfile(t)
	if !regexp.MustCompile(`(?m)^ENTRYPOINT \["/app/service"\]\s*$`).MatchString(df) {
		t.Error(`Dockerfile must contain ENTRYPOINT ["/app/service"]`)
	}
	if !regexp.MustCompile(`CGO_ENABLED=0`).MatchString(df) {
		t.Error("build must set CGO_ENABLED=0")
	}
	if !regexp.MustCompile(`\./services/\$\{SERVICE\}/cmd/\$\{SERVICE\}`).MatchString(df) {
		t.Error("build must compile ./services/${SERVICE}/cmd/${SERVICE}")
	}
}
