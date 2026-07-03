package cmd

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/codag-megalith/codag-cli/internal/analytics"
	"github.com/codag-megalith/codag-cli/internal/auth"
	"github.com/codag-megalith/codag-cli/internal/config"
)

var authCmd = &cobra.Command{
	Use:   "auth",
	Short: "Sign in / out and inspect token state",
	Long: `Manage your codag CLI authentication.

Use these subcommands when you want account-backed features:

  codag auth login    Open the browser, sign in, save the token.
  codag auth logout   Wipe local tokens.
  codag auth refresh  Force-refresh the access token.
  codag auth status   Show current sign-in state.`,
}

var authLoginCmd = &cobra.Command{
	Use:   "login",
	Short: "Sign in via the browser (OAuth device-code flow)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return RunDeviceLogin()
	},
}

var authLogoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Clear stored access + refresh tokens",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := auth.ClearTokens(); err != nil {
			return err
		}
		fmt.Println("✓ signed out (tokens cleared)")
		return nil
	},
}

var authRefreshCmd = &cobra.Command{
	Use:   "refresh",
	Short: "Force-refresh the access token (also runs implicitly on 401)",
	RunE: func(cmd *cobra.Command, args []string) error {
		// The user asked for a fresh token — treat the current one as
		// rejected so the recent-refresh reuse window doesn't return it.
		tok, err := auth.ForceRefresh(config.ResolveAccessToken())
		if err != nil {
			return err
		}
		fmt.Printf("✓ token refreshed (%s)\n", maskToken(tok))
		return nil
	},
}

var authStatusCmd = &cobra.Command{
	Use:     "status",
	Short:   "Show current sign-in state",
	Aliases: []string{"whoami"},
	RunE: func(cmd *cobra.Command, args []string) error {
		asJSON, _ := cmd.Flags().GetBool("json")
		return printAuthStatus(asJSON)
	},
}

// whoamiCmd is the top-level alias most users will type.
var whoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Show current sign-in state (alias for `codag auth status`)",
	RunE: func(cmd *cobra.Command, args []string) error {
		asJSON, _ := cmd.Flags().GetBool("json")
		return printAuthStatus(asJSON)
	},
}

// printAuthStatus is shared by `auth status` and `whoami`. asJSON emits a
// machine-readable shape for agents/scripts ("am I signed in?").
func printAuthStatus(asJSON bool) error {
	cfg, _ := config.Load()
	server := config.ResolveServer("")
	if cfg == nil || cfg.AccessToken == "" {
		if asJSON {
			return jsonOut(map[string]any{"signed_in": false, "server": server})
		}
		fmt.Println("not signed in. run `codag auth login` to sign in via your browser.")
		return nil
	}

	out := map[string]any{
		"signed_in":    true,
		"server":       server,
		"access_token": maskToken(cfg.AccessToken),
	}
	if cfg.ExpiresAt > 0 {
		out["expires_at"] = cfg.ExpiresAt
	}
	info, whoErr := auth.DefaultEndpoints().Whoami(cfg.AccessToken)
	if whoErr != nil {
		out["server_check"] = fmt.Sprintf("failed: %v", whoErr)
	} else {
		out["server_check"] = "ok"
		for jsonKey, infoKey := range map[string]string{"user": "email", "org": "org_name", "role": "role"} {
			if v, ok := info[infoKey]; ok {
				out[jsonKey] = v
			}
		}
	}

	if asJSON {
		return jsonOut(out)
	}
	fmt.Printf("server:        %s\n", server)
	fmt.Printf("access token:  %s\n", out["access_token"])
	if cfg.ExpiresAt > 0 {
		ttl := time.Until(time.Unix(cfg.ExpiresAt, 0))
		if ttl > 0 {
			fmt.Printf("expires:       in %s\n", ttl.Round(time.Second))
		} else {
			fmt.Printf("expires:       %s ago (refresh will run on next request)\n", (-ttl).Round(time.Second))
		}
	}
	if whoErr != nil {
		fmt.Printf("server check:  failed (%v)\n", whoErr)
		return nil
	}
	for _, row := range []struct{ label, key string }{{"user", "user"}, {"org", "org"}, {"role", "role"}} {
		if v, ok := out[row.key]; ok {
			fmt.Printf("%-14s %v\n", row.label+":", v)
		}
	}
	return nil
}

// RunDeviceLogin runs the full OAuth device-code flow once. Exposed so
// `codag setup` can reuse it without duplicating the logic.
func RunDeviceLogin() error {
	endpoints := auth.DefaultEndpoints()
	dc, err := endpoints.RequestDeviceCode()
	if err != nil {
		return fmt.Errorf("start device flow: %w", err)
	}
	url := auth.VerificationURL(dc)
	fmt.Println()
	fmt.Println("Opening your browser to sign in to codag…")
	fmt.Println()
	fmt.Printf("  %s\n", url)
	fmt.Println()
	fmt.Printf("  user code:  %s\n", dc.UserCode)
	fmt.Printf("  expires in: %ds\n", dc.ExpiresIn)
	fmt.Println()
	fmt.Println("  (If the browser didn't open, copy the URL above.)")
	auth.OpenBrowser(url)

	tr, err := endpoints.PollToken(dc)
	if err != nil {
		return err
	}
	if err := auth.SaveTokens(tr); err != nil {
		return fmt.Errorf("save tokens: %w", err)
	}
	// Alias the anonymous CLI distinct_id to the server-known user_id so
	// console/server/CLI events join on one person profile in PostHog.
	if info, werr := endpoints.Whoami(tr.AccessToken); werr == nil {
		var uid string
		switch v := info["user_id"].(type) {
		case float64:
			uid = fmt.Sprintf("%.0f", v)
		case int:
			uid = fmt.Sprintf("%d", v)
		case string:
			uid = v
		}
		email, _ := info["email"].(string)
		analytics.Identify(uid, email)
		analytics.Capture("cli_login_completed", map[string]any{"has_org": info["org_id"] != nil})
	}
	if tr.User != "" {
		fmt.Printf("\n✓ signed in as %s", tr.User)
		if tr.Org != "" {
			fmt.Printf(" (org: %s", tr.Org)
			if tr.Role != "" {
				fmt.Printf(", role: %s", tr.Role)
			}
			fmt.Print(")")
		}
		fmt.Println()
	} else {
		fmt.Println("\n✓ signed in")
	}
	return nil
}

func init() {
	authCmd.AddCommand(authLoginCmd)
	authCmd.AddCommand(authLogoutCmd)
	authCmd.AddCommand(authRefreshCmd)
	authCmd.AddCommand(authStatusCmd)
	authStatusCmd.Flags().Bool("json", false, "Emit machine-readable JSON to stdout")
	whoamiCmd.Flags().Bool("json", false, "Emit machine-readable JSON to stdout")
}

func maskToken(tok string) string {
	if len(tok) <= 10 {
		return "****"
	}
	return tok[:6] + "…" + tok[len(tok)-4:]
}
