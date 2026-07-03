package main

import (
	"fmt"
	"os"

	"github.com/codag-megalith/codag-cli/cmd"
)

func main() {
	err := cmd.Execute()
	if err == nil {
		return
	}
	// A wrapped child's non-zero exit propagates silently — its output
	// (and codag's summary) already went to the right streams.
	if code, ok := cmd.ChildExitCode(err); ok {
		os.Exit(code)
	}
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
