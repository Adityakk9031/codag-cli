package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
)

func TestValidateLogCommand_AllowsKnownLogShapes(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
	}{
		{"cat", []string{"app.log"}},
		{"tail", []string{"-n", "1000", "app.log"}},
		{"aws", []string{"logs", "tail", "/aws/lambda/fn"}},
		{"aws", []string{"logs", "filter-log-events", "--log-group-name", "/ecs/api"}},
		{"aws", []string{"logs", "get-log-events", "--log-group-name", "g", "--log-stream-name", "s"}},
		{"aws", []string{"logs", "start-live-tail", "--log-group-identifiers", "arn:aws:logs:x"}},
		{"aws", []string{"logs", "describe-log-streams", "--log-group-name", "g"}},
		{"gcloud", []string{"logging", "read", "severity>=ERROR"}},
		{"gcloud", []string{"logging", "tail", "resource.type=k8s_container"}},
		{"logcli", []string{"instant-query", `{job="api"}`}},
		{"logcli", []string{"labels"}},
		{"axiom", []string{"stream", "prod-logs"}},
		{"kubectl", []string{"logs", "pod/api"}},
		{"docker", []string{"logs", "api"}},
		{"docker", []string{"compose", "logs", "api"}},
		{"docker-compose", []string{"logs", "api"}},
		{"gh", []string{"run", "view", "123", "--log-failed"}},
		{"fly", []string{"logs", "-a", "my-app"}},
		{"oc", []string{"logs", "pod/api"}},
		{"podman", []string{"logs", "api"}},
		{"datadog-ci", []string{"logs"}},
		{"axiom", []string{"query", "['prod-logs'] | where level == 'error'"}},
		{"sentry-cli", []string{"events", "list"}},
		{"sentry-cli", []string{"issues", "list"}},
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
		{"aws", []string{"logs", "create-log-group", "--log-group-name", "g"}},
		{"aws", []string{"logs", "delete-log-group", "--log-group-name", "g"}},
		{"aws", []string{"logs", "put-retention-policy", "--log-group-name", "g"}},
		{"gcloud", []string{"logging", "write", "my-log", "payload"}},
		{"docker", []string{"rm", "api"}},
		{"kubectl", []string{"delete", "pod/api"}},
		{"gh", []string{"repo", "delete", "owner/repo"}},
		{"journalctl", []string{"--vacuum-time=1s"}},
		{"fly", []string{"deploy"}},
		{"oc", []string{"delete", "pod/api"}},
		{"podman", []string{"run", "-d", "nginx"}},
		{"docker-compose", []string{"up", "-d"}},
		{"datadog-ci", []string{"synthetics", "run-tests"}},
		{"axiom", []string{"auth", "login"}},
		{"axiom", []string{"dataset", "delete", "prod-logs"}},
		{"sentry-cli", []string{"releases", "new", "1.0"}},
		{"sentry-cli", []string{"events"}},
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

func TestDetectLevelHonorsExplicitRASSeverity(t *testing.T) {
	info := "- 1117838570 2005.06.03 R02-M1-N0-C:J12-U11 2005-06-03-15.42.50.363779 R02-M1-N0-C:J12-U11 RAS KERNEL INFO instruction cache parity error corrected"
	if got := detectLevel(info, "info"); got != "info" {
		t.Fatalf("BGL RAS INFO classified as %q, want info", got)
	}

	fatal := "- 1117840660 2005.06.03 R26-M0-NC-I:J18-U11 2005-06-03-16.17.40.190183 R26-M0-NC-I:J18-U11 RAS APP FATAL ciod: Error loading program"
	if got := detectLevel(fatal, "info"); got != "fatal" {
		t.Fatalf("BGL RAS FATAL classified as %q, want fatal", got)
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

func TestWrapAPIErrorProRequiredUsesDedicatedMarker(t *testing.T) {
	t.Setenv("CODAG_CONSOLE", "https://console.example.test")
	err := wrapAPIError(&api.BillingError{
		Detail:      "pro_required",
		UpgradePath: "/dashboard/billing",
		Body:        `{"detail":"pro_required"}`,
	})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{
		"CODAG_PRO_REQUIRED",
		"Codag Pro is required",
		"https://console.example.test/dashboard/billing",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message %q missing %q", msg, want)
		}
	}
}

func TestWrapAPIErrorOverloadedGivesRetryHint(t *testing.T) {
	err := wrapAPIError(&api.RateLimitError{
		Detail:     "mvp_sync_overloaded",
		RetryAfter: "5",
		Body:       `{"detail":"mvp_sync_overloaded"}`,
	})
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{
		"CODAG_OVERLOADED",
		"Retry after 5 seconds",
		"Retry the original request shortly",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("message %q missing %q", msg, want)
		}
	}
}

func TestMCPErrorCodeClassifies(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{api.ErrUnauthenticated, "unauthenticated"},
		{api.ErrQuotaExceeded, "quota_exceeded"},
		{api.ErrOverloaded, "overloaded"},
		{api.ErrBillingRequired, "billing_required"},
		{&api.HTTPError{Status: 500}, "http_error"},
		{&api.BillingError{UpgradePath: "/dashboard/billing"}, "billing_required"},
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "canceled"},
		{errors.New("boom"), "unknown"},
	}
	for _, c := range cases {
		props := map[string]any{}
		if got := mcpErrorCode(c.err, props); got != c.want {
			t.Fatalf("mcpErrorCode(%v) = %q, want %q", c.err, got, c.want)
		}
	}
	// Structured detail is stamped onto props for the HTTP case.
	props := map[string]any{}
	mcpErrorCode(&api.HTTPError{Status: 503}, props)
	if props["http_status"] != 503 {
		t.Fatalf("http_status not stamped: %v", props["http_status"])
	}
}

func TestCaptureToolCallNoPanicWhenTelemetryDisabled(t *testing.T) {
	// analytics client is uninitialized in tests, so Capture is a no-op; this
	// just guards against a nil-deref / panic regression in the chokepoint.
	captureToolCall("compact", time.Now(), nil)
	captureToolCall("tail_vercel", time.Now(), api.ErrUnauthenticated)
}

func TestCompactRawTextPassesTinyInputThroughWithoutAPI(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		t.Fatalf("tiny compact should not call API; got %s", r.URL.Path)
	}))
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)

	raw := "error 42\nINFO recovered\n"
	got, err := compactRawText(context.Background(), raw, "info", "api", "", "pasted", false)
	if err != nil {
		t.Fatalf("compactRawText: %v", err)
	}
	if got != strings.TrimRight(raw, "\n") {
		t.Fatalf("tiny passthrough = %q, want raw", got)
	}
	if calls != 0 {
		t.Fatalf("api calls = %d, want 0", calls)
	}
}

func TestCompactRawTextUsesPlanAwareCompactWithAnonymousFallback(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var freeCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/anonymous/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "cda_mcp-test",
				"token_type": "Bearer",
			})
		case "/v1/compact":
			t.Fatalf("unauthenticated MCP compact should fall back before HTTP /v1/compact")
		case "/v1/free/compact":
			atomic.AddInt32(&freeCalls, 1)
			if got := r.Header.Get("Authorization"); got != "Bearer cda_mcp-test" {
				t.Fatalf("Authorization = %q, want anonymous bearer", got)
			}
			var body struct {
				Metadata map[string]any `json:"metadata"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Metadata["source"] != "railway" {
				t.Fatalf("request metadata.source = %v, want railway", body.Metadata["source"])
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"text":  "[x1] deterministic summary",
				"stats": map[string]any{"elapsed_ms": 1},
			})
		default:
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)

	raw := strings.Repeat("error 42 database connection timeout active=20 waiting=30 service=api tenant=acme route=/api/orders request_id=abcdef\n", 12)
	got, err := compactRawText(context.Background(), raw, "info", "api", "", "railway", false)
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

// A failing fetch command must be visible in the tool result — otherwise
// the agent reads a compact summary from a command that itself errored
// and treats the fetch as healthy.
func TestRunChildAndCompactAppendsExitStatusNote(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	got, err := runChildAndCompact(context.Background(), "sh",
		[]string{"-c", "echo boom; exit 7"}, "info", "", "", false)
	if err != nil {
		t.Fatalf("runChildAndCompact: %v", err)
	}
	if !strings.HasPrefix(got, "boom") {
		t.Fatalf("result = %q, want the passthrough output first", got)
	}
	if !strings.Contains(got, "[codag] note: wrapped command exited with status 7") {
		t.Fatalf("result = %q, want an exit-status note", got)
	}
}

func TestCompactToolsSendEngineWhenDeterministic(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{
		AccessToken: "AT-test",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	var lastEngine atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Engine string `json:"engine"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		lastEngine.Store(body.Engine)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"text":  "summary",
			"stats": map[string]any{"elapsed_ms": 1},
		})
	}))
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)

	// Enough lines to beat the tiny-input passthrough.
	raw := strings.Repeat("error 42 database connection timeout active=20 waiting=30 service=api tenant=acme route=/api/orders request_id=abcdef\n", 12)

	if _, err := compactRawText(context.Background(), raw, "info", "api", "", "railway", true); err != nil {
		t.Fatalf("compactRawText deterministic: %v", err)
	}
	if got, _ := lastEngine.Load().(string); got != "deterministic" {
		t.Fatalf("compactRawText engine = %q, want deterministic", got)
	}

	script := `i=0; while [ $i -lt 12 ]; do echo "error 42 database connection timeout active=20 waiting=30 service=api tenant=acme route=/api/orders request_id=abcdef$i"; i=$((i+1)); done`
	if _, err := runChildAndCompact(context.Background(), "sh", []string{"-c", script}, "info", "", "", true); err != nil {
		t.Fatalf("runChildAndCompact deterministic: %v", err)
	}
	if got, _ := lastEngine.Load().(string); got != "deterministic" {
		t.Fatalf("runChildAndCompact engine = %q, want deterministic", got)
	}

	if _, err := compactRawText(context.Background(), raw, "info", "api", "", "railway", false); err != nil {
		t.Fatalf("compactRawText default: %v", err)
	}
	if got, _ := lastEngine.Load().(string); got != "" {
		t.Fatalf("default engine = %q, want empty", got)
	}
}

func TestBoolArgToleratesAgentShapes(t *testing.T) {
	cases := []struct {
		val  any
		want bool
	}{
		{true, true}, {false, false}, {"true", true}, {"1", true},
		{"false", false}, {"yes", false}, {nil, false}, {42, false},
	}
	for _, c := range cases {
		if got := boolArg(map[string]any{"k": c.val}, "k"); got != c.want {
			t.Errorf("boolArg(%v) = %v, want %v", c.val, got, c.want)
		}
	}
	if boolArg(map[string]any{}, "missing") {
		t.Error("boolArg on missing key = true, want false")
	}
}

func TestWithNotes(t *testing.T) {
	if got := withNotes("summary", nil); got != "summary" {
		t.Fatalf("no notes = %q", got)
	}
	got := withNotes("summary\n", []string{"first", "second"})
	want := "summary\n[codag] note: first\n[codag] note: second"
	if got != want {
		t.Fatalf("withNotes = %q, want %q", got, want)
	}
}
