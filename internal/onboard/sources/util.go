// Package sources contains the per-origin log fetchers used by `codag
// onboard`. Each file implements one onboard.Source and registers itself
// in init() so the cli/cmd/onboard.go layer doesn't need to know which
// adapters are present at compile time.
package sources

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// getenv is a thin wrapper used by the source adapters so we have one
// place to mock environment lookups during tests.
func getenv(k string) string { return os.Getenv(k) }

// logFetchErr surfaces a mid-stream fetch failure to stderr with the
// source name attached. Without this, an adapter that hits a 401 or
// network error mid-pagination silently closes its channel and the
// runner reports "0 lines" with no explanation. The runner can't tell
// the user which source died unless we say so here.
func logFetchErr(source string, err error) {
	fmt.Fprintf(os.Stderr, "  [%s] fetch error: %v\n", source, err)
}

func commandOutput(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, withCommandStderr(err, stderr.String())
	}
	return stdout.Bytes(), nil
}

func commandRun(ctx context.Context, name string, args ...string) error {
	_, err := commandOutput(ctx, name, args...)
	return err
}

func withCommandStderr(err error, stderr string) error {
	stderr = strings.TrimSpace(stderr)
	if err == nil || stderr == "" {
		return err
	}
	lines := strings.Split(stderr, "\n")
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	return fmt.Errorf("%w: %s", err, strings.Join(lines, "\n"))
}

func boundedLimit(maxLines, fallback, ceiling int) int {
	limit := maxLines
	if limit <= 0 {
		limit = fallback
	}
	if ceiling > 0 && limit > ceiling {
		limit = ceiling
	}
	return limit
}

func splitLineLimit(maxLines, buckets, minimum int) int {
	if maxLines <= 0 {
		return 0
	}
	if buckets <= 0 {
		return maxLines
	}
	per := maxLines / buckets
	if per < minimum {
		return minimum
	}
	return per
}

// hasBinary reports whether the named binary is on PATH. Used by every
// source's Detect() to short-circuit when the underlying CLI isn't
// installed.
func hasBinary(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// formatSince renders a duration as a CLI-friendly string (e.g. "168h0m0s"
// → "168h"). Different vendors have different shapes; this is the most
// widely-supported form (vercel, aws, kubectl, docker all accept it).
func formatSince(d time.Duration) string {
	hours := int(d.Hours())
	if hours <= 0 {
		hours = 1
	}
	return fmt.Sprintf("%dh", hours)
}
