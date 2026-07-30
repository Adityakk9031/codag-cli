package config

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestConfigPathHonorsXDGConfigHome(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	want := filepath.Join(tmp, "codag", "config.json")
	if got := ConfigPath(); got != want {
		t.Fatalf("ConfigPath() = %q, want %q", got, want)
	}
}

func TestLoadReturnsEmptyConfigWhenMissing(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	c, err := Load()
	if err != nil {
		t.Fatalf("Load on missing file: %v", err)
	}
	if c == nil || c.Server != "" || c.AccessToken != "" {
		t.Fatalf("Load on missing file = %+v, want empty config", c)
	}
}

func TestSaveIsAtomicAndKeepsMode0600(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := Save(&Config{Server: "https://example.test"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	info, err := os.Stat(ConfigPath())
	if err != nil {
		t.Fatalf("stat config: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("config mode = %v, want 0600", info.Mode().Perm())
	}
	// No leftover temp files from the atomic write. Only config.json and config.json.lock are expected.
	entries, err := os.ReadDir(filepath.Dir(ConfigPath()))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "config.json" && e.Name() != "config.json.lock" {
			t.Fatalf("unexpected leftover file %q next to config", e.Name())
		}
	}
}

// TestConcurrentSaveLoadNeverSeesPartialFile hammers Save and Load from
// concurrent goroutines — the MCP server's real access pattern. Before the
// atomic-write + mutex fix, Load could observe a truncated file and fail
// with a JSON parse error.
func TestConcurrentSaveLoadNeverSeesPartialFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	// A payload large enough that a non-atomic truncate-then-write is
	// observable mid-flight.
	padding := make(map[string]ProviderAuth)
	for i := 0; i < 50; i++ {
		padding[fmt.Sprintf("provider-%d", i)] = ProviderAuth{APIKey: "key-key-key-key-key-key"}
	}
	if err := Save(&Config{Providers: padding}); err != nil {
		t.Fatalf("initial save: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for i := 0; i < 10; i++ {
		wg.Add(2)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if err := Save(&Config{Providers: padding, AnonymousToken: fmt.Sprintf("cda_%d_%d", i, j)}); err != nil {
					errs <- fmt.Errorf("save: %w", err)
				}
			}
		}(i)
		go func() {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if _, err := Load(); err != nil {
					errs <- fmt.Errorf("load: %w", err)
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent access: %v", err)
	}
}

func TestResolveServerPrecedence(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Default when nothing is configured.
	t.Setenv("CODAG_SERVER", "")
	os.Unsetenv("CODAG_SERVER")
	if got := ResolveServer(""); got != DefaultServer {
		t.Fatalf("ResolveServer default = %q, want %q", got, DefaultServer)
	}

	// Config beats default.
	if err := Save(&Config{Server: "https://from-config.test"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := ResolveServer(""); got != "https://from-config.test" {
		t.Fatalf("ResolveServer config = %q", got)
	}

	// Env beats config.
	t.Setenv("CODAG_SERVER", "https://from-env.test")
	if got := ResolveServer(""); got != "https://from-env.test" {
		t.Fatalf("ResolveServer env = %q", got)
	}

	// Flag beats env.
	if got := ResolveServer("https://from-flag.test"); got != "https://from-flag.test" {
		t.Fatalf("ResolveServer flag = %q", got)
	}
}

func TestOptOutEnvParsing(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	for _, v := range []string{"0", "off", "false", "no"} {
		t.Setenv("CODAG_TELEMETRY", v)
		if !TelemetryDisabled() {
			t.Errorf("CODAG_TELEMETRY=%q should disable telemetry", v)
		}
		t.Setenv("CODAG_UPDATE_CHECK", v)
		if !UpdateChecksDisabled() {
			t.Errorf("CODAG_UPDATE_CHECK=%q should disable update checks", v)
		}
	}

	t.Setenv("CODAG_TELEMETRY", "1")
	t.Setenv("CODAG_UPDATE_CHECK", "1")
	if TelemetryDisabled() {
		t.Error("CODAG_TELEMETRY=1 should not disable telemetry")
	}
	if UpdateChecksDisabled() {
		t.Error("CODAG_UPDATE_CHECK=1 should not disable update checks")
	}

	// Config opt-out honored when env is unset.
	os.Unsetenv("CODAG_TELEMETRY")
	os.Unsetenv("CODAG_UPDATE_CHECK")
	if err := Save(&Config{TelemetryOptOut: true, UpdateCheckOptOut: true}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if !TelemetryDisabled() || !UpdateChecksDisabled() {
		t.Error("config opt-outs not honored")
	}
}

func TestModifyConcurrentDeltas(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	// Initialize config with base tokens
	if err := Save(&Config{
		AccessToken:  "AT-original",
		RefreshToken: "RT-1",
	}); err != nil {
		t.Fatalf("initial Save: %v", err)
	}

	var wg sync.WaitGroup

	// Task 1: Simulates OAuth refresh (rotates AccessToken & RefreshToken)
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = Modify(func(c *Config) error {
			c.AccessToken = "AT-rotated"
			c.RefreshToken = "RT-2"
			return nil
		})
	}()

	// Task 2: Simulates update checker / telemetry writing distinct fields
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = Modify(func(c *Config) error {
			c.LastUpdateCheckAt = 1234567890
			c.CLIDistinctID = "distinct-id-xyz"
			return nil
		})
	}()

	wg.Wait()

	finalCfg, err := Load()
	if err != nil {
		t.Fatalf("Load after Modify: %v", err)
	}

	if finalCfg.AccessToken != "AT-rotated" || finalCfg.RefreshToken != "RT-2" {
		t.Errorf("rotated tokens were lost or overwritten: AT=%q RT=%q", finalCfg.AccessToken, finalCfg.RefreshToken)
	}
	if finalCfg.LastUpdateCheckAt != 1234567890 || finalCfg.CLIDistinctID != "distinct-id-xyz" {
		t.Errorf("concurrent deltas were lost: LastUpdateCheckAt=%d CLIDistinctID=%q", finalCfg.LastUpdateCheckAt, finalCfg.CLIDistinctID)
	}
}
