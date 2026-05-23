package sources

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

// All Detect()s return false on a fresh config — this is the
// auto-warm-during-setup hot path. Catches accidental "always
// available" regressions that would bind ports / shell out unexpectedly.
func TestDetect_AllUnavailableOnEmptyConfig(t *testing.T) {
	t.Setenv("CODAG_ONBOARD_FILES", "")
	t.Setenv("CODAG_ONBOARD_OTLP_DURATION", "")
	t.Setenv("CODAG_HONEYCOMB_DATASET", "")
	t.Setenv("CODAG_AXIOM_DATASET", "")
	t.Setenv("CODAG_BETTERSTACK_SOURCE", "")
	cfg := &config.Config{}

	for _, s := range []onboard.Source{
		datadogSource{}, sentrySource{}, newrelicSource{},
		axiomSource{}, splunkSource{}, elasticSource{},
		betterStackSource{}, otlpSource{}, filesSource{},
	} {
		ok, hint := s.Detect(cfg)
		if ok {
			t.Errorf("%s: Detect returned available on empty config; should be opt-in", s.Name())
		}
		if hint == "" {
			t.Errorf("%s: Detect returned no hint", s.Name())
		}
	}
}

func TestDatadog_Detect_RequiresBothKeys(t *testing.T) {
	cases := []struct {
		api, app string
		want     bool
	}{
		{"", "", false},
		{"k", "", false},
		{"", "k", false},
		{"k", "k", true},
	}
	for _, c := range cases {
		cfg := &config.Config{Providers: map[string]config.ProviderAuth{
			"datadog": {APIKey: c.api, AppKey: c.app},
		}}
		ok, _ := (datadogSource{}).Detect(cfg)
		if ok != c.want {
			t.Errorf("datadog Detect api=%q app=%q: got %v want %v", c.api, c.app, ok, c.want)
		}
	}
}

func TestDatadogResponseShape(t *testing.T) {
	raw := `{
		"data": [
			{"attributes": {"message": "hello", "service": "api"}}
		],
		"meta": {"page": {"after": "abc"}}
	}`
	var resp ddSearchResp
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(resp.Data) != 1 || resp.Data[0].Attributes.Message != "hello" {
		t.Fatalf("decoded shape wrong: %+v", resp)
	}
	if resp.Meta.Page.After != "abc" {
		t.Fatalf("cursor not decoded: %+v", resp.Meta.Page)
	}
}

func TestOTLP_ExtractLines_ParsesValidPayload(t *testing.T) {
	body := []byte(`{
		"resourceLogs": [{
			"scopeLogs": [{
				"logRecords": [
					{"body": {"stringValue": "first"}},
					{"body": {"stringValue": "second"}},
					{"body": {"stringValue": ""}},
					{"body": {"stringValue": "  third  "}}
				]
			}]
		}]
	}`)
	out := make(chan string, 10)
	var emitted int64
	n := otlpExtractLines(body, out, context.Background(), 0, &emitted)
	close(out)
	if n != 3 {
		t.Fatalf("expected 3 emitted, got %d", n)
	}
	got := []string{}
	for s := range out {
		got = append(got, s)
	}
	want := []string{"first", "second", "third"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("line %d: got %q want %q", i, got[i], want[i])
		}
	}
}

func TestOTLP_ExtractLines_RespectsMaxLines(t *testing.T) {
	body := []byte(`{
		"resourceLogs": [{
			"scopeLogs": [{
				"logRecords": [
					{"body": {"stringValue": "a"}},
					{"body": {"stringValue": "b"}},
					{"body": {"stringValue": "c"}},
					{"body": {"stringValue": "d"}}
				]
			}]
		}]
	}`)
	out := make(chan string, 10)
	var emitted int64 = 0
	n := otlpExtractLines(body, out, context.Background(), 2, &emitted)
	if n > 2 {
		t.Fatalf("expected ≤2 emitted (cap=2), got %d", n)
	}
}

func TestOTLP_ExtractLines_GarbageInput(t *testing.T) {
	out := make(chan string, 1)
	var emitted int64
	n := otlpExtractLines([]byte("not json"), out, context.Background(), 0, &emitted)
	if n != 0 {
		t.Fatalf("expected 0 from garbage input, got %d", n)
	}
}

func TestSentry_PickLine(t *testing.T) {
	cases := []struct {
		e    sentryEvent
		want string
	}{
		{sentryEvent{Message: "msg"}, "msg"},
		{sentryEvent{Title: "title"}, "title"},
		{sentryEvent{Culprit: "culprit"}, "culprit"},
		{sentryEvent{}, ""},
	}
	for _, c := range cases {
		if got := pickSentryLine(c.e); got != c.want {
			t.Errorf("pickSentryLine(%+v) = %q, want %q", c.e, got, c.want)
		}
	}
}

func TestFiles_FetchEmitsLines(t *testing.T) {
	tmp := t.TempDir() + "/log.txt"
	if err := writeFile(tmp, "line one\n\nline two\nline three\n"); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv("CODAG_ONBOARD_FILES", tmp)
	ok, _ := (filesSource{}).Detect(&config.Config{})
	if !ok {
		t.Fatal("files source should be available with env set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, err := (filesSource{}).Fetch(ctx, &config.Config{}, onboard.FetchOpts{MaxLines: 1000})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	var got []string
	for line := range ch {
		got = append(got, line)
	}
	want := []string{"line one", "line two", "line three"}
	if len(got) != 3 {
		t.Fatalf("got %d lines, want 3: %v", len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("line %d: %q vs %q", i, got[i], want[i])
		}
	}
}

func TestFiles_RespectsMaxLines(t *testing.T) {
	tmp := t.TempDir() + "/log.txt"
	contents := ""
	for i := 0; i < 100; i++ {
		contents += "x\n"
	}
	if err := writeFile(tmp, contents); err != nil {
		t.Fatalf("write: %v", err)
	}
	t.Setenv("CODAG_ONBOARD_FILES", tmp)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, _ := (filesSource{}).Fetch(ctx, &config.Config{}, onboard.FetchOpts{MaxLines: 7})
	count := 0
	for range ch {
		count++
	}
	if count != 7 {
		t.Fatalf("expected 7 lines (capped), got %d", count)
	}
}

func TestFiles_DetectRejectsMissingPath(t *testing.T) {
	t.Setenv("CODAG_ONBOARD_FILES", t.TempDir()+"/missing.log")
	ok, hint := (filesSource{}).Detect(&config.Config{})
	if ok {
		t.Fatal("files source should not be available for a missing path")
	}
	if !strings.Contains(hint, "cannot read") {
		t.Fatalf("hint should explain the bad path, got %q", hint)
	}
}

func TestOTLP_DetectRejectsBadDuration(t *testing.T) {
	t.Setenv("CODAG_ONBOARD_OTLP_DURATION", "soon")
	ok, hint := (otlpSource{}).Detect(&config.Config{})
	if ok {
		t.Fatal("otlp source should reject invalid duration")
	}
	if !strings.Contains(hint, "invalid") {
		t.Fatalf("hint should explain invalid duration, got %q", hint)
	}
}

func TestOTLPListenAddrDefaultsToLocalhost(t *testing.T) {
	t.Setenv("CODAG_ONBOARD_OTLP_ADDR", "")
	t.Setenv("CODAG_ONBOARD_OTLP_PORT", "")
	if got := otlpListenAddr(); got != "127.0.0.1:4318" {
		t.Fatalf("otlpListenAddr = %q, want 127.0.0.1:4318", got)
	}
}

func TestBetterStackDetectRejectsUnsafeSourceName(t *testing.T) {
	t.Setenv("CODAG_BETTERSTACK_SOURCE", "logs;DROP TABLE logs")
	cfg := &config.Config{Providers: map[string]config.ProviderAuth{
		"betterstack": {APIKey: "token"},
	}}
	ok, hint := (betterStackSource{}).Detect(cfg)
	if ok {
		t.Fatal("betterstack source should reject unsafe table names")
	}
	if !strings.Contains(hint, "letters") {
		t.Fatalf("hint should explain safe characters, got %q", hint)
	}
}

func TestNewRelicDetectRequiresNumericAccountID(t *testing.T) {
	cfg := &config.Config{Providers: map[string]config.ProviderAuth{
		"newrelic": {APIKey: "key", Org: "123) { bad"},
	}}
	ok, hint := (newrelicSource{}).Detect(cfg)
	if ok {
		t.Fatal("newrelic source should reject non-numeric account IDs")
	}
	if !strings.Contains(hint, "numeric") {
		t.Fatalf("hint should explain numeric account ID, got %q", hint)
	}
}

func TestEscapeSingleQuoted(t *testing.T) {
	got := escapeSingleQuoted(`logs'\prod`)
	if got != `logs\'\\prod` {
		t.Fatalf("escapeSingleQuoted = %q", got)
	}
}

func TestGHRepoArgs_PrefersCodagEnv(t *testing.T) {
	t.Setenv("GH_REPO", "fallback/repo")
	t.Setenv("CODAG_GH_REPO", "owner/repo")
	got := strings.Join(ghRepoArgs(), " ")
	if got != "--repo owner/repo" {
		t.Fatalf("gh repo args = %q", got)
	}
}

func TestVercelLogArgs_UsesCurrentCLISyntax(t *testing.T) {
	t.Setenv("CODAG_VERCEL_PROJECT", "console")
	args := vercelLogArgs(onboard.FetchOpts{Since: 2 * time.Hour, MaxLines: 123})
	got := strings.Join(args, " ")
	for _, want := range []string{
		"logs",
		"--json",
		"--environment=production",
		"--no-branch",
		"--since=2h",
		"--limit=123",
		"--project=console",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("vercel args missing %q: %v", want, args)
		}
	}
	if strings.Contains(got, "--output=raw") {
		t.Fatalf("stale Vercel --output=raw flag present: %v", args)
	}
}

func TestExtractVercelLogLine(t *testing.T) {
	line, ok := extractVercelLogLine(`{"message":"hello from function","level":"info"}`)
	if !ok || line != "hello from function" {
		t.Fatalf("message extraction failed: %q %v", line, ok)
	}
	line, ok = extractVercelLogLine(`{"log":{"message":"nested message"}}`)
	if !ok || line != "nested message" {
		t.Fatalf("nested message extraction failed: %q %v", line, ok)
	}
	if _, ok := extractVercelLogLine(`Error: unknown or unexpected option: --output`); ok {
		t.Fatal("non-JSON Vercel diagnostic should not be uploaded as a log line")
	}
}

func writeFile(p, contents string) error {
	return os.WriteFile(p, []byte(contents), 0o600)
}
