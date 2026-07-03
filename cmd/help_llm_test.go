package cmd

import (
	"strings"
	"testing"
)

// The llm doc is the agent-facing contract — pin the load-bearing facts so
// behavior changes force a doc update (or vice versa).
func TestLLMDocDocumentsAgentContract(t *testing.T) {
	for _, want := range []string{
		// bounds + truncation notes
		"20,000 lines or 90 seconds",
		"[codag] note:",
		"PARTIAL log window",
		"exit status if it failed",
		// tiny-input passthrough
		"compact_engine: passthrough",
		// separator optional
		"`--` separator is optional",
		// exit-code propagation
		"exit code is propagated",
		// stats line shape
		"est. tok",
	} {
		if !strings.Contains(llmDoc, want) {
			t.Errorf("help-llm doc missing %q", want)
		}
	}
}
