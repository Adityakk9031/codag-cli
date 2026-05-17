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

The standard flow is run automatically by 'codag setup'. Use these
subcommands when you want finer control:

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
		tok, err := auth.ForceRefresh()
		if err != nil {
			return err
		}
		fmt.Printf("✓ token refreshed (%s…%s)\n", tok[:6], tok[len(tok)-4:])
		return nil
	},
}

var authStatusCmd = &cobra.Command{
	Use:     "status",
	Short:   "Show current sign-in state",
	Aliases: []string{"whoami"},
	RunE: func(cmd *cobra.Command, args []string) error {
		return printAuthStatus()
	},
}

// whoamiCmd is the top-level alias most users will type.
var whoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Show current sign-in state (alias for `codag auth status`)",
	RunE: func(cmd *cobra.Command, args []string) error {
		return printAuthStatus()
	},
}

// printAuthStatus is shared by `auth status` and `whoami`.
func printAuthStatus() error {
	cfg, _ := config.Load()
	server := config.ResolveServer("")
	if cfg == nil || cfg.AccessToken == "" {
		fmt.Println("not signed in. run `codag auth login` to sign in via your browser.")
		return nil
	}
	fmt.Printf("server:        %s\n", server)
	fmt.Printf("access token:  %s…%s\n", cfg.AccessToken[:6], cfg.AccessToken[len(cfg.AccessToken)-4:])
	if cfg.ExpiresAt > 0 {
		ttl := time.Until(time.Unix(cfg.ExpiresAt, 0))
		if ttl > 0 {
			fmt.Printf("expires:       in %s\n", ttl.Round(time.Second))
		} else {
			fmt.Printf("expires:       %s ago (refresh will run on next request)\n", (-ttl).Round(time.Second))
		}
	}
	info, err := auth.DefaultEndpoints().Whoami(cfg.AccessToken)
	if err != nil {
		fmt.Printf("server check:  failed (%v)\n", err)
		return nil
	}
	if u, ok := info["email"]; ok {
		fmt.Printf("user:          %v\n", u)
	}
	if o, ok := info["org_name"]; ok {
		fmt.Printf("org:           %v\n", o)
	}
	if r, ok := info["role"]; ok {
		fmt.Printf("role:          %v\n", r)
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
	url := dc.VerificationURIComplete
	if url == "" {
		url = dc.VerificationURI + "?code=" + dc.UserCode
	}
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
}
