package cmd

import (
	"encoding/json"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/codag-megalith/codag-cli/internal/config"
)

func captureStdout(t *testing.T, fn func() error) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	runErr := fn()
	w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	if runErr != nil {
		t.Fatalf("command error: %v (output %q)", runErr, out)
	}
	return string(out)
}

// A fresh install has no config file — `config get server` must still
// report the resolved default, not a blank line.
func TestConfigGetServerFreshInstallShowsDefault(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.Unsetenv("CODAG_SERVER")

	out := captureStdout(t, func() error { return runConfigGet(nil, []string{"server"}) })
	if got := strings.TrimSpace(out); got != config.DefaultServer {
		t.Fatalf("config get server = %q, want default %q", got, config.DefaultServer)
	}
}

func TestConfigGetServerHonorsEnvOverride(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{Server: "https://from-config.test"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODAG_SERVER", "https://from-env.test")

	out := captureStdout(t, func() error { return runConfigGet(nil, []string{"server"}) })
	if got := strings.TrimSpace(out); got != "https://from-env.test" {
		t.Fatalf("config get server = %q, want the env override", got)
	}
}

// CODAG_TELEMETRY=0 disables telemetry at runtime; `config get telemetry`
// must say so instead of reporting the stale file value.
func TestConfigGetTelemetryHonorsEnvOverride(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODAG_TELEMETRY", "0")

	out := captureStdout(t, func() error { return runConfigGet(nil, []string{"telemetry"}) })
	if got := strings.TrimSpace(out); got != "off" {
		t.Fatalf("config get telemetry = %q, want off (env override active)", got)
	}
}

func TestConfigGetUpdatesReflectsConfigOptOut(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	os.Unsetenv("CODAG_UPDATE_CHECK")
	if err := config.Save(&config.Config{UpdateCheckOptOut: true}); err != nil {
		t.Fatal(err)
	}

	out := captureStdout(t, func() error { return runConfigGet(nil, []string{"updates"}) })
	if got := strings.TrimSpace(out); got != "off" {
		t.Fatalf("config get updates = %q, want off", got)
	}
}

// A scheme-less server value only fails much later with a confusing
// transport error — reject it at set time with a hint.
func TestConfigSetServerValidatesURL(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	for _, bad := range []string{"api.codag.ai", "ftp://api.codag.ai", "https://", ":9000"} {
		err := runConfigSet(nil, []string{"server", bad})
		if err == nil {
			t.Errorf("config set server %q accepted, want validation error", bad)
		}
	}
	for _, good := range []string{"https://api.codag.ai", "http://localhost:8000"} {
		if err := runConfigSet(nil, []string{"server", good}); err != nil {
			t.Errorf("config set server %q rejected: %v", good, err)
		}
	}
}

func TestConfigShowMatchesResolvedValues(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODAG_SERVER", "https://from-env.test")
	t.Setenv("CODAG_TELEMETRY", "off")
	os.Unsetenv("CODAG_UPDATE_CHECK")

	out := captureStdout(t, func() error { return runConfigShow(nil, nil) })
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("config show is not valid JSON: %v\n%s", err, out)
	}
	if got["server"] != "https://from-env.test" {
		t.Errorf("show server = %q, want env override", got["server"])
	}
	if got["telemetry"] != "off" {
		t.Errorf("show telemetry = %q, want off", got["telemetry"])
	}
	if got["updates"] != "on" {
		t.Errorf("show updates = %q, want on", got["updates"])
	}
	if !strings.Contains(got["auth"], "not signed in") {
		t.Errorf("show auth = %q, want not-signed-in hint", got["auth"])
	}
}
