// Package setup implements `codag setup` — the one-shot installer that
// gets a developer from "binary on PATH" to "MCP-aware agents pulling
// codag for log work" with auth wired up.
//
// Four phases, in order:
//  1. codag account auth — without it, the server can't compact.
//  2. Detect installed agents (Claude Code, Cursor, Codex) and
//     register the MCP server in each one's config.
//  3. Optional per-provider API keys (Datadog, Sentry, etc.) for
//     tools that hit cloud APIs rather than local CLIs.
//  4. Optional historical-log pre-warm after showing the estimated cost.
//
// Idempotent: re-running clobbers stale binary paths, refreshes auth,
// and merges into existing MCP config without losing other entries.
package setup

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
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
	fmt.Println("Wires your codag account, registers MCP tools with installed agents,")
	fmt.Println("and optionally configures provider API keys.")
	fmt.Println()

	if !opts.SkipAuth {
		if err := stepAuth(opts); err != nil {
			return fmt.Errorf("auth step: %w", err)
		}
	} else {
		fmt.Println(dim("[1/4] auth: skipped (--skip-auth)"))
	}

	if !opts.SkipAgents {
		if err := stepAgents(opts); err != nil {
			return fmt.Errorf("agent registration step: %w", err)
		}
	} else {
		fmt.Println(dim("[2/4] agents: skipped (--skip-agents)"))
	}

	if !opts.SkipProviders {
		if err := stepProviders(opts); err != nil {
			return fmt.Errorf("provider auth step: %w", err)
		}
	} else {
		fmt.Println(dim("[3/4] providers: skipped (--skip-providers)"))
	}

	if !opts.SkipWarm {
		if err := stepWarm(opts); err != nil {
			// Non-fatal — warming is a quality-of-life pre-fetch, not a
			// correctness gate. Print the error and keep going so the
			// user still sees the success banner.
			fmt.Printf("  %s warm step: %v\n", red("✗"), err)
		}
	} else {
		fmt.Println(dim("[4/4] warm: skipped (--skip-warm)"))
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
	fmt.Println("If your agent was already running, restart it to pick up the new tools.")
	return nil
}

// stepAuth: sign in to codag via the OAuth device-code flow. The user's
// browser opens to console.codag.ai with a pre-filled user code; the CLI
// polls the token endpoint until the browser handshake completes.
//
// Successful token issuance is the truthful health signal — no separate
// pingHealth call needed.
func stepAuth(opts Options) error {
	fmt.Println(bold("[1/4] sign in to codag"))
	existing, _ := config.Load()
	server := config.ResolveServer("")
	fmt.Printf("  Server: %s\n", server)

	// Fast path: already signed in with a non-expired access token.
	now := time.Now().Unix()
	if existing != nil && existing.AccessToken != "" && (existing.ExpiresAt == 0 || existing.ExpiresAt > now) {
		fmt.Printf("  Found existing session (token %s)\n", maskKey(existing.AccessToken))
		if !confirm("  Sign in again as a different user?", false) {
			return nil
		}
	}

	if opts.PrintOnly {
		fmt.Println("  [dry-run] would run OAuth device-flow against " + server)
		return nil
	}

	// Real device flow lives in cmd/auth.go so `codag auth login` and
	// `codag setup` share exactly one implementation.
	return runDeviceLoginViaCmd()
}

// runDeviceLoginViaCmd is bound at init time by cmd/setup.go to the real
// implementation in cmd/auth.go (RunDeviceLogin). We can't import `cmd`
// from `internal/setup` directly without a cycle, so cmd/setup.go does
// the wiring on package init.
var runDeviceLoginViaCmd = func() error {
	return fmt.Errorf("device-login wiring not initialized (this is a build bug)")
}

// SetDeviceLoginRunner is called by cmd/setup.go init() to inject the
// real device-flow runner. Lets internal/setup stay free of cmd imports.
func SetDeviceLoginRunner(fn func() error) {
	runDeviceLoginViaCmd = fn
}

// stepAgents: detect + register MCP server with each installed agent.
func stepAgents(opts Options) error {
	fmt.Println()
	fmt.Println(bold("[2/4] register MCP server with installed agents"))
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
	fmt.Println(bold("[3/4] provider auth (optional)"))
	fmt.Println("  These tools work via your existing local CLI auth (no codag-side")
	fmt.Println("  config needed):")
	fmt.Println(dim("    tail_vercel       requires `vercel login`"))
	fmt.Println(dim("    tail_kubernetes   requires `kubectl config`"))
	fmt.Println(dim("    tail_aws_logs     requires `aws sso login` / `aws configure`"))
	fmt.Println(dim("    tail_gh_actions   requires `gh auth login`"))
	fmt.Println(dim("    tail_docker       requires Docker daemon access"))
	fmt.Println()
	fmt.Println("  These tools hit provider APIs and need codag-side keys:")
	for _, p := range cloudProviders {
		fmt.Printf("    %s%-18s%s %s\n", dim(""), p.Name, dim(""), dim(p.AuthHint))
	}
	fmt.Println()
	if !confirm("  Configure cloud-provider API keys now?", false) {
		fmt.Println(dim("  skipped — set later via `codag config set <provider>.<key> <value>`"))
		return nil
	}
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
	fmt.Println(bold("[4/4] pre-warm template cache (optional)"))
	cfg, _ := config.Load()
	if cfg == nil {
		cfg = &config.Config{}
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
	if !confirm("  Pre-warm now?", false) {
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

// suppress unused-import lint if exec turns out to not be needed elsewhere
var _ = exec.Command
