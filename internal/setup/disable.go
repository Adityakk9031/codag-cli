package setup

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type DisableOptions struct {
	PrintOnly bool
}

// RunDisable unregisters codag's MCP server from known agent config files.
// It does not remove auth tokens, provider config, or the codag binary.
func RunDisable(opts DisableOptions) error {
	fmt.Println()
	fmt.Println(bold("codag disable"))
	fmt.Println("Removes codag MCP tools from known agent configs.")
	fmt.Println(dim("Your codag account, tokens, provider keys, and CLI binary are left intact."))
	fmt.Println()

	targets := knownMCPConfigTargets()
	removed := 0
	failures := 0

	for _, target := range []struct {
		name string
		bin  string
		args []string
	}{
		{name: "Claude Code", bin: "claude", args: []string{"mcp", "remove", "codag"}},
		{name: "Codex", bin: "codex", args: []string{"mcp", "remove", "codag"}},
	} {
		if _, err := exec.LookPath(target.bin); err != nil {
			continue
		}
		if opts.PrintOnly {
			fmt.Printf("  [dry-run] would run `%s %s`\n", target.bin, strings.Join(target.args, " "))
			continue
		}
		if err := registerViaCLI(target.bin, target.args); err != nil {
			fmt.Printf("  %s %s: CLI removal unavailable; trying config files\n", dim("-"), target.name)
			continue
		}
		removed++
		fmt.Printf("  %s %s: removed via CLI\n", green("✓"), target.name)
	}

	for _, target := range targets {
		if _, err := os.Stat(target.Path); err != nil {
			if os.IsNotExist(err) {
				fmt.Printf("  %s %s: no config at %s\n", dim("-"), target.Name, dim(target.Path))
				continue
			}
			fmt.Printf("  %s %s: %v\n", red("✗"), target.Name, err)
			failures++
			continue
		}
		if opts.PrintOnly {
			fmt.Printf("  [dry-run] would remove codag from %s at %s\n", target.Name, target.Path)
			continue
		}
		ok, err := removeMCPJSON(target.Path, "codag")
		if err != nil {
			fmt.Printf("  %s %s: %v\n", red("✗"), target.Name, err)
			failures++
			continue
		}
		if !ok {
			fmt.Printf("  %s %s: codag entry not present\n", dim("-"), target.Name)
			continue
		}
		removed++
		fmt.Printf("  %s %s: removed codag MCP entry\n", green("✓"), target.Name)
	}

	if failures > 0 {
		return fmt.Errorf("failed to update %d MCP config file(s)", failures)
	}
	if opts.PrintOnly {
		return nil
	}
	fmt.Println()
	if removed == 0 {
		fmt.Println(yellow("No codag MCP entries found in known agent configs."))
	} else {
		fmt.Println(green("✓ codag MCP disabled."))
		fmt.Println("Restart any running agents so they reload their MCP tool list.")
	}
	fmt.Println(dim("Run `codag setup` later to re-enable MCP tools."))
	return nil
}
