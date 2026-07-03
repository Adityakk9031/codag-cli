package passthrough

import "testing"

func TestShouldPassThroughTinyInputs(t *testing.T) {
	cases := []struct {
		name   string
		lines  int
		tokens int
		want   bool
	}{
		{"empty", 0, 0, false},
		{"tiny tokens", 20, MaxCompactEstTokens, true},
		{"tiny lines", MaxCompactLines, MaxCompactEstTokens + 500, true},
		{"above both cutoffs", MaxCompactLines + 1, MaxCompactEstTokens + 1, false},
	}
	for _, c := range cases {
		if got := ShouldPassThrough(c.lines, c.tokens); got != c.want {
			t.Fatalf("%s: ShouldPassThrough(%d, %d) = %v, want %v", c.name, c.lines, c.tokens, got, c.want)
		}
	}
}

func TestTokenEstimatesMatchCliSummaryUnits(t *testing.T) {
	lines := []string{
		"ERROR database connection failed",
		"INFO recovered",
	}
	if got := TotalEstTokens(lines); got != 11 {
		t.Fatalf("TotalEstTokens = %d, want 11", got)
	}
}
