package passthrough

import "strings"

const (
	MaxCompactLines     = 10
	MaxCompactEstTokens = 225
)

func EstTokens(s string) int {
	if s == "" {
		return 0
	}
	if len(s) < 4 {
		return 1
	}
	return len(s) / 4
}

func TotalEstTokens(lines []string) int {
	n := 0
	for _, line := range lines {
		n += EstTokens(line)
	}
	return n
}

func ShouldPassThrough(lineCount, totalEstTokens int) bool {
	if lineCount <= 0 || totalEstTokens <= 0 {
		return false
	}
	return lineCount <= MaxCompactLines || totalEstTokens <= MaxCompactEstTokens
}

func RawText(lines []string) string {
	return strings.Join(lines, "\n")
}
