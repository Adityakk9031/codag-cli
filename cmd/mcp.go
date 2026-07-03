package cmd

import (
	"github.com/spf13/cobra"

	"github.com/codag-megalith/codag-cli/internal/mcp"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "MCP server (Model Context Protocol) operations",
	Long: `Subcommands for running and inspecting the codag MCP server.

The MCP server exposes codag's log-tail tools to any MCP-aware agent —
Claude Code, Cursor, Codex, Continue, Cline. Use 'codag setup' to register
this server with your installed agents in one shot.`,
}

var mcpServeCmd = &cobra.Command{
	Use:   "serve",
	Short: "Run the codag MCP server over stdio",
	Long: `Starts an MCP server on stdin/stdout. Designed to be invoked by an MCP
client (agent), not by humans directly.

Manual smoke test:
  echo '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | codag mcp serve

For agent registration use:
  codag setup`,
	RunE: func(cmd *cobra.Command, args []string) error {
		s := mcp.NewServer(Version)
		mcp.RegisterAll(s)
		return s.Serve()
	},
}

func init() {
	mcpCmd.AddCommand(mcpServeCmd)
}
