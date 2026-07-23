package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// versionLine is shared by `codag version` and `codag --version` so the two
// spellings can never drift apart.
func versionLine() string {
	if Commit != "none" || BuildDate != "unknown" {
		return fmt.Sprintf("codag %s (%s) built %s", Version, Commit, BuildDate)
	}
	return "codag " + Version
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the CLI version",
	Run: func(_ *cobra.Command, _ []string) {
		fmt.Println(versionLine())
	},
}
