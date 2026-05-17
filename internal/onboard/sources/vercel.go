package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/exec"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

type vercelSource struct{}

func (vercelSource) Name() string { return "vercel" }

func (vercelSource) Detect(_ *config.Config) (bool, string) {
	if !hasBinary("vercel") {
		return false, "install the vercel CLI: https://vercel.com/docs/cli"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := commandRun(ctx, "vercel", "whoami"); err != nil {
		return false, "run `vercel login`"
	}
	if !hasVercelProjectHint() {
		return false, "run `vercel link` in your Vercel app directory, or set CODAG_VERCEL_PROJECT=<project-name-or-id>"
	}
	return true, ""
}

func (vercelSource) Fetch(ctx context.Context, _ *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	args := vercelLogArgs(opts)
	s, err := exec.StreamStdout(ctx, "vercel", args, opts.MaxLines)
	if err != nil {
		return nil, err
	}
	out := make(chan string, 256)
	go func() {
		defer close(out)
		for line := range s.Lines {
			msg, ok := extractVercelLogLine(line)
			if !ok {
				continue
			}
			select {
			case out <- msg:
			case <-ctx.Done():
				return
			}
		}
		if err := s.Wait(); err != nil {
			logFetchErr("vercel", err)
		}
	}()
	return out, nil
}

func init() { onboard.Register(vercelSource{}) }

func vercelLogArgs(opts onboard.FetchOpts) []string {
	args := []string{
		"logs",
		"--json",
		"--environment=production",
		"--no-branch",
		fmt.Sprintf("--since=%s", formatSince(opts.Since)),
	}
	if opts.MaxLines > 0 {
		args = append(args, fmt.Sprintf("--limit=%d", opts.MaxLines))
	}
	if project := strings.TrimSpace(getenv("CODAG_VERCEL_PROJECT")); project != "" {
		args = append(args, fmt.Sprintf("--project=%s", project))
	}
	return args
}

func hasVercelProjectHint() bool {
	if strings.TrimSpace(getenv("CODAG_VERCEL_PROJECT")) != "" {
		return true
	}
	_, err := os.Stat(".vercel/project.json")
	return err == nil
}

func extractVercelLogLine(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		// With --json enabled, non-JSON lines are Vercel CLI diagnostics,
		// not customer logs. Keep them out of the warm endpoint.
		return "", false
	}
	if msg := firstString(obj, "message", "text", "msg"); msg != "" {
		return msg, true
	}
	if nested, ok := obj["log"].(map[string]any); ok {
		if msg := firstString(nested, "message", "text", "msg"); msg != "" {
			return msg, true
		}
	}
	if nested, ok := obj["data"].(map[string]any); ok {
		if msg := firstString(nested, "message", "text", "msg"); msg != "" {
			return msg, true
		}
	}
	return raw, true
}

func firstString(obj map[string]any, keys ...string) string {
	for _, key := range keys {
		switch v := obj[key].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(v)
		}
	}
	return ""
}
