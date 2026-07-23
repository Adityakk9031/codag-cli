package cmd

import (
	"bytes"
	"testing"
)

func TestVersionFlagMatchesVersionCommand(t *testing.T) {
	var buf bytes.Buffer
	rootCmd.SetOut(&buf)
	rootCmd.SetArgs([]string{"--version"})
	defer func() {
		rootCmd.SetOut(nil)
		rootCmd.SetArgs(nil)
		// Cobra's version flag persists on the command tree; reset so
		// later in-process Execute calls aren't polluted.
		_ = rootCmd.Flags().Set("version", "false")
	}()
	if err := rootCmd.Execute(); err != nil {
		t.Fatalf("codag --version: %v", err)
	}
	want := versionLine() + "\n"
	if buf.String() != want {
		t.Fatalf("--version output = %q, want %q (same as `codag version`)", buf.String(), want)
	}
}

func TestResolveVersion(t *testing.T) {
	cases := []struct {
		name      string
		injected  string
		buildInfo string
		want      string
	}{
		{"ldflags release build wins", "0.1.13", "v0.1.13", "0.1.13"},
		{"ldflags wins over build info", "0.2.0", "v0.1.13", "0.2.0"},
		{"go install stamps module version", "dev", "v0.1.13", "0.1.13"},
		{"local go build stays dev", "dev", "(devel)", "dev"},
		{"no build info stays dev", "dev", "", "dev"},
		{"empty injected falls back to build info", "", "v1.0.0", "1.0.0"},
		{"empty everything is dev", "", "", "dev"},
	}
	for _, c := range cases {
		if got := resolveVersion(c.injected, c.buildInfo); got != c.want {
			t.Errorf("%s: resolveVersion(%q, %q) = %q, want %q", c.name, c.injected, c.buildInfo, got, c.want)
		}
	}
}

func TestDevBuildSkipsAutoUpdateNag(t *testing.T) {
	orig := Version
	defer func() { Version = orig }()

	Version = "dev"
	if shouldAutoCheckUpdate(rootCmd) {
		t.Fatal("dev build must never auto-check for updates")
	}
}
