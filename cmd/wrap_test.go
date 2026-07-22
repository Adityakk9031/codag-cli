package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
)

func TestWrapNoInputErrorTeachesHappyPath(t *testing.T) {
	msg := wrapNoInputError().Error()
	for _, want := range []string{
		"codag wrap needs log input",
		"codag wrap -- cat ./app.log",
		"codag wrap -- vercel logs --since=1h",
		"kubectl logs my-pod -n prod --tail=1000 | codag wrap --service api",
		"No logs handy? Try a tiny demo",
		"yes 'ERROR api db pool timeout active=20 waiting=30 path=/api/orders' | head -20 | codag wrap --service api",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("no-input error missing %q in:\n%s", want, msg)
		}
	}
}

func TestWrapAuthRequiredErrorOffersCompactFallback(t *testing.T) {
	msg := wrapAuthRequiredError("capsule").Error()
	for _, want := range []string{
		"--mode capsule needs a signed-in Codag account",
		"codag auth login",
		"codag wrap --mode capsule -- <your log command>",
		"default compact mode works without login",
		"codag wrap -- <your log command>",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("auth error missing %q in:\n%s", want, msg)
		}
	}
}

func TestWrapProRequiredErrorLinksBilling(t *testing.T) {
	t.Setenv("CODAG_CONSOLE", "https://console.example.test")
	msg := wrapProRequiredError("parse", "/dashboard/billing").Error()
	for _, want := range []string{
		"--mode parse needs Codag Pro",
		"https://console.example.test/dashboard/billing",
		"codag wrap --mode parse -- <your log command>",
		"default compact mode uses Free or Pro",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("pro error missing %q in:\n%s", want, msg)
		}
	}
}

func TestWrapHelpDescribesCompactOnly(t *testing.T) {
	if strings.Contains(wrapCmd.Short, "incident capsule") {
		t.Fatalf("wrap short help still says incident capsule: %q", wrapCmd.Short)
	}
	combined := wrapCmd.Short + "\n" + wrapCmd.Long
	if !strings.Contains(combined, "compact incident summary") {
		t.Fatalf("wrap help missing compact description in:\n%s", combined)
	}
	// capsule/parse are admin-only now: public help must not advertise them.
	for _, unwanted := range []string{"--mode capsule", "--mode parse"} {
		if strings.Contains(combined, unwanted) {
			t.Fatalf("wrap help still advertises deprecated mode %q in:\n%s", unwanted, combined)
		}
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

func TestWrapEventPropsIncludesCanonicalLineCount(t *testing.T) {
	props := wrapEventProps("compact", true, 100, 25, 50*time.Millisecond, 7, nil)
	if props["line_count"] != 7 {
		t.Fatalf("line_count = %v, want 7", props["line_count"])
	}
	if props["input_lines"] != 7 {
		t.Fatalf("input_lines = %v, want 7", props["input_lines"])
	}
	if props["input_kind"] != "child" {
		t.Fatalf("input_kind = %v, want child", props["input_kind"])
	}
}

func TestWriteSummaryDoesNotRoundFiniteCompressionToOneHundred(t *testing.T) {
	var b bytes.Buffer
	writeSummary(&b, "wrap/compact", 360140, 1835, api.Stats{ElapsedMS: 1700})
	got := b.String()
	for _, want := range []string{
		"360140→1835 est. tok",
		"99.5% reduction",
		"in 1.7s",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "100% reduction") {
		t.Fatalf("summary rounded finite compression to 100%%: %q", got)
	}
}

func TestReadChildOutputCancelKeepsCollectedLines(t *testing.T) {
	// A cancelled context (Ctrl-C / SIGTERM) should kill the child and
	// return what was collected so far as a success, like a timeout does.
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(300 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	lines, truncNote, runErr, fatalErr := readChildOutput(ctx, []string{"sh", "-c", "echo line1; sleep 30"})
	elapsed := time.Since(start)

	if fatalErr != nil {
		t.Fatalf("fatalErr = %v, want nil", fatalErr)
	}
	if runErr != nil {
		t.Fatalf("runErr = %v, want nil (cancel treated like timeout)", runErr)
	}
	if len(lines) != 1 || lines[0] != "line1" {
		t.Fatalf("lines = %v, want [line1]", lines)
	}
	if !strings.Contains(truncNote, "interrupted") {
		t.Fatalf("truncNote = %q, want an interrupted note", truncNote)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("readChildOutput took %v; child not killed on cancel", elapsed)
	}
}

func TestTruncationNote(t *testing.T) {
	if got := truncationNote(nil, 100); got != "" {
		t.Fatalf("clean run note = %q, want empty", got)
	}
	if got := truncationNote(context.DeadlineExceeded, 4321); !strings.Contains(got, "4321 lines") || !strings.Contains(got, "1m30s") {
		t.Fatalf("timeout note = %q, want collected count + limit", got)
	}
	if got := truncationNote(context.Canceled, 7); !strings.Contains(got, "interrupted") {
		t.Fatalf("cancel note = %q, want interrupted", got)
	}
}

func TestChildExitCodeMapping(t *testing.T) {
	if _, ok := ChildExitCode(nil); ok {
		t.Fatal("nil error should not carry an exit code")
	}
	if _, ok := ChildExitCode(errors.New("boom")); ok {
		t.Fatal("plain error should not carry an exit code")
	}
	code, ok := ChildExitCode(fmt.Errorf("wrapped: %w", exitCodeError{code: 3}))
	if !ok || code != 3 {
		t.Fatalf("ChildExitCode = (%d, %v), want (3, true)", code, ok)
	}
}

// TestWrapPropagatesChildExitCode re-execs the test binary; the helper runs
// the real `codag wrap` command against a failing child and exits with the
// code carried by exitCodeError — the same mapping main() performs.
func TestWrapPropagatesChildExitCode(t *testing.T) {
	cmd := osexec.Command(os.Args[0], "-test.run=TestWrapExitHelper")
	cmd.Env = append(os.Environ(),
		"CODAG_WRAP_TEST_EXIT=1",
		"CODAG_TELEMETRY=0",
		"CODAG_UPDATE_CHECK=0",
		"XDG_CONFIG_HOME="+t.TempDir(),
	)
	out, err := cmd.CombinedOutput()

	var exitErr *osexec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected ExitError, got %T (output: %s)", err, out)
	}
	if got := exitErr.ExitCode(); got != 3 {
		t.Fatalf("exit code = %d, want 3 (output: %s)", got, out)
	}
	if !strings.Contains(string(out), "boom") {
		t.Fatalf("child output not surfaced: %s", out)
	}
}

func TestWrapExitHelper(t *testing.T) {
	if os.Getenv("CODAG_WRAP_TEST_EXIT") != "1" {
		return
	}
	// No `--` separator: SetInterspersed(false) must route the child's
	// own flags (-c) to the child instead of erroring in cobra. One tiny
	// line → passthrough short-circuit, so no server is contacted.
	rootCmd.SetArgs([]string{"wrap", "--quiet", "sh", "-c", "echo boom; exit 3"})
	err := Execute()
	if code, ok := ChildExitCode(err); ok {
		os.Exit(code)
	}
	fmt.Fprintln(os.Stderr, "helper: expected exitCodeError, got:", err)
	os.Exit(99)
}

func TestWrapDeterministicFlagSendsEngine(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("CODAG_UPDATE_CHECK", "0")
	t.Setenv("CODAG_TELEMETRY", "0")
	if err := config.Save(&config.Config{
		AccessToken: "AT-test",
		ExpiresAt:   time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("save config: %v", err)
	}

	var gotEngine atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/compact" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		engine, _ := req["engine"].(string)
		gotEngine.Store(engine)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"text":  "compacted",
			"stats": map[string]int{"cache_hits": 0, "llm_calls": 0, "unmatched": 0, "elapsed_ms": 1},
		})
	}))
	defer srv.Close()
	t.Setenv("CODAG_SERVER", srv.URL)

	// Stdin must beat the tiny-input passthrough (>10 lines and >225 est
	// tokens) or the request never reaches the server.
	f, err := os.CreateTemp(t.TempDir(), "logs")
	if err != nil {
		t.Fatalf("temp file: %v", err)
	}
	for i := 0; i < 20; i++ {
		fmt.Fprintf(f, "2026-07-22T10:00:%02dZ error api upstream timeout to payments-svc after 5000ms attempt=%d trace_id=abcdef%d\n", i, i, i)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatalf("seek: %v", err)
	}
	oldStdin := os.Stdin
	os.Stdin = f
	defer func() { os.Stdin = oldStdin }()

	rootCmd.SetArgs([]string{"wrap", "--quiet", "--deterministic"})
	if err := Execute(); err != nil {
		t.Fatalf("wrap --deterministic: %v", err)
	}
	if got, _ := gotEngine.Load().(string); got != "deterministic" {
		t.Fatalf("request engine = %q, want %q", got, "deterministic")
	}
}

func TestFormatReductionPct(t *testing.T) {
	cases := []struct {
		reduction float64
		out       int
		want      string
	}{
		{0, 100, "0%"},               // no reduction
		{50, 100, "50%"},             // clean integer, no trailing ".0"
		{99.5, 10, "99.5%"},          // one decimal
		{99.49047592, 1835, "99.5%"}, // rounded to one decimal for the human line
		{99.999999, 5, "99.9%"},      // would round to 100 -> clamped, output remains
		{100, 0, "100%"},             // genuinely lossless (no output) -> 100 is honest
	}
	for _, c := range cases {
		if got := formatReductionPct(c.reduction, c.out); got != c.want {
			t.Errorf("formatReductionPct(%v, %d) = %q, want %q", c.reduction, c.out, got, c.want)
		}
	}
}
