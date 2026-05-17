package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the CLI version",
	Run: func(_ *cobra.Command, _ []string) {
		if Commit != "none" || BuildDate != "unknown" {
			fmt.Printf("codag %s (%s) built %s\n", Version, Commit, BuildDate)
			return
		}
		fmt.Println("codag", Version)
	},
}
