package cmd

import "testing"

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
