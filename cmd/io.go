package cmd

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/spf13/cobra"
)

// resolveAPIClient builds an api.Client from --server / env / config.
// Auth is OAuth-only; the client resolves bearer tokens per-request.
func resolveAPIClient(cmd *cobra.Command) *api.Client {
	srvFlag, _ := cmd.Flags().GetString("server")
	return api.New(config.ResolveServer(srvFlag))
}

// readLines reads non-empty newline-separated lines from a reader.
// The line cap is high enough for normal structured JSON logs while still
// bounding accidental single-line dumps.
const maxLineLen = 256 * 1024
const maxInputLines = 20_000

func readLines(r io.Reader) ([]string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, maxLineLen), maxLineLen)
	var out []string
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")
		if line == "" {
			continue
		}
		out = append(out, line)
		if len(out) >= maxInputLines {
			break
		}
	}
	return out, scanner.Err()
}

// linesToRecords turns plain text lines into LineRecord with sequential ids.
// If level is "" or "info", per-line level is auto-detected from the message
// (FATAL/ERROR/WARN keywords). Caller can override with explicit --level.
func linesToRecords(lines []string, level, service string) []api.LineRecord {
	autoDetect := level == "" || strings.EqualFold(level, "info")
	defaultLevel := "info"
	if level != "" {
		defaultLevel = level
	}
	now := time.Now().UTC().Format(time.RFC3339)
	out := make([]api.LineRecord, 0, len(lines))
	for i, msg := range lines {
		lvl := defaultLevel
		if autoDetect {
			lvl = detectLevel(msg, defaultLevel)
		}
		out = append(out, api.LineRecord{
			LineID:    i,
			Message:   msg,
			Level:     lvl,
			Timestamp: now,
			Service:   service,
		})
	}
	return out
}

// detectLevel scans the first ~200 chars for level keywords. Conservative —
// returns the default if nothing matches. Order matters (most-severe wins).
func detectLevel(msg, fallback string) string {
	head := msg
	if len(head) > 200 {
		head = head[:200]
	}
	upper := strings.ToUpper(head)
	if lvl, ok := detectRASLevel(upper); ok {
		return lvl
	}
	switch {
	case strings.Contains(upper, "FATAL"), strings.Contains(upper, "PANIC"):
		return "fatal"
	case strings.Contains(upper, "ERROR"), strings.Contains(upper, "EXCEPTION"),
		strings.Contains(upper, "TRACEBACK"), strings.Contains(upper, "FAILED"),
		strings.Contains(upper, "REFUSED"), strings.Contains(upper, "TIMEOUT"),
		strings.Contains(upper, "OUTOFMEMORY"), strings.Contains(upper, "SEGFAULT"):
		return "error"
	case strings.Contains(upper, "WARN"), strings.Contains(upper, "RETRY"):
		return "warn"
	}
	return fallback
}

func detectRASLevel(upper string) (string, bool) {
	fields := strings.Fields(upper)
	for i, field := range fields {
		if strings.Trim(field, "[]:") != "RAS" {
			continue
		}
		for j := i + 1; j < len(fields) && j <= i+4; j++ {
			switch strings.Trim(fields[j], "[]:") {
			case "FATAL", "CRITICAL":
				return "fatal", true
			case "ERROR", "ERR":
				return "error", true
			case "WARN", "WARNING":
				return "warn", true
			case "INFO", "NOTICE":
				return "info", true
			}
		}
	}
	return "", false
}

// estTokens is a rough chars/4 estimate (matches the server's heuristic).
func estTokens(s string) int {
	if len(s) < 4 {
		return 1
	}
	return len(s) / 4
}

// totalTokens of a slice of lines.
func totalTokens(lines []string) int {
	n := 0
	for _, l := range lines {
		n += estTokens(l)
	}
	return n
}

// summary is the human-friendly stderr line shown after every command.
// Keeps it tight — just the compression ratio + wall time. Internal
// pipeline stats (llm/cache/unmatched) are still on `stats` for callers
// that want them via --json, but they're noise for an interactive user.
func writeSummary(w io.Writer, label string, in, out int, stats api.Stats) {
	pct := "0%"
	if in > 0 {
		reduction := 100.0 * float64(in-out) / float64(in)
		if reduction < 0 {
			reduction = 0
		}
		if reduction >= 99.95 && out > 0 {
			pct = "99.9%"
		} else if reduction >= 99.0 {
			pct = fmt.Sprintf("%.1f%%", reduction)
		} else {
			pct = fmt.Sprintf("%.0f%%", reduction)
		}
	}
	fmt.Fprintf(w,
		"[codag] %d→%d tok (%s reduction) in %s\n",
		in, out, pct, formatElapsed(stats.ElapsedMS),
	)
	_ = label // intentionally unused — see comment above
}

// formatElapsed renders a millisecond duration as the most useful unit:
// sub-second gets "Nms", everything else gets "N.Ns" (one decimal). Avoids
// the "5015ms" form that's harder to read at a glance than "5.0s".
func formatElapsed(ms int) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	return fmt.Sprintf("%.1fs", float64(ms)/1000.0)
}
