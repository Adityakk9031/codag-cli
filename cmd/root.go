package cmd

import (
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/analytics"
	"github.com/codag-megalith/codag-cli/internal/config"
	updatecheck "github.com/codag-megalith/codag-cli/internal/update"
	"github.com/spf13/cobra"
)

var (
	Version   = "dev" // injected via ldflags on release builds; see resolveVersion
	Commit    = "none"
	BuildDate = "unknown"
)

func init() {
	buildInfo := ""
	if bi, ok := debug.ReadBuildInfo(); ok {
		buildInfo = bi.Main.Version
	}
	Version = resolveVersion(Version, buildInfo)
}

// resolveVersion picks the version the binary reports: the ldflags-injected
// value when present (release builds), else the module version Go stamps on
// `go install ...@vX.Y.Z` binaries, else "dev" (local `go build`). Without
// the build-info fallback, go-install users saw a stale hardcoded version
// and a permanent false "update available" nag.
func resolveVersion(injected, buildInfo string) string {
	if injected != "" && injected != "dev" {
		return injected
	}
	if buildInfo != "" && buildInfo != "(devel)" {
		return strings.TrimPrefix(buildInfo, "v")
	}
	return "dev"
}

func isDevBuild() bool { return Version == "dev" }

var (
	cmdStart    time.Time
	cmdName     string
	cmdFullPath string
)

const (
	autoUpdateInterval = 24 * time.Hour
	autoUpdateTimeout  = 2 * time.Second
)

var rootCmd = &cobra.Command{
	Use:   "codag",
	Short: "Token-efficient log compression for AI agents",
	Long: `codag compresses log streams into compact summaries for LLM context windows.

Drop it between any log source (vercel, railway, aws, datadog, sentry, kubectl, etc.)
and your agent to reduce noisy raw output.

Quick start:
  $ codag setup                                       # one-time: register MCP tools with agents
  $ codag wrap -- vercel logs --since=1h              # wrap a provider CLI
  $ codag wrap -- cat /var/log/app.log                # wrap a local file
  $ kubectl logs my-pod | codag wrap                  # or pipe stdin
  $ codag help-llm                                    # paste into an agent for usage
  $ codag disable                                     # remove codag MCP tools from agents`,
	SilenceUsage:  true,
	SilenceErrors: true,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		analytics.Init(Version)
		maybeReportUpdate(cmd)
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
	// A wrapped child's own exit code is not a CLI failure.
	_, isChildExit := ChildExitCode(err)
	if cmdName != "" {
		event := "cli_command_completed"
		props := map[string]any{
			"command":     cmdName,
			"fullpath":    cmdFullPath,
			"duration_ms": time.Since(cmdStart).Milliseconds(),
			"ok":          err == nil || isChildExit,
		}
		if err != nil && !isChildExit {
			event = "cli_command_failed"
			addTelemetryError(props, err)
		}
		analytics.Capture(event, props)
	}
	analytics.Shutdown()
	return err
}

func init() {
	// Setting Version makes cobra register --version (and -v) on the root
	// command; the template mirrors `codag version` exactly. The version
	// check runs before PersistentPreRun, so no analytics/update-check
	// fires for a bare version query.
	rootCmd.Version = Version
	rootCmd.SetVersionTemplate(versionLine() + "\n")

	rootCmd.AddCommand(wrapCmd)
	rootCmd.AddCommand(configCmd)
	rootCmd.AddCommand(helpLLMCmd)
	rootCmd.AddCommand(versionCmd)
	rootCmd.AddCommand(updateCmd)
	rootCmd.AddCommand(mcpCmd)
	rootCmd.AddCommand(setupCmd)
	rootCmd.AddCommand(disableCmd)
	rootCmd.AddCommand(authCmd)
	rootCmd.AddCommand(whoamiCmd)

	for _, c := range []*cobra.Command{wrapCmd} {
		c.Flags().String("server", "", "Override API server URL (default: from config or env CODAG_SERVER)")
		c.Flags().Bool("json", false, "Emit machine-readable JSON to stdout")
		c.Flags().Bool("quiet", false, "Suppress the human-friendly summary on stderr")
	}
}

func maybeReportUpdate(cmd *cobra.Command) {
	if !shouldAutoCheckUpdate(cmd) {
		return
	}

	cfg, err := config.Load()
	if err != nil || cfg == nil {
		return
	}
	now := time.Now()
	if cfg.LastUpdateCheckAt > 0 && now.Sub(time.Unix(cfg.LastUpdateCheckAt, 0)) < autoUpdateInterval {
		return
	}

	_ = config.Modify(func(c *config.Config) error {
		c.LastUpdateCheckAt = now.Unix()
		return nil
	})

	info, err := updatecheck.New(autoUpdateTimeout).Check(Version)
	if err != nil {
		return
	}
	_ = config.Modify(func(c *config.Config) error {
		c.LastUpdateLatest = info.Latest
		return nil
	})
	if !info.Available {
		return
	}

	fmt.Fprintf(os.Stderr, "codag %s is available (current %s). Run `codag update`.\n", info.Latest, info.Current)
}

func shouldAutoCheckUpdate(cmd *cobra.Command) bool {
	// A dev/source build has no comparable release version — any check
	// would nag forever.
	if cmd == nil || isDevBuild() || config.UpdateChecksDisabled() || os.Getenv("CI") != "" {
		return false
	}
	if !stderrIsTerminal() {
		return false
	}
	path := cmd.CommandPath()
	if path == "codag wrap" ||
		path == "codag help-llm" ||
		path == "codag update" ||
		strings.HasPrefix(path, "codag completion") ||
		strings.Contains(path, "__complete") ||
		strings.HasPrefix(path, "codag mcp") ||
		strings.HasPrefix(path, "codag config") {
		return false
	}
	if flag := cmd.Flags().Lookup("json"); flag != nil && flag.Changed {
		return false
	}
	return true
}

func stderrIsTerminal() bool {
	stat, err := os.Stderr.Stat()
	return err == nil && (stat.Mode()&os.ModeCharDevice) != 0
}
