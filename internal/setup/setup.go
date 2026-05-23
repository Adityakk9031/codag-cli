package setup

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
	// Register every source via package init().
	_ "github.com/codag-megalith/codag-cli/internal/onboard/sources"
)

type Options struct {
	PrintOnly     bool
	SkipAuth      bool
	SkipAgents    bool
	SkipProviders bool
	SkipWarm      bool
}

// Run is the entry point invoked by `codag setup`.
func Run(opts Options) error {
	fmt.Println()
	fmt.Println(bold("codag setup"))
	fmt.Println("Registers MCP tools with installed agents and optionally")
	fmt.Println("configures provider API keys. No Codag account is required.")
	fmt.Println()

	ensureExecutableOnPath(opts)

	if !opts.SkipAgents {
		if err := stepAgents(opts); err != nil {
			return fmt.Errorf("agent registration step: %w", err)
		}
	} else {
		fmt.Println(dim("[1/3] agents: skipped (--skip-agents)"))
	}

	if !opts.SkipProviders {
		if err := stepProviders(opts); err != nil {
			return fmt.Errorf("provider auth step: %w", err)
		}
	} else {
		fmt.Println(dim("[2/3] providers: skipped (--skip-providers)"))
	}

	if !opts.SkipWarm {
		if err := stepWarm(opts); err != nil {
			// Non-fatal — warming is a quality-of-life pre-fetch, not a
			// correctness gate. Print the error and keep going so the
			// user still sees the success banner.
			fmt.Printf("  %s warm step: %v\n", red("✗"), err)
		}
	} else {
		fmt.Println(dim("[3/3] warm: skipped (--skip-warm)"))
	}

	fmt.Println()
	fmt.Println(green("✓ setup complete."))
	fmt.Println()
	fmt.Println("Try now:")
	fmt.Println("  codag wrap -- cat /path/to/app.log")
	fmt.Println("  codag wrap -- vercel logs --since=1h")
	fmt.Println()
	fmt.Println("Try in your agent:")
	fmt.Println(`  "tail my Vercel logs from the last hour"`)
	fmt.Println(`  "show me errors in the prod-api kubernetes deployment"`)
	fmt.Println(`  "what's wrong with GitHub Actions run 12345678"`)
	fmt.Println()
	fmt.Println("Sign in later for capsule/parse mode or cache pre-warm:")
	fmt.Println("  codag auth login")
	fmt.Println()
	fmt.Println("If your agent was already running, restart it to pick up the new tools.")
	return nil
}

// stepAgents: detect + register MCP server with each installed agent.
func stepAgents(opts Options) error {
	fmt.Println()
	fmt.Println(bold("[1/3] register MCP server with installed agents"))
	bin, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate codag binary: %w", err)
	}
	fmt.Printf("  codag binary: %s\n", bin)

	detected := detectAgents()
	if len(detected) == 0 {
		fmt.Println(yellow("  ! no MCP-aware agents detected. Skipping."))
		fmt.Println(dim("    Install Claude Code, Cursor, or Codex, then re-run `codag setup`."))
		return nil
	}

	fmt.Println("  Detected:")
	for _, a := range detected {
		fmt.Printf("    %s %s — %s\n", green("✓"), a.Name, dim(a.LocationHint))
	}

	if !confirm("  Register codag MCP server with the detected agents?", true) {
		fmt.Println(dim("  skipped."))
		return nil
	}

	for _, a := range detected {
		if opts.PrintOnly {
			fmt.Printf("  [dry-run] would register codag with %s via %s\n", a.Name, a.RegisterMethod)
			continue
		}
		if err := a.Register(bin); err != nil {
			fmt.Printf("  %s %s: %v\n", red("✗"), a.Name, err)
			continue
		}
		fmt.Printf("  %s %s: registered\n", green("✓"), a.Name)
	}
	return nil
}

// stepProviders: optional per-provider API-key prompts.
//
// UX: previously this was all-or-nothing — one y/n gate, then iterate
// every provider's prompts in sequence. Users who only wanted to
// configure one provider had to press Enter through every other one.
//
// Now: a single outer y/n gates the step, then each provider gets its
// own [y/N/q] prompt. `y` enters the provider's fields, `N` (default)
// skips it, `q` quits the whole step. Re-running setup is also fine —
// already-set fields show their masked value as a hint and Enter keeps
// the existing value.
func stepProviders(opts Options) error {
	fmt.Println()
	fmt.Println(bold("[2/3] provider auth (optional)"))
	fmt.Println("  Skip this unless you want Codag to fetch directly from SaaS APIs.")
	fmt.Println(dim("  Local CLIs already use your existing vercel/kubectl/aws/gh/docker auth."))
	if !confirm("  Configure provider API keys now?", false) {
		fmt.Println(dim("  skipped — set later via `codag setup` or `codag config set <provider>.<key> <value>`"))
		return nil
	}
	fmt.Println()
	fmt.Println("  Provider APIs that need keys:")
	for _, p := range cloudProviders {
		fmt.Printf("    %-22s %s\n", p.Name, dim(p.AuthHint))
	}
	fmt.Println()
	cfg, _ := config.Load()
	if cfg == nil {
		cfg = &config.Config{}
	}
	if cfg.Providers == nil {
		cfg.Providers = map[string]config.ProviderAuth{}
	}
	for _, p := range cloudProviders {
		fmt.Println()
		// Per-provider gate: y enters fields, N skips, q quits the step.
		// Default is N so a user who started step 3 to set up just one
		// provider can hold Enter to fly past the rest.
		choice := strings.ToLower(prompt("  Configure " + p.Name + "? [y/N/q]: "))
		if choice == "q" || choice == "quit" {
			fmt.Println(dim("  quit — set the rest later via `codag config set ...`"))
			break
		}
		if choice != "y" && choice != "yes" {
			continue
		}
		fmt.Println(dim("  -- " + p.Name + " --"))
		entry := cfg.Providers[p.Key]
		dirty := false
		for _, f := range p.Fields {
			cur := getField(entry, f.Field)
			label := "  " + f.Label
			if cur != "" {
				label += " (" + maskKey(cur) + ", press Enter to keep)"
			}
			label += ": "
			val := prompt(label)
			if val == "" {
				continue
			}
			setField(&entry, f.Field, val)
			dirty = true
		}
		if dirty {
			cfg.Providers[p.Key] = entry
			fmt.Println(green("    ✓ " + p.Name + " saved"))
		}
	}
	if opts.PrintOnly {
		fmt.Println(dim("  [dry-run] would save provider auth (no disk write)"))
		return nil
	}
	return config.Save(cfg)
}

// stepWarm: optional bulk pre-warm of the org's template_cache from the
// user's own historical logs. Auto-detects which sources are reachable
// (binary on PATH, creds in cfg.Providers, or local files). Defaults to a
// conservative 24h window with a 50k line/source cap so the auto-warm
// during initial setup stays cheap; the standalone `codag onboard`
// command keeps the wider 7d × 250k defaults.
func stepWarm(opts Options) error {
	fmt.Println()
	fmt.Println(bold("[3/3] pre-warm template cache (optional)"))
	cfg, _ := config.Load()
	if cfg == nil || (cfg.AccessToken == "" && cfg.RefreshToken == "") {
		fmt.Println(dim("  skipped — cache pre-warm requires an account."))
		fmt.Println(dim("  Run `codag auth login`, then `codag onboard` when ready."))
		return nil
	}
	fmt.Println("  Optional. This scans configured sources and sends recent scrubbed logs")
	fmt.Println("  to your Codag server so future grouping starts warmer.")
	if !confirm("  Scan and pre-warm now?", false) {
		fmt.Println(dim("  skipped — run `codag onboard` later when ready."))
		return nil
	}
	all := onboard.All()
	available := make([]onboard.Source, 0, len(all))
	for _, s := range all {
		if ok, _ := s.Detect(cfg); ok {
			available = append(available, s)
		}
	}
	if len(available) == 0 {
		fmt.Println(dim("  No reachable sources detected — skipping."))
		fmt.Println(dim("  Run `codag onboard --files <path>` later to warm from local logs,"))
		fmt.Println(dim("  or revisit after configuring vercel/aws/datadog/etc."))
		return nil
	}
	warmOpts := onboard.FetchOpts{
		Since:    24 * time.Hour,
		MaxLines: 50_000,
		ScrubPII: true,
	}
	plans := onboard.PlanFor(available, cfg, warmOpts)
	fmt.Print(onboard.FormatPlan(plans))
	fmt.Println(dim("  This sends recent log lines to your codag server with PII scrub ON"))
	fmt.Println(dim("  (emails, IPv4 addresses, long hex tokens, and bearer tokens)."))
	if !confirm("  Continue with pre-warm?", false) {
		fmt.Println(dim("  Skipped — run `codag onboard` later when ready."))
		return nil
	}
	if opts.PrintOnly {
		fmt.Println(dim("  [dry-run] would POST batches to /v1/onboard/warm"))
		return nil
	}
	client := api.New(config.ResolveServer(""))
	runner := onboard.NewRunner(client)
	runner.OnBatch = func(source string, batch int, resp *api.WarmResponse) {
		fmt.Fprintf(os.Stderr, "  %-12s batch %3d: +%4d templates\n",
			source, batch, resp.TemplatesAdded)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	stats, err := runner.Run(ctx, cfg, available, warmOpts)
	fmt.Print(stats.Report())
	return err
}

// ---- small helpers ----

var stdinReader = bufio.NewReader(os.Stdin)

func prompt(label string) string {
	fmt.Print(label)
	line, err := stdinReader.ReadString('\n')
	if err != nil {
		return ""
	}
	return strings.TrimSpace(line)
}

func confirm(label string, def bool) bool {
	suffix := " [y/N]: "
	if def {
		suffix = " [Y/n]: "
	}
	resp := strings.ToLower(prompt(label + suffix))
	if resp == "" {
		return def
	}
	return resp == "y" || resp == "yes"
}

func maskKey(k string) string {
	if len(k) <= 8 {
		return "****"
	}
	return k[:4] + "…" + k[len(k)-4:]
}

func bold(s string) string   { return "\x1b[1m" + s + "\x1b[0m" }
func dim(s string) string    { return "\x1b[2m" + s + "\x1b[0m" }
func green(s string) string  { return "\x1b[32m" + s + "\x1b[0m" }
func yellow(s string) string { return "\x1b[33m" + s + "\x1b[0m" }
func red(s string) string    { return "\x1b[31m" + s + "\x1b[0m" }
