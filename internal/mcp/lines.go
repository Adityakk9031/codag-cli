package mcp

import (
	"bufio"
	"io"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
)

const maxLineLen = 256 * 1024

func readNonEmptyLines(r io.Reader, maxLines int) ([]string, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, maxLineLen), maxLineLen)
	var out []string
	for scanner.Scan() {
		line := strings.TrimRight(scanner.Text(), "\r\n")
		if line == "" {
			continue
		}
		out = append(out, line)
		if maxLines > 0 && len(out) >= maxLines {
			break
		}
	}
	return out, scanner.Err()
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
