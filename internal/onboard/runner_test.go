package onboard_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

func authedClient(t *testing.T, serverURL string) *api.Client {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := config.Save(&config.Config{AccessToken: "AT-test"}); err != nil {
		t.Fatalf("save test auth config: %v", err)
	}
	return api.New(serverURL)
}

// stubSource emits a fixed list of lines, then closes. Used to drive
// the runner without any real adapter / external service.
type stubSource struct {
	name      string
	available bool
	lines     []string
}

func (s stubSource) Name() string { return s.name }
func (s stubSource) Detect(_ *config.Config) (bool, string) {
	if !s.available {
		return false, "stub: not available"
	}
	return true, ""
}
func (s stubSource) Fetch(ctx context.Context, _ *config.Config, _ onboard.FetchOpts) (<-chan string, error) {
	out := make(chan string, len(s.lines))
	go func() {
		defer close(out)
		for _, l := range s.lines {
			select {
			case out <- l:
			case <-ctx.Done():
				return
			}
		}
	}()
	return out, nil
}

// TestRunner_BatchesAndReports runs the runner end-to-end against an
// httptest stub of /v1/onboard/warm and checks the per-source stats
// match the fake server's bookkeeping.
func TestRunner_BatchesAndReports(t *testing.T) {
	var seenBatches int
	var seenLines int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/onboard/warm":
			var req api.WarmRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			seenBatches++
			seenLines += len(req.Lines)
			_ = json.NewEncoder(w).Encode(api.WarmResponse{
				Source:         req.Source,
				TemplatesAdded: len(req.Lines) / 5,
				TemplatesTotal: seenLines,
				LinesProcessed: len(req.Lines),
				LLMCalls:       len(req.Lines) / 10,
				CacheHits:      len(req.Lines) - len(req.Lines)/10,
			})
		case "/v1/parse":
			// Replay path — return an empty/zero stats response so the
			// runner's post-warm replay completes silently.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"templates": []any{}, "parsed": []any{},
				"stats": map[string]int{"cache_hits": 0, "llm_calls": 0, "unmatched": 0, "elapsed_ms": 0},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := authedClient(t, srv.URL)
	runner := onboard.NewRunner(client)
	runner.BatchSize = 100 // force multiple batches
	runner.Workers = 1     // deterministic ordering for assertions

	var lines []string
	for i := 0; i < 250; i++ {
		lines = append(lines, "log line N")
	}
	src := stubSource{name: "stubsrc", available: true, lines: lines}

	stats, err := runner.Run(context.Background(), &config.Config{},
		[]onboard.Source{src}, onboard.FetchOpts{MaxLines: 1000})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if seenBatches != 3 {
		// 250 / 100 = 2 full batches + 1 remainder
		t.Errorf("expected 3 batches, got %d", seenBatches)
	}
	if seenLines != 250 {
		t.Errorf("expected 250 lines POSTed, got %d", seenLines)
	}
	report := stats.Report()
	if !strings.Contains(report, "stubsrc") {
		t.Fatalf("report missing source:\n%s", report)
	}
}

// TestRunner_PIIScrubAppliesBeforeUpload asserts ScrubPII actually masks
// emitted lines BEFORE they hit the wire on /v1/onboard/warm. The
// post-warm replay also POSTs to /v1/parse with the same (scrubbed)
// sample, so we filter the captured lines by path.
func TestRunner_PIIScrubAppliesBeforeUpload(t *testing.T) {
	var captured []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/onboard/warm" {
			var req api.WarmRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			captured = append(captured, req.Lines...)
			_ = json.NewEncoder(w).Encode(api.WarmResponse{Source: req.Source, LinesProcessed: len(req.Lines)})
			return
		}
		// /v1/parse for the post-warm replay — empty response is fine.
		_ = json.NewEncoder(w).Encode(map[string]any{
			"templates": []any{}, "parsed": []any{}, "stats": map[string]int{"cache_hits": 0, "llm_calls": 0, "unmatched": 0, "elapsed_ms": 0},
		})
	}))
	defer srv.Close()
	client := authedClient(t, srv.URL)
	runner := onboard.NewRunner(client)
	runner.Workers = 1
	src := stubSource{name: "stub", available: true, lines: []string{
		"user alice@example.com hit /api",
	}}
	_, err := runner.Run(context.Background(), &config.Config{},
		[]onboard.Source{src},
		onboard.FetchOpts{MaxLines: 100, ScrubPII: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(captured) != 1 || strings.Contains(captured[0], "alice@example.com") {
		t.Fatalf("PII not scrubbed before upload: %v", captured)
	}
}

// TestRunner_PartialFailureSurfacesInStats asserts that one source
// failing doesn't abort the run; the failed source's err is recorded.
func TestRunner_PartialFailureSurfacesInStats(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.WarmResponse{LinesProcessed: 1})
	}))
	defer srv.Close()
	client := authedClient(t, srv.URL)
	runner := onboard.NewRunner(client)
	runner.Workers = 2
	bad := failingSource{name: "broken"}
	good := stubSource{name: "ok", available: true, lines: []string{"hi"}}
	stats, err := runner.Run(context.Background(), &config.Config{},
		[]onboard.Source{bad, good}, onboard.FetchOpts{MaxLines: 10})
	if err == nil {
		t.Fatal("expected error from failing source")
	}
	r := stats.Report()
	if !strings.Contains(r, "FAILED") {
		t.Fatalf("failed source not in report:\n%s", r)
	}
	if !strings.Contains(r, "ok") {
		t.Fatalf("good source missing from report:\n%s", r)
	}
}

func TestRunner_ZeroLineSourceIsFailure(t *testing.T) {
	var warmCalled bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		warmCalled = true
		t.Fatalf("unexpected warm request to %s", r.URL.Path)
	}))
	defer srv.Close()
	client := authedClient(t, srv.URL)
	runner := onboard.NewRunner(client)
	runner.Workers = 1
	src := stubSource{name: "empty", available: true, lines: nil}

	stats, err := runner.Run(context.Background(), &config.Config{},
		[]onboard.Source{src}, onboard.FetchOpts{MaxLines: 10})
	if err == nil {
		t.Fatal("expected zero-line source error")
	}
	if warmCalled {
		t.Fatal("zero-line source should not call warm endpoint")
	}
	r := stats.Report()
	for _, want := range []string{"empty", "FAILED", "no log lines emitted", "widen --since"} {
		if !strings.Contains(r, want) {
			t.Fatalf("zero-line report missing %q in:\n%s", want, r)
		}
	}
}

// TestRunner_QuotaErrorReportedCleanly asserts the runner translates an
// api.ErrQuotaExceeded from a 429 into a friendly stats row, not a
// generic "server returned 429" string.
func TestRunner_QuotaErrorReportedCleanly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"detail":"warm quota exceeded: org has 0.0 MB of 50.0 MB/day remaining"}`))
	}))
	defer srv.Close()
	client := authedClient(t, srv.URL)
	runner := onboard.NewRunner(client)
	runner.Workers = 1
	src := stubSource{name: "src", available: true, lines: []string{"a", "b"}}
	stats, err := runner.Run(context.Background(), &config.Config{},
		[]onboard.Source{src}, onboard.FetchOpts{MaxLines: 10})
	if err == nil {
		t.Fatal("expected quota error")
	}
	r := stats.Report()
	if !strings.Contains(r, "daily warm quota") {
		t.Fatalf("quota error not in report:\n%s", r)
	}
}

type failingSource struct{ name string }

func (f failingSource) Name() string { return f.name }
func (f failingSource) Detect(_ *config.Config) (bool, string) {
	return true, ""
}
func (f failingSource) Fetch(_ context.Context, _ *config.Config, _ onboard.FetchOpts) (<-chan string, error) {
	return nil, errStub
}

var errStub = errStubT{}

type errStubT struct{}

func (errStubT) Error() string { return "stub fetch failure" }

// TestPlanFor_BuildsForBothAvailableAndUnavailable
func TestPlanFor_BuildsForBothAvailableAndUnavailable(t *testing.T) {
	plans := onboard.PlanFor(
		[]onboard.Source{
			stubSource{name: "yes", available: true},
			stubSource{name: "no", available: false},
		},
		&config.Config{},
		onboard.FetchOpts{MaxLines: 1000},
	)
	if len(plans) != 2 {
		t.Fatalf("want 2 plans, got %d", len(plans))
	}
	for _, p := range plans {
		switch p.Source {
		case "yes":
			if !p.Available {
				t.Errorf("yes should be available")
			}
		case "no":
			if p.Available {
				t.Errorf("no should be unavailable")
			}
			if p.Hint == "" {
				t.Errorf("no should have a hint")
			}
		}
	}
	formatted := onboard.FormatPlan(plans)
	if !strings.Contains(formatted, "yes") || !strings.Contains(formatted, "no") {
		t.Fatalf("FormatPlan missing entries:\n%s", formatted)
	}
}

// satisfy unused-import lint when test file has only one time use
var _ = time.Now
