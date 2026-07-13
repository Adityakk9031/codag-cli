package setup

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

type Options struct {
	PrintOnly  bool
	SkipAgents bool
}

// Run is the entry point invoked by `codag setup`.
func Run(opts Options) error {
	fmt.Println()
	fmt.Println(bold("codag setup"))
	fmt.Println("Registers MCP tools with installed agents.")
	fmt.Println("No Codag account is required.")
	fmt.Println()

	ensureExecutableOnPath(opts)

	if !opts.SkipAgents {
		if err := stepAgents(opts); err != nil {
			return fmt.Errorf("agent registration step: %w", err)
		}
	} else {
		fmt.Println(dim("agents: skipped (--skip-agents)"))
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
	fmt.Println("Sign in later for Pro compaction and account features:")
	fmt.Println("  codag auth login")
	fmt.Println()
	fmt.Println("If your agent was already running, restart it to pick up the new tools.")
	return nil
}

// stepAgents: detect + register MCP server with each installed agent.
func stepAgents(opts Options) error {
	fmt.Println()
	fmt.Println(bold("Register MCP server with installed agents"))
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

// colorsEnabled gates all ANSI styling: piping `codag setup | tee`, CI
// logs, and NO_COLOR (https://no-color.org) all get plain text.
var colorsEnabled = shouldColor(os.Getenv("NO_COLOR"), stdoutIsTerminal())

func shouldColor(noColorEnv string, stdoutIsTTY bool) bool {
	return noColorEnv == "" && stdoutIsTTY
}

func stdoutIsTerminal() bool {
	stat, err := os.Stdout.Stat()
	return err == nil && (stat.Mode()&os.ModeCharDevice) != 0
}

func style(code, s string) string {
	if !colorsEnabled {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func bold(s string) string   { return style("1", s) }
func dim(s string) string    { return style("2", s) }
func green(s string) string  { return style("32", s) }
func yellow(s string) string { return style("33", s) }
func red(s string) string    { return style("31", s) }
