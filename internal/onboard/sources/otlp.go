package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

const otlpMaxRequestBody = 8 << 20

// otlpSource is a time-bounded OTLP/HTTP+JSON receiver. It listens on
// :4318/v1/logs (the OTLP HTTP default) for the configured duration,
// accepts JSON-shaped OTLP log payloads, extracts each log record's
// body.stringValue, and streams those into the runner.
//
// gRPC OTLP (port 4317) is intentionally NOT supported in v1 — wiring
// gRPC + protobuf would balloon the CLI binary; HTTP/JSON covers the
// 90% case (most otel-collector setups can be reconfigured to push to
// an HTTP endpoint).
//
// Activation: filesSource pattern — the user opts in by setting
// CODAG_ONBOARD_OTLP_DURATION (e.g. "5m") OR by passing --otlp on the
// CLI (which sets the same env). Detect() returns false otherwise so
// the auto-warm step in `codag setup` doesn't accidentally bind a port.
type otlpSource struct{}

func (otlpSource) Name() string { return "otlp" }

func (otlpSource) Detect(_ *config.Config) (bool, string) {
	v := strings.TrimSpace(getenv("CODAG_ONBOARD_OTLP_DURATION"))
	if v == "" {
		return false, "OTLP receiver is opt-in: set CODAG_ONBOARD_OTLP_DURATION or pass `codag onboard --otlp --duration 10m`"
	}
	dur, err := time.ParseDuration(v)
	if err != nil || dur <= 0 {
		return false, "invalid CODAG_ONBOARD_OTLP_DURATION (use a duration like 10m)"
	}
	return true, ""
}

func (otlpSource) Fetch(ctx context.Context, _ *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	dur, err := time.ParseDuration(strings.TrimSpace(getenv("CODAG_ONBOARD_OTLP_DURATION")))
	if err != nil || dur <= 0 {
		return nil, fmt.Errorf("invalid CODAG_ONBOARD_OTLP_DURATION (need a Go duration like 10m)")
	}
	addr := otlpListenAddr()

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen %s: %w", addr, err)
	}

	out := make(chan string, 1024)
	// emitted is consulted by the handler so we can stop accepting new
	// records once we've hit MaxLines (otherwise a chatty collector
	// could blow past the daily quota during the receive window).
	var emitted int64
	// handlersWG bounds shutdown — close(out) must wait until every
	// in-flight handler has stopped writing, otherwise a slow handler
	// can race a concurrent close and panic with send-on-closed-channel.
	var handlersWG sync.WaitGroup

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/logs", func(w http.ResponseWriter, r *http.Request) {
		handlersWG.Add(1)
		defer handlersWG.Done()
		if opts.MaxLines > 0 && atomic.LoadInt64(&emitted) >= int64(opts.MaxLines) {
			http.Error(w, "max lines reached", http.StatusTooManyRequests)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, otlpMaxRequestBody))
		if err != nil {
			http.Error(w, "request body too large or unreadable", http.StatusRequestEntityTooLarge)
			return
		}
		_ = r.Body.Close()
		n := otlpExtractLines(body, out, ctx, opts.MaxLines, &emitted)
		atomic.AddInt64(&emitted, int64(n))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"partialSuccess": map[string]any{"rejectedLogRecords": 0}})
	})
	srv := &http.Server{Handler: mux, ReadTimeout: 10 * time.Second}

	deadline := time.Now().Add(dur)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	timeoutCtx, cancel := context.WithDeadline(ctx, deadline)

	fmt.Fprintf(os.Stderr, "OTLP receiver up at http://%s/v1/logs for %s.\n", addr, dur)
	fmt.Fprintf(os.Stderr, "Point your otel-collector OTLP/HTTP exporter at it; ingest closes automatically.\n")

	go func() {
		_ = srv.Serve(ln)
	}()
	go func() {
		<-timeoutCtx.Done()
		cancel()
		shutdownCtx, scancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer scancel()
		_ = srv.Shutdown(shutdownCtx)
		// Wait until every still-in-flight handler has returned BEFORE
		// closing the channel — otherwise a handler racing past Shutdown
		// would write to a closed `out` and panic.
		handlersWG.Wait()
		close(out)
	}()
	return out, nil
}

func otlpListenAddr() string {
	if addr := strings.TrimSpace(getenv("CODAG_ONBOARD_OTLP_ADDR")); addr != "" {
		return addr
	}
	port := strings.TrimSpace(getenv("CODAG_ONBOARD_OTLP_PORT"))
	if port == "" {
		port = "4318"
	}
	return net.JoinHostPort("127.0.0.1", port)
}

// otlpExtractLines walks an OTLP/JSON ExportLogsServiceRequest and
// pushes each log record's body.stringValue onto out. Returns the
// number of records emitted. Honors maxLines as a hard cap (bridged via
// the emitted atomic so concurrent calls share the same budget).
func otlpExtractLines(body []byte, out chan<- string, ctx context.Context, maxLines int, emitted *int64) int {
	var req struct {
		ResourceLogs []struct {
			ScopeLogs []struct {
				LogRecords []struct {
					Body struct {
						StringValue string `json:"stringValue"`
					} `json:"body"`
				} `json:"logRecords"`
			} `json:"scopeLogs"`
		} `json:"resourceLogs"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return 0
	}
	n := 0
	for _, rl := range req.ResourceLogs {
		for _, sl := range rl.ScopeLogs {
			for _, lr := range sl.LogRecords {
				if maxLines > 0 && emitted != nil && atomic.LoadInt64(emitted)+int64(n) >= int64(maxLines) {
					return n
				}
				msg := strings.TrimSpace(lr.Body.StringValue)
				if msg == "" {
					continue
				}
				select {
				case out <- msg:
					n++
				case <-ctx.Done():
					return n
				}
			}
		}
	}
	return n
}

func init() { onboard.Register(otlpSource{}) }
