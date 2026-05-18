package cmd

import (
	"time"

	"github.com/codag-megalith/codag-cli/internal/analytics"
	"github.com/spf13/cobra"
)

var (
	Version   = "0.1.5"
	Commit    = "none"
	BuildDate = "unknown"
)

var (
	cmdStart    time.Time
	cmdName     string
	cmdFullPath string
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
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		analytics.Init(Version)
		cmdStart = time.Now()
		cmdName = cmd.Name()
		cmdFullPath = cmd.CommandPath()
		analytics.Capture("cli_command_invoked", map[string]any{
			"command":  cmdName,
			"fullpath": cmdFullPath,
		})
	},
}

func Execute() error {
	err := rootCmd.Execute()
	// Fire completion event regardless of success/failure. PersistentPostRun
	// in cobra is skipped when RunE returns non-nil, so handle it here.
	if cmdName != "" {
		event := "cli_command_completed"
		props := map[string]any{
			"command":     cmdName,
			"fullpath":    cmdFullPath,
			"duration_ms": time.Since(cmdStart).Milliseconds(),
			"ok":          err == nil,
		}
		if err != nil {
			event = "cli_command_failed"
			props["error"] = err.Error()
		}
		analytics.Capture(event, props)
	}
	analytics.Shutdown()
	return err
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
