package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/codag-megalith/codag-cli/internal/config"
	updatecheck "github.com/codag-megalith/codag-cli/internal/update"
)

const updateCheckTimeout = 10 * time.Second

var updateCmd = &cobra.Command{
	Use:   "update",
	Short: "Check for a newer Codag CLI release",
	RunE:  runUpdate,
}

func init() {
	updateCmd.Flags().Bool("json", false, "Emit machine-readable JSON to stdout")
}

func runUpdate(cmd *cobra.Command, _ []string) error {
	info, err := updatecheck.New(updateCheckTimeout).Check(Version)
	if err != nil {
		return err
	}
	if isDevBuild() {
		// A source build has no comparable version — report the latest
		// release without claiming an upgrade is "available".
		info.Available = false
	}
	rememberUpdateCheck(info)

	asJSON, _ := cmd.Flags().GetBool("json")
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(info)
	}

	if isDevBuild() {
		fmt.Printf("codag dev (source build); latest release is %s.\n", info.Latest)
		fmt.Printf("Install a release build with: %s\n", updatecheck.InstallCommand)
		return nil
	}

	if info.Available {
		fmt.Printf("codag %s is available (current %s).\n", info.Latest, info.Current)
		fmt.Printf("Update with: %s\n", updatecheck.InstallCommand)
		if info.URL != "" {
			fmt.Printf("Release: %s\n", info.URL)
		}
		return nil
	}

	fmt.Printf("codag %s is up to date.\n", info.Current)
	return nil
}

func rememberUpdateCheck(info *updatecheck.Info) {
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		return
	}
	cfg.LastUpdateCheckAt = time.Now().Unix()
	if info != nil {
		cfg.LastUpdateLatest = info.Latest
	}
	_ = config.Save(cfg)
}
