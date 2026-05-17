// Package onboard ingests historical logs from external sources and
// streams them to the codag server's /v1/onboard/warm endpoint to
// pre-populate the org's template_cache. The result: subsequent `codag
// wrap` / `codag compact` calls hit the regex template cache instead of
// paying the LLM templater + classifier round-trip on every novel line
// shape.
//
// Architecture: each Source is a fetcher that streams log lines (already
// fetched from the source's CLI or REST API) into a Go channel. The
// Runner buffers those into batches and POSTs them to the server.
// Credentials live entirely client-side in ~/.config/codag/config.json
// (no server-side credential store).
package onboard

import (
	"context"
	"sort"
	"sync"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
)

// FetchOpts is what every Source receives. Sources should respect both
// Since and MaxLines as best-effort bounds — exceeding either burns user
// money and triggers the server's per-org daily quota.
type FetchOpts struct {
	// Since is the lookback window. Most sources translate this to a
	// `--since=...` flag or an API query parameter. If a source can't
	// honor an arbitrary duration (e.g. only supports 1h/1d/7d
	// presets), it should round UP to the next supported value.
	Since time.Duration

	// MaxLines is a hard cap on lines emitted. Sources MUST stop fetching
	// once they've emitted this many; the runner enforces a second cap
	// downstream but doing so wastes API calls / bandwidth.
	MaxLines int

	// ScrubPII, when true, asks sources to mask emails / IPv4 / 32+-char
	// hex secrets in line bodies before emitting. The runner re-applies
	// the same scrub as a defense-in-depth step.
	ScrubPII bool
}

// DefaultFetchOpts mirrors the plan: 7d window, 250k lines/source.
// `codag setup` overrides MaxLines down to 50k for its auto-warm step.
func DefaultFetchOpts() FetchOpts {
	return FetchOpts{
		Since:    7 * 24 * time.Hour,
		MaxLines: 250_000,
	}
}

// Source is one log origin (vercel, aws, datadog, ...). Implementations
// live in `cli/internal/onboard/sources/`.
type Source interface {
	// Name returns the canonical key (e.g. "vercel", "datadog"). Used
	// in user-facing tables and as the `source` tag on warm requests.
	Name() string

	// Detect reports whether this source is reachable from the current
	// machine — typically by checking that the underlying CLI binary is
	// on PATH or that credentials exist in cfg.Providers. The hint is
	// shown to the user when Detect returns false (e.g. "install the
	// vercel CLI" or "run `codag setup` to configure Datadog keys").
	Detect(cfg *config.Config) (available bool, hint string)

	// Fetch begins fetching and returns a channel of raw log lines.
	// Lines are pushed as soon as they're available; the channel closes
	// when the source is exhausted, MaxLines is reached, or ctx is
	// cancelled. An error is returned ONLY for setup failures (missing
	// binary, bad credentials) — runtime errors mid-fetch should close
	// the channel with what was collected so far.
	Fetch(ctx context.Context, cfg *config.Config, opts FetchOpts) (<-chan string, error)
}

// ----- Registry -----
//
// Sources register themselves at init time so the CLI can iterate them
// without importing every adapter file directly. This keeps `cli/cmd`
// agnostic to the source list.

var (
	registryMu sync.RWMutex
	registry   = map[string]Source{}
)

// Register installs a source under its Name(). Last registration wins
// (useful for tests that want to substitute a mock).
func Register(s Source) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[s.Name()] = s
}

// All returns every registered source, sorted by name.
func All() []Source {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]Source, 0, len(registry))
	for _, s := range registry {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// Get returns one source by name, or nil if not registered.
func Get(name string) Source {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return registry[name]
}
