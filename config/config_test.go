package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

func lookupFrom(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLoadFromPrecedence(t *testing.T) {
	envs := Environments{Production: func(c *Config) { c.AppName = "blog"; c.Server.Port = 8080 }}
	c, err := LoadFrom(Production, envs, lookupFrom(map[string]string{"PORT": "9000", "GAILS_LOG_LEVEL": "warn"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.AppName != "blog" || c.Server.Port != 9000 || c.Log.Level != slog.LevelWarn || c.Log.Format != "json" {
		t.Fatalf("unexpected config: %+v", c)
	}
	if c.Debug() {
		t.Fatal("production must not be debug")
	}
}

func TestLoadFromReportsAllErrors(t *testing.T) {
	_, err := LoadFrom(Development, nil, lookupFrom(map[string]string{
		"PORT": "abc", "GAILS_LOG_LEVEL": "loud", "GAILS_SHUTDOWN_TIMEOUT": "soon",
	}))
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"PORT", "GAILS_LOG_LEVEL", "GAILS_SHUTDOWN_TIMEOUT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should mention %s: %v", want, err)
		}
	}
}

func TestValidate(t *testing.T) {
	c := Default(Development)
	c.Env = "staging"
	c.Server.Port = 70000
	c.Server.ShutdownTimeout = 0
	c.Log.Format = "xml"
	err := c.Validate()
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"env", "port", "shutdown_timeout", "log.format"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
	if Default(Production).Validate() != nil || Default(Test).Validate() != nil {
		t.Fatal("defaults must be valid")
	}
}

func TestParseDotEnv(t *testing.T) {
	m, err := ParseDotEnv("# comment\nexport A=1\nB = two # trailing\nC=\"x\\ny\"\nD='raw # kept'\n\n")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"A": "1", "B": "two", "C": "x\ny", "D": "raw # kept"}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %q, want %q", k, m[k], v)
		}
	}
	if _, err := ParseDotEnv("NOEQUALS"); err == nil {
		t.Error("expected error for malformed line")
	}
}

func TestLayeredPrefersProcessEnv(t *testing.T) {
	l := layered(lookupFrom(map[string]string{"A": "env"}), map[string]string{"A": "dot", "B": "dot"})
	if v, _ := l("A"); v != "env" {
		t.Errorf("A = %q", v)
	}
	if v, _ := l("B"); v != "dot" {
		t.Errorf("B = %q", v)
	}
}

func TestShutdownTimeoutEnv(t *testing.T) {
	c, err := LoadFrom(Test, nil, lookupFrom(map[string]string{"GAILS_SHUTDOWN_TIMEOUT": "3s"}))
	if err != nil || c.Server.ShutdownTimeout != 3*time.Second {
		t.Fatalf("got %v, %v", c.Server.ShutdownTimeout, err)
	}
}
