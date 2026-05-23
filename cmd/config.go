package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/spf13/cobra"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Get/set CLI configuration",
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a config value (server, telemetry, updates)",
	Args:  cobra.ExactArgs(2),
	RunE:  runConfigSet,
}

var configGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Print a config value (server, telemetry, updates)",
	Args:  cobra.ExactArgs(1),
	RunE:  runConfigGet,
}

var configShowCmd = &cobra.Command{
	Use:   "show",
	Short: "Print the resolved config (file path + active values)",
	RunE:  runConfigShow,
}

func init() {
	configCmd.AddCommand(configSetCmd)
	configCmd.AddCommand(configGetCmd)
	configCmd.AddCommand(configShowCmd)
}

func runConfigSet(_ *cobra.Command, args []string) error {
	key := strings.ToLower(strings.TrimSpace(args[0]))
	val := args[1]
	c, err := config.Load()
	if err != nil {
		return err
	}
	switch key {
	case "server":
		c.Server = val
	case "telemetry":
		switch strings.ToLower(val) {
		case "on", "true", "1", "yes":
			c.TelemetryOptOut = false
		case "off", "false", "0", "no":
			c.TelemetryOptOut = true
		default:
			return fmt.Errorf("telemetry: expected on|off, got %q", val)
		}
	case "updates", "update-check", "update_check":
		switch strings.ToLower(val) {
		case "on", "true", "1", "yes":
			c.UpdateCheckOptOut = false
		case "off", "false", "0", "no":
			c.UpdateCheckOptOut = true
		default:
			return fmt.Errorf("updates: expected on|off, got %q", val)
		}
	case "api-key", "api_key":
		return fmt.Errorf("api-key is no longer supported; sign in with `codag auth login`")
	default:
		return fmt.Errorf("unknown key %q (valid: server, telemetry, updates)", key)
	}
	if err := config.Save(c); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "saved %s -> %s\n", key, config.ConfigPath())
	return nil
}

func runConfigGet(_ *cobra.Command, args []string) error {
	key := strings.ToLower(strings.TrimSpace(args[0]))
	c, err := config.Load()
	if err != nil {
		return err
	}
	switch key {
	case "server":
		fmt.Println(c.Server)
	case "telemetry":
		if c.TelemetryOptOut {
			fmt.Println("off")
		} else {
			fmt.Println("on")
		}
	case "updates", "update-check", "update_check":
		if c.UpdateCheckOptOut {
			fmt.Println("off")
		} else {
			fmt.Println("on")
		}
	case "api-key", "api_key":
		return fmt.Errorf("api-key is no longer supported; sign in with `codag auth login`")
	default:
		return fmt.Errorf("unknown key %q (valid: server, telemetry, updates)", key)
	}
	return nil
}

func runConfigShow(_ *cobra.Command, _ []string) error {
	c, _ := config.Load()
	out := map[string]string{
		"config_file": config.ConfigPath(),
		"server":      config.ResolveServer(""),
		"telemetry":   "on",
		"updates":     "on",
	}
	if c != nil && c.AccessToken != "" {
		out["auth"] = "OAuth (signed in)"
	} else {
		out["auth"] = "(not signed in — run `codag auth login`)"
	}
	if c != nil && c.TelemetryOptOut {
		out["telemetry"] = "off"
	}
	if c != nil && c.UpdateCheckOptOut {
		out["updates"] = "off"
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}
