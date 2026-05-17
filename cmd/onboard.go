package cmd

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
	// blank import: register every Source via package init().
	_ "github.com/codag-megalith/codag-cli/internal/onboard/sources"
)

var onboardCmd = &cobra.Command{
	Use:   "onboard",
	Short: "Pre-warm the codag template cache from your historical logs",
	Long: `Bulk-ingest historical logs from your installed sources (vercel, aws,
kubectl, docker, gh, datadog, sentry, ...) and POST them to the codag
server's /v1/onboard/warm endpoint. The server templates each batch and
persists the templates to your org's template_cache so subsequent
` + "`codag wrap`" + ` calls hit the regex cache instead of paying the LLM
templater cost on every novel log shape.

Auto-detects which sources are reachable on this machine (CLI on PATH or
credentials in your codag config). Use --source to scope.

Examples:
  codag onboard                        # auto-detect + warm everything
  codag onboard --source vercel,aws
  codag onboard --since 24h --max-lines 50000
  codag onboard --dry-run              # preview cost, no upload
  codag onboard --scrub-pii            # mask emails/IPs/secrets pre-upload
  codag onboard --otlp --duration 10m  # spin up an OTLP/HTTP receiver
  codag onboard --files test4.log      # warm from local files (no creds)

Idempotent — re-runs are cheap thanks to ON CONFLICT DO UPDATE on the
server. Re-running with --since defaulting to "delta since last onboard"
is the v2 nice-to-have.`,
	RunE: runOnboard,
}

func init() {
	rootCmd.AddCommand(onboardCmd)
	onboardCmd.Flags().String("source", "", "Comma-separated source names (default: all detected)")
	onboardCmd.Flags().Duration("since", 7*24*time.Hour, "Lookback window")
	onboardCmd.Flags().Int("max-lines", 250_000, "Per-source line cap")
	onboardCmd.Flags().Bool("dry-run", false, "Show what would be ingested without uploading")
	onboardCmd.Flags().Bool("scrub-pii", false, "Mask emails/IPs/long-hex/bearer tokens before upload")
	onboardCmd.Flags().Bool("otlp", false, "Activate the OTLP/HTTP receiver source (requires --duration)")
	onboardCmd.Flags().Duration("duration", 10*time.Minute, "OTLP receiver lifetime when --otlp is set")
	onboardCmd.Flags().String("files", "", "Colon-separated local log file paths (activates the files source)")
	onboardCmd.Flags().String("server", "", "Override API server URL")
}

func runOnboard(cmd *cobra.Command, _ []string) error {
	flagSource, _ := cmd.Flags().GetString("source")
	since, _ := cmd.Flags().GetDuration("since")
	maxLines, _ := cmd.Flags().GetInt("max-lines")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	scrubPII, _ := cmd.Flags().GetBool("scrub-pii")
	otlp, _ := cmd.Flags().GetBool("otlp")
	otlpDur, _ := cmd.Flags().GetDuration("duration")
	files, _ := cmd.Flags().GetString("files")
	serverFlag, _ := cmd.Flags().GetString("server")

	// Activate opt-in sources by setting their env triggers.
	if otlp {
		_ = os.Setenv("CODAG_ONBOARD_OTLP_DURATION", otlpDur.String())
	}
	if files != "" {
		_ = os.Setenv("CODAG_ONBOARD_FILES", files)
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg == nil {
		cfg = &config.Config{}
	}

	allSources := onboard.All()
	selected := selectSources(allSources, flagSource, cfg)
	if len(selected) == 0 {
		fmt.Fprintln(os.Stderr, "no detected sources to onboard from.")
		fmt.Fprintln(os.Stderr, "Available source names:")
		for _, s := range allSources {
			ok, hint := s.Detect(cfg)
			marker := "✗"
			if ok {
				marker = "✓"
			}
			fmt.Fprintf(os.Stderr, "  %s %-12s %s\n", marker, s.Name(), hint)
		}
		fmt.Fprintln(os.Stderr, "\nFix the hints above (or pass --files / --otlp) and re-run.")
		return nil
	}

	opts := onboard.FetchOpts{Since: since, MaxLines: maxLines, ScrubPII: scrubPII}

	if dryRun {
		plans := onboard.PlanFor(selected, cfg, opts)
		fmt.Print(onboard.FormatPlan(plans))
		fmt.Println("\n(dry-run — nothing uploaded.)")
		return nil
	}

	// Show the plan one more time so the user sees the cost before we
	// start charging it. Skip the prompt — the user already opted in by
	// running the command. The pre-flight is informational.
	plans := onboard.PlanFor(selected, cfg, opts)
	fmt.Print(onboard.FormatPlan(plans))
	if scrubPII {
		fmt.Println("  PII scrub: ON (emails, IPv4, 32+-char hex, bearer tokens)")
	} else {
		fmt.Println("  PII scrub: OFF — pass --scrub-pii to mask emails/IPs/secrets pre-upload")
	}
	fmt.Println()

	client := api.New(config.ResolveServer(serverFlag))
	runner := onboard.NewRunner(client)
	runner.OnBatch = func(source string, batch int, resp *api.WarmResponse) {
		fmt.Fprintf(os.Stderr, "  %-12s batch %3d: +%4d templates (total %d, llm=%d, hits=%d)\n",
			source, batch, resp.TemplatesAdded, resp.TemplatesTotal, resp.LLMCalls, resp.CacheHits)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	stats, runErr := runner.Run(ctx, cfg, selected, opts)
	fmt.Print(stats.Report())
	if runErr != nil {
		return fmt.Errorf("warm errored on at least one source (see report): %w", runErr)
	}
	return nil
}

// selectSources resolves the --source flag against the detected set.
// Empty flag → all detected sources. Comma-list → the named ones (skipping
// any not registered or not detected, with a stderr warning).
func selectSources(all []onboard.Source, flag string, cfg *config.Config) []onboard.Source {
	if strings.TrimSpace(flag) == "" {
		var detected []onboard.Source
		for _, s := range all {
			if ok, _ := s.Detect(cfg); ok {
				detected = append(detected, s)
			}
		}
		return detected
	}
	wanted := map[string]bool{}
	for _, n := range strings.Split(flag, ",") {
		n = strings.TrimSpace(n)
		if n != "" {
			wanted[n] = true
		}
	}
	var out []onboard.Source
	for _, s := range all {
		if !wanted[s.Name()] {
			continue
		}
		ok, hint := s.Detect(cfg)
		if !ok {
			fmt.Fprintf(os.Stderr, "  skip %s: %s\n", s.Name(), hint)
			continue
		}
		out = append(out, s)
	}
	return out
}
