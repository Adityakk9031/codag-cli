package onboard

import "fmt"

// Plan is a per-source pre-flight: what we'd ingest if the user said yes.
// Used by `codag setup` (and `codag onboard --dry-run`) to print a
// summary table before charging the user's LLM credits.
type Plan struct {
	Source      string
	Available   bool
	Hint        string  // shown when Available=false
	EstLines    int     // best-effort estimate (often == MaxLines if unknown)
	EstLLMCalls int     // estimated cold templater calls (~5% of lines)
	EstUSD      float64 // very rough; surfaced as "~$X" to set expectations
}

// EstimateCost is a rough single-knob translation. The real cost depends
// on which templater backend the server is running (MLX local = $0,
// hosted = ~$0.001/call). We assume hosted to be conservative.
func EstimateCost(lines int) (llmCalls int, usd float64) {
	llmCalls = lines / 20 // ~5% miss rate on cold cache
	usd = float64(llmCalls) * 0.001
	return
}

// FormatPlan renders the table shown to the user before warm.
func FormatPlan(plans []Plan) string {
	var out string
	out += "\nWe can pre-warm your cache from these sources:\n\n"
	out += fmt.Sprintf("  %-1s %-12s %12s %14s\n", " ", "source", "est. lines", "est. cost")
	out += fmt.Sprintf("  %-1s %-12s %12s %14s\n", " ", "------", "----------", "---------")
	var totalUSD float64
	for _, p := range plans {
		if !p.Available {
			out += fmt.Sprintf("  %-1s %-12s   %s\n", "-", p.Source, p.Hint)
			continue
		}
		out += fmt.Sprintf("  %-1s %-12s %12d %12s\n",
			"✓", p.Source, p.EstLines, fmt.Sprintf("~$%.2f", p.EstUSD))
		totalUSD += p.EstUSD
	}
	out += fmt.Sprintf("\n  Total est. cost: ~$%.2f\n", totalUSD)
	return out
}
