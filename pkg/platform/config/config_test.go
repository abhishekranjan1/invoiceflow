package config

import (
	"strings"
	"testing"
	"time"
)

type sample struct {
	Name    string        `env:"T_NAME" default:"svc"`
	Port    int           `env:"T_PORT" default:"8080"`
	Debug   bool          `env:"T_DEBUG"`
	Wait    time.Duration `env:"T_WAIT" default:"5s"`
	Hosts   []string      `env:"T_HOSTS"`
	Token   string        `env:"T_TOKEN" secret:"true"`
	Must    string        `env:"T_MUST" required:"true"`
	Nothing string
}

func TestLoadDefaultsAndValues(t *testing.T) {
	t.Setenv("T_MUST", "x")
	t.Setenv("T_PORT", "9000")
	t.Setenv("T_DEBUG", "true")
	t.Setenv("T_HOSTS", "a, b ,c")
	t.Setenv("T_TOKEN", "s3cret")
	var s sample
	if err := Load(&s); err != nil {
		t.Fatal(err)
	}
	if s.Name != "svc" || s.Port != 9000 || !s.Debug || s.Wait != 5*time.Second || s.Token != "s3cret" {
		t.Fatalf("%+v", s)
	}
	if len(s.Hosts) != 3 || s.Hosts[1] != "b" {
		t.Fatalf("hosts %v", s.Hosts)
	}
}

func TestEmptyListIsEmptySlice(t *testing.T) {
	t.Setenv("T_MUST", "x")
	var s sample
	if err := Load(&s); err != nil {
		t.Fatal(err)
	}
	if len(s.Hosts) != 0 {
		t.Fatalf("hosts %v", s.Hosts)
	}
}

func TestMissingRequiredNamesVariable(t *testing.T) {
	var s sample
	err := Load(&s)
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), "missing required setting") || !strings.Contains(err.Error(), "T_MUST") {
		t.Fatalf("message %q", err)
	}
}

func TestAllProblemsReportedAtOnce(t *testing.T) {
	t.Setenv("T_PORT", "abc")
	t.Setenv("T_WAIT", "soon")
	t.Setenv("T_DEBUG", "maybe")
	var s sample
	err := Load(&s)
	if err == nil {
		t.Fatal("want error")
	}
	for _, want := range []string{"T_MUST", "T_PORT", "int", "T_WAIT", "duration", "T_DEBUG", "bool"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func TestSecretNeverInErrorOrString(t *testing.T) {
	type c struct {
		Token string `env:"T_SECRET_INT" secret:"true"`
		N     int    `env:"T_SECRET_N" secret:"true"`
	}
	t.Setenv("T_SECRET_N", "hunter2")
	var v c
	err := Load(&v)
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("secret leaked or no error: %v", err)
	}
	t.Setenv("T_SECRET_INT", "topsecret")
	t.Setenv("T_SECRET_N", "1")
	if err := Load(&v); err != nil {
		t.Fatal(err)
	}
	out := String(v)
	if strings.Contains(out, "topsecret") || !strings.Contains(out, "***") {
		t.Fatalf("String = %q", out)
	}
	if outp := String(&v); strings.Contains(outp, "topsecret") {
		t.Fatalf("String(ptr) = %q", outp)
	}
}

func TestRequiredWithEmptyValueIsMissing(t *testing.T) {
	t.Setenv("T_MUST", "")
	var s sample
	if err := Load(&s); err == nil || !strings.Contains(err.Error(), "missing required setting") {
		t.Fatalf("%v", err)
	}
}

func TestLoadNeedsStructPointer(t *testing.T) {
	var n int
	if Load(&n) == nil || Load(sample{}) == nil {
		t.Fatal("want error for non struct pointer")
	}
}

func TestNestedStruct(t *testing.T) {
	type inner struct {
		A string `env:"T_IN_A" default:"x"`
	}
	type outer struct {
		In inner
	}
	t.Setenv("T_IN_A", "y")
	var o outer
	if err := Load(&o); err != nil || o.In.A != "y" {
		t.Fatalf("%v %+v", err, o)
	}
}
