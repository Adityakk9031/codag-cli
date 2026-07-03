package cmd

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/setup"
	"github.com/spf13/cobra"
)

var configCmd = &cobra.Command{
	Use:   "config",
	Short: "Get/set CLI configuration",
}

var configSetCmd = &cobra.Command{
	Use:   "set <key> <value>",
	Short: "Set a config value (server, telemetry, updates, <provider>.<field>)",
	Long: `Set a config value.

Top-level keys: server, telemetry, updates.

Provider credentials use a <provider>.<field> key, e.g.:
  codag config set datadog.api_key <value>
  codag config set sentry.auth_token <value>
This is the non-interactive equivalent of the provider prompts in ` + "`codag setup`" + `.`,
	Args: cobra.ExactArgs(2),
	RunE: runConfigSet,
}

var configGetCmd = &cobra.Command{
	Use:   "get <key>",
	Short: "Print a config value (server, telemetry, updates, <provider>.<field>)",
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
	// `<provider>.<field>` routes to per-provider credentials (datadog.api_key,
	// sentry.auth_token, …) — the scriptable equivalent of `codag setup`.
	if provider, field, ok := strings.Cut(key, "."); ok {
		if err := setup.SetProviderField(c, provider, field, val); err != nil {
			return err
		}
		if err := config.Save(c); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "saved %s -> %s\n", key, config.ConfigPath())
		return nil
	}
	switch key {
	case "server":
		if err := validateServerURL(val); err != nil {
			return err
		}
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
		return fmt.Errorf("unknown key %q (valid: server, telemetry, updates, or <provider>.<field> such as datadog.api_key)", key)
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
	// `<provider>.<field>` reads per-provider credentials. Secret fields
	// (api_key, auth_token, …) are masked; host/org print in full.
	if provider, field, ok := strings.Cut(key, "."); ok {
		v, err := setup.DescribeProviderField(c, provider, field)
		if err != nil {
			return err
		}
		fmt.Println(v)
		return nil
	}
	// Report the RESOLVED value — including env overrides and defaults — so
	// `config get` always matches what the CLI actually does at runtime.
	switch key {
	case "server":
		fmt.Println(config.ResolveServer(""))
	case "telemetry":
		fmt.Println(onOff(!config.TelemetryDisabled()))
	case "updates", "update-check", "update_check":
		fmt.Println(onOff(!config.UpdateChecksDisabled()))
	case "api-key", "api_key":
		return fmt.Errorf("api-key is no longer supported; sign in with `codag auth login`")
	default:
		return fmt.Errorf("unknown key %q (valid: server, telemetry, updates, or <provider>.<field> such as datadog.api_key)", key)
	}
	return nil
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// validateServerURL rejects values that would only fail later with a
// confusing transport error (e.g. a host without a scheme).
func validateServerURL(val string) error {
	u, err := url.Parse(val)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("server must be a full URL like %s (got %q)", config.DefaultServer, val)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("server URL must use http or https (got %q)", val)
	}
	return nil
}

func runConfigShow(_ *cobra.Command, _ []string) error {
	c, _ := config.Load()
	// Resolved values (env overrides included), same as `config get`.
	out := map[string]string{
		"config_file": config.ConfigPath(),
		"server":      config.ResolveServer(""),
		"telemetry":   onOff(!config.TelemetryDisabled()),
		"updates":     onOff(!config.UpdateChecksDisabled()),
	}
	if c != nil && c.AccessToken != "" {
		out["auth"] = "OAuth (signed in)"
	} else {
		out["auth"] = "(not signed in — run `codag auth login`)"
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}
