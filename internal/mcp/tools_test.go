package mcp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/codag-megalith/codag-cli/internal/api"
)

func TestValidateLogCommand_AllowsKnownLogShapes(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
	}{
		{"cat", []string{"app.log"}},
		{"tail", []string{"-n", "1000", "app.log"}},
		{"aws", []string{"logs", "tail", "/aws/lambda/fn"}},
		{"gcloud", []string{"logging", "read", "severity>=ERROR"}},
		{"kubectl", []string{"logs", "pod/api"}},
		{"docker", []string{"logs", "api"}},
		{"docker", []string{"compose", "logs", "api"}},
		{"gh", []string{"run", "view", "123", "--log-failed"}},
	}
	for _, c := range cases {
		if err := validateLogCommand(c.bin, c.args); err != nil {
			t.Fatalf("%s %v rejected: %v", c.bin, c.args, err)
		}
	}
}

func TestValidateLogCommand_RejectsMutatingShapes(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
	}{
		{"sh", []string{"-c", "cat app.log"}},
		{"aws", []string{"s3", "rm", "s3://bucket/key"}},
		{"docker", []string{"rm", "api"}},
		{"kubectl", []string{"delete", "pod/api"}},
		{"gh", []string{"repo", "delete", "owner/repo"}},
		{"journalctl", []string{"--vacuum-time=1s"}},
	}
	for _, c := range cases {
		if err := validateLogCommand(c.bin, c.args); err == nil {
			t.Fatalf("%s %v accepted; want rejection", c.bin, c.args)
		}
	}
}

func TestValidateLogCommand_RejectsSensitiveLocalFiles(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
	}{
		{"cat", []string{".env"}},
		{"tail", []string{"-n", "1000", "/Users/alice/.ssh/id_ed25519"}},
		{"head", []string{"/Users/alice/.aws/credentials"}},
		{"zcat", []string{"/tmp/prod-cert.pem"}},
		{"cat", []string{"/Users/alice/.kube/config"}},
		{"tail", []string{"--files0-from=/Users/alice/.ssh/id_rsa"}},
	}
	for _, c := range cases {
		if err := validateLogCommand(c.bin, c.args); err == nil {
			t.Fatalf("%s %v accepted; want rejection", c.bin, c.args)
		}
	}
}

func TestReadNonEmptyLinesCapsInput(t *testing.T) {
	lines, err := readNonEmptyLines(strings.NewReader("a\n\nb\nc\n"), 2)
	if err != nil {
		t.Fatalf("readNonEmptyLines: %v", err)
	}
	if got := strings.Join(lines, ","); got != "a,b" {
		t.Fatalf("lines = %q, want a,b", got)
	}
}

func TestWrapAPIErrorBillingRequiredGivesAgentNextSteps(t *testing.T) {
	t.Setenv("CODAG_CONSOLE", "https://console.example.test")
	err := wrapAPIError(&api.BillingError{
		Detail:      "quota_exceeded",
		UpgradePath: "/dashboard/billing",
		Body:        `{"detail":"quota_exceeded"}`,
	})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{
		"CODAG_CREDITS_EXHAUSTED",
		"https://console.example.test/dashboard/billing",
		"`codag disable`",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message %q missing %q", msg, want)
		}
	}
}

func TestCompactRawTextUsesDeterministicFreeCompact(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var freeCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/anonymous/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "cda_mcp-test",
				"token_type": "Bearer",
			})
		case "/v1/free/compact":
			atomic.AddInt32(&freeCalls, 1)
			if got := r.Header.Get("Authorization"); got != "Bearer cda_mcp-test" {
				t.Fatalf("Authorization = %q, want anonymous bearer", got)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"text":  "[x1] deterministic summary",
				"stats": map[string]any{"elapsed_ms": 1},
			})
		case "/v1/compact":
			t.Fatalf("MCP compact path should not call authenticated /v1/compact")
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)

	got, err := compactRawText("error 42\n", "info", "api", "")
	if err != nil {
		t.Fatalf("compactRawText: %v", err)
	}
	if got != "[x1] deterministic summary" {
		t.Fatalf("summary = %q", got)
	}
	if freeCalls != 1 {
		t.Fatalf("freeCalls = %d, want 1", freeCalls)
	}
}
