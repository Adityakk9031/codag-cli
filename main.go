// codag — token-efficient log compression for coding agents.
// Wraps log commands like `vercel logs`, `railway logs`, `aws logs`, etc.
// and replaces noisy raw output with a compact summary the agent can paste
// into its context.
package main

import (
	"fmt"
	"os"

	"github.com/codag-megalith/codag-cli/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}
