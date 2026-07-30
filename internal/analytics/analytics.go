// Package analytics is a tiny PostHog wrapper for the codag CLI.
//
// Defaults: enabled. Opt out with CODAG_TELEMETRY=0 or
// `codag config set telemetry off`. distinct_id is a random UUID persisted
// in ~/.config/codag/config.json (CLIDistinctID) on first invocation; this
// keeps installs anonymous but stable across runs.
//
// Every event auto-tags source=cli, codag_version, os, arch so it joins
// cleanly with console/website/server events in the same PostHog project.
package analytics

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"runtime"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
	posthog "github.com/posthog/posthog-go"
)

// Public anon project key — safe to commit (it can only write to the
// project's ingest, not read).
const projectKey = "phc_ooMtZaopjULrjWLgAG4bLW7wEmu72bUatXJYRtyU4k4s"
const apiHost = "https://us.i.posthog.com"

var (
	client      posthog.Client
	distinctID  string
	version     string
	initialized bool
)

// Init wires up the PostHog client. Safe to call multiple times. cliVersion
// is stamped onto every event so cohort-by-version is trivial.
func Init(cliVersion string) {
	if initialized {
		return
	}
	initialized = true
	version = cliVersion

	if optedOut() {
		return
	}

	cfg, err := config.Load()
	if err != nil {
		return
	}
	if cfg.CLIDistinctID == "" {
		newIDStr := newID()
		_ = config.Modify(func(c *config.Config) error {
			if c.CLIDistinctID == "" {
				c.CLIDistinctID = newIDStr
			}
			return nil
		})
		cfg, _ = config.Load()
	}
	if cfg != nil {
		distinctID = cfg.CLIDistinctID
	}

	c, err := posthog.NewWithConfig(projectKey, posthog.Config{
		Endpoint: apiHost,
		Interval: 5 * time.Second,
		Logger:   silentLogger{},
	})
	if err != nil {
		return
	}
	client = c
}

// Capture fires an event with the standard set of super-properties merged in.
// No-op when the client is disabled.
func Capture(event string, props map[string]any) {
	if client == nil {
		return
	}
	p := posthog.NewProperties().
		Set("source", "cli").
		Set("codag_version", version).
		Set("os", runtime.GOOS).
		Set("arch", runtime.GOARCH)
	for k, v := range sanitizeProps(props) {
		p.Set(k, v)
	}
	_ = client.Enqueue(posthog.Capture{
		DistinctId: distinctID,
		Event:      event,
		Properties: p,
	})
}

func sanitizeProps(props map[string]any) map[string]any {
	clean := make(map[string]any, len(props))
	for k, v := range props {
		if k == "error" {
			continue
		}
		clean[k] = v
	}
	return clean
}

// Identify links the anonymous CLI distinct_id to a server user id once the
// user signs in via `codag auth login`. After this call, future events
// from this machine show up on the same person profile as console/server
// events for the same user.
func Identify(serverUserID string, email string) {
	if client == nil || serverUserID == "" {
		return
	}
	_ = client.Enqueue(posthog.Alias{
		DistinctId: distinctID,
		Alias:      serverUserID,
	})
	props := posthog.NewProperties().Set("source", "cli")
	if email != "" {
		props.Set("email", email)
	}
	_ = client.Enqueue(posthog.Identify{
		DistinctId: serverUserID,
		Properties: props,
	})
}

// Shutdown flushes pending events. Call once at the end of cmd.Execute.
func Shutdown() {
	if client == nil {
		return
	}
	_ = client.Close()
}

func optedOut() bool {
	if v := os.Getenv("CODAG_TELEMETRY"); v == "0" || v == "off" || v == "false" {
		return true
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	return cfg.TelemetryOptOut
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "anon-fallback"
	}
	return "cli-" + hex.EncodeToString(b[:])
}

type silentLogger struct{}

func (silentLogger) Debugf(string, ...interface{}) {}
func (silentLogger) Logf(string, ...interface{})   {}
func (silentLogger) Warnf(string, ...interface{})  {}
func (silentLogger) Errorf(string, ...interface{}) {}
