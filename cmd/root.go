package cmd

import (
	"github.com/spf13/cobra"
)

var (
	Version   = "0.1.5"
	Commit    = "none"
	BuildDate = "unknown"
)

var rootCmd = &cobra.Command{
	Use:   "codag",
	Short: "Token-efficient log compression for AI agents",
	Long: `codag compresses log streams into compact summaries optimized for LLM context windows.

Drop it between any log source (vercel, railway, aws, datadog, sentry, kubectl, etc.)
and your AI agent — same actionable signal, ~30× fewer tokens.

Quick start:
  $ codag setup                                       # one-time: sign in + register MCP
  $ codag disable                                     # remove codag MCP tools from agents
  $ codag wrap -- vercel logs --since=1h              # wrap a provider CLI
  $ codag wrap -- cat /var/log/app.log                # wrap a local file
  $ kubectl logs my-pod | codag wrap                  # or pipe stdin
  $ codag help-llm                                    # paste into an agent for usage`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

func Execute() error {
	return rootCmd.Execute()
}

func init() {
	rootCmd.CompletionOptions.DisableDefaultCmd = true
	rootCmd.AddCommand(wrapCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(helpLLMCmd)
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(setupCmd)
	rootCmd.AddCommand(disableCmd)
	rootCmd.AddCommand(authCmd)
	rootCmd.AddCommand(whoamiCmd)

	// Common flags on verbs that hit the API. Currently just `wrap`,
	// but kept as a slice for symmetry with future API-touching verbs.
	for _, c := range []*cobra.Command{wrapCmd} {
		c.Flags().String("server", "", "Override API server URL (default: from config or env CODAG_SERVER)")
		c.Flags().Bool("json", false, "Emit machine-readable JSON to stdout")
		c.Flags().Bool("quiet", false, "Suppress the human-friendly summary on stderr")
	}
}
