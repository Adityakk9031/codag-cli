// Package config loads + persists user-level CLI config.
// Resolution order (most specific first):
//
//  1. command-line --server flag
//  2. CODAG_SERVER env var
//  3. ~/.config/codag/config.json
//  4. defaults (server: https://api.codag.ai)
//
// Auth is OAuth-only — sign in via `codag auth login`.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// fileMu serializes Load/Save within this process. The MCP server handles
// tool calls on concurrent goroutines that can each trigger a token save
// (anonymous mint, OAuth refresh); without this a Load racing a Save can
// observe a half-written file and a slow Save can drop another's update.
var fileMu sync.Mutex

const (
	// DefaultServer is the hosted codag API. Override with CODAG_SERVER for
	// staging / local development.
	DefaultServer = "https://api.codag.ai"

	// DefaultConsole is the web console where the OAuth device-code flow
	// completes. Tied to the same env precedence as DefaultServer.
	DefaultConsole = "https://console.codag.ai"

	envServer  = "CODAG_SERVER"
	envConsole = "CODAG_CONSOLE"
	envUpdate  = "CODAG_UPDATE_CHECK"
)

// Config is what we persist on disk.
//
// Auth at request time:
//  1. AccessToken (issued via OAuth device-code flow in `codag auth login`)
//  2. AnonymousToken (server-minted `cda_...`, valid for free compact)
//
// When AccessToken is present and ExpiresAt is in the past, the api.Client
// transparently calls /oauth/token with RefreshToken before retrying.
type Config struct {
	Server         string                  `json:"server,omitempty"`
	Console        string                  `json:"console,omitempty"`
	AccessToken    string                  `json:"access_token,omitempty"`
	RefreshToken   string                  `json:"refresh_token,omitempty"`
	ExpiresAt      int64                   `json:"expires_at,omitempty"` // unix seconds; 0 = unknown
	AnonymousToken string                  `json:"anonymous_token,omitempty"`
	Providers      map[string]ProviderAuth `json:"providers,omitempty"`

	// CLIDistinctID is the anonymous PostHog distinct_id generated on first
	// invocation and persisted so events from this install share one
	// person profile.
	CLIDistinctID string `json:"cli_distinct_id,omitempty"`
	// TelemetryOptOut disables PostHog event capture entirely when true.
	// Toggle with `codag config set telemetry on|off` or env CODAG_TELEMETRY=0.
	TelemetryOptOut bool `json:"telemetry_opt_out,omitempty"`
	// UpdateCheckOptOut disables the best-effort automatic GitHub release
	// check. Manual `codag update` checks still run when explicitly invoked.
	UpdateCheckOptOut bool `json:"update_check_opt_out,omitempty"`
	// LastUpdateCheckAt stores the unix timestamp for throttling automatic
	// release checks.
	LastUpdateCheckAt int64 `json:"last_update_check_at,omitempty"`
	// LastUpdateLatest records the latest release observed by the updater.
	LastUpdateLatest string `json:"last_update_latest,omitempty"`
}

// ProviderAuth is per-cloud-provider credentials used by MCP tools that
// hit provider REST APIs (Datadog, Sentry, New Relic, etc.). Empty fields
// are skipped on serialize. Different providers use different subsets:
// Datadog needs api_key + app_key; Sentry needs auth_token + org; Splunk
// needs auth_token + host; etc.
type ProviderAuth struct {
	APIKey    string `json:"api_key,omitempty"`
	AppKey    string `json:"app_key,omitempty"`
	AuthToken string `json:"auth_token,omitempty"`
	Host      string `json:"host,omitempty"`
	Org       string `json:"org,omitempty"`
	// LastOnboardedAt is the unix timestamp of the most recent successful
	// `codag onboard` against this source. Used to default --since to the
	// delta on re-runs (so a daily cron stays cheap).
	LastOnboardedAt int64 `json:"last_onboarded_at,omitempty"`
}

// path returns ~/.config/codag/config.json (XDG-aware).
func path() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "codag", "config.json"), nil
}

// loadLocked reads the config file without acquiring fileMu (caller must hold fileMu).
func loadLocked() (*Config, error) {
	p, err := path()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p) // #nosec G304 -- p is the CLI's XDG config path.
	if err != nil {
		if os.IsNotExist(err) {
			return &Config{}, nil
		}
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", p, err)
	}
	return &c, nil
}

// saveLocked writes the config file without acquiring fileMu (caller must hold fileMu).
func saveLocked(c *Config) error {
	p, err := path()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ") // #nosec G117 -- config is written 0600 and stores OAuth tokens by design.
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".config-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// withFileLock executes fn while holding a cross-process file lock on config.json.lock.
func withFileLock(fn func() error) error {
	p, err := path()
	if err != nil {
		return err
	}
	lockPath := p + ".lock"
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return err
	}
	lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lockFile.Close()

	if err := lockFileFLock(lockFile); err != nil {
		return err
	}
	defer unlockFileFLock(lockFile)

	return fn()
}

// Load reads the config file under a cross-process file lock. Returns an empty Config (no error) if missing.
func Load() (*Config, error) {
	fileMu.Lock()
	defer fileMu.Unlock()
	var c *Config
	err := withFileLock(func() error {
		var lErr error
		c, lErr = loadLocked()
		return lErr
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Save writes the config to disk under a cross-process file lock.
func Save(c *Config) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	return withFileLock(func() error {
		return saveLocked(c)
	})
}

// Modify atomically reloads the latest config from disk under a cross-process lock,
// applies the mutate function, and saves it back to disk.
func Modify(mutate func(cfg *Config) error) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	return withFileLock(func() error {
		cfg, err := loadLocked()
		if err != nil {
			return err
		}
		if cfg == nil {
			cfg = &Config{}
		}
		if err := mutate(cfg); err != nil {
			return err
		}
		return saveLocked(cfg)
	})
}

// ResolveServer: flag > env > config > default.
func ResolveServer(flagVal string) string {
	if flagVal != "" {
		return flagVal
	}
	if v := os.Getenv(envServer); v != "" {
		return v
	}
	c, _ := Load()
	if c != nil && c.Server != "" {
		return c.Server
	}
	return DefaultServer
}

// ResolveConsole: env > config > default. Used by `codag auth login` to
// open the user's browser to the right place.
func ResolveConsole() string {
	if v := os.Getenv(envConsole); v != "" {
		return v
	}
	c, _ := Load()
	if c != nil && c.Console != "" {
		return c.Console
	}
	return DefaultConsole
}

// ResolveAccessToken returns the OAuth access token (or empty string if
// none is set). Doesn't validate expiry — callers that care should look
// at ExpiresAt directly or rely on the api.Client's 401 retry path.
func ResolveAccessToken() string {
	c, _ := Load()
	if c != nil && c.AccessToken != "" {
		return c.AccessToken
	}
	return ""
}

// TelemetryDisabled reports whether telemetry and anonymous raw-log retention
// should be disabled for hosted requests.
func TelemetryDisabled() bool {
	if v := os.Getenv("CODAG_TELEMETRY"); v == "0" || v == "off" || v == "false" || v == "no" {
		return true
	}
	c, _ := Load()
	return c != nil && c.TelemetryOptOut
}

// UpdateChecksDisabled reports whether automatic update notices are disabled.
func UpdateChecksDisabled() bool {
	if v := os.Getenv(envUpdate); v == "0" || v == "off" || v == "false" || v == "no" {
		return true
	}
	c, _ := Load()
	return c != nil && c.UpdateCheckOptOut
}

// ConfigPath returns the persisted config file path (for `config show`).
func ConfigPath() string {
	p, _ := path()
	return p
}
