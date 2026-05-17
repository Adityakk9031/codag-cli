package cmd

import (
	"github.com/spf13/cobra"

	"github.com/codag-megalith/codag-cli/internal/setup"
)

var disableCmd = &cobra.Command{
	Use:   "disable",
	Short: "Remove codag MCP tools from installed agents",
	Long: `Remove codag's MCP server registration from known agent configs.

This leaves your codag account, auth tokens, provider keys, and CLI binary in
place. Re-enable later with 'codag setup'.`,
	RunE: func(cmd *cobra.Command, args []string) error {
		printOnly, _ := cmd.Flags().GetBool("print-only")
		return setup.RunDisable(setup.DisableOptions{PrintOnly: printOnly})
	},
}

func init() {
	disableCmd.Flags().Bool("print-only", false, "Print actions without writing agent config")
}
