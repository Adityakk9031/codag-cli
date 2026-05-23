package cmd

import (
	"github.com/spf13/cobra"

	"github.com/codag-megalith/codag-cli/internal/analytics"
	"github.com/codag-megalith/codag-cli/internal/setup"
)

var setupCmd = &cobra.Command{
	Use:   "setup",
	Short: "Configure auth and register the codag MCP server with installed agents",
	Long: `Interactive setup. Walks through, in order:

  1. codag account sign-in — required for the codag server.
  2. Detect installed agents (Claude Code, Cursor, Codex) and register
     codag's MCP server with each.
  3. Optionally configure provider auth for cloud-side providers
     (Datadog, Sentry, New Relic, ...) that need API keys to fetch logs.
  4. Optionally pre-warm from recent logs after showing the estimated cost.

Idempotent: re-running fixes stale binary paths, refreshes auth, and
merges with any existing MCP server entries without clobbering them.

Flags:
  --print-only     Show what would be written without touching disk.
  --skip-auth      Skip the account-auth step (assumes config already set).
  --skip-agents    Skip MCP-server registration with agents.
  --skip-providers Skip per-provider API-key configuration.
  --skip-warm      Skip the historical-logs pre-warm step.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		printOnly, _ := cmd.Flags().GetBool("print-only")
		skipAuth, _ := cmd.Flags().GetBool("skip-auth")
		skipAgents, _ := cmd.Flags().GetBool("skip-agents")
		skipProviders, _ := cmd.Flags().GetBool("skip-providers")
		skipWarm, _ := cmd.Flags().GetBool("skip-warm")
		err := setup.Run(setup.Options{
			PrintOnly:     printOnly,
			SkipAuth:      skipAuth,
			SkipAgents:    skipAgents,
			SkipProviders: skipProviders,
			SkipWarm:      skipWarm,
		})
		props := map[string]any{
			"print_only":     printOnly,
			"skip_auth":      skipAuth,
			"skip_agents":    skipAgents,
			"skip_providers": skipProviders,
			"skip_warm":      skipWarm,
		}
		if err != nil {
			addTelemetryError(props, err)
			analytics.Capture("cli_setup_failed", props)
		} else {
			analytics.Capture("cli_setup_completed", props)
		}
		return err
	},
}

func init() {
	setupCmd.Flags().Bool("print-only", false, "Print actions without writing config")
	setupCmd.Flags().Bool("skip-auth", false, "Skip codag account auth step")
	setupCmd.Flags().Bool("skip-agents", false, "Skip MCP-server agent registration")
	setupCmd.Flags().Bool("skip-providers", false, "Skip per-provider API-key prompts")
	setupCmd.Flags().Bool("skip-warm", false, "Skip historical-logs pre-warm step")

	// Inject the device-login implementation so internal/setup doesn't
	// need to import cmd. Avoids the cycle (cmd → setup → cmd).
	setup.SetDeviceLoginRunner(RunDeviceLogin)
}
