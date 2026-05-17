package mcp

import (
	"bufio"
	"io"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
)

const maxLineLen = 256 * 1024

// readNonEmptyLines mirrors cli/cmd/io.go:readLines — kept separate so
// the mcp package doesn't depend on the cmd package.
func readNonEmptyLines(r io.Reader) ([]string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, maxLineLen), maxLineLen)
	var out []string
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out, scanner.Err()
}

// splitLines is the in-memory equivalent for tools that already have a
// blob of log text (API responses, agent-pasted content).
func splitLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// linesToRecords mirrors cli/cmd/io.go:linesToRecords — converts plain
// text lines into LineRecord shape the server's /v1/compact expects.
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

func detectLevel(msg, fallback string) string {
	head := msg
	if len(head) > 200 {
		head = head[:200]
	}
	upper := strings.ToUpper(head)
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
