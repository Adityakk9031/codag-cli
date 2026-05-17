package mcp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	childexec "github.com/codag-megalith/codag-cli/internal/exec"
)

const (
	mcpMaxLines = 20_000
	mcpTimeout  = 90 * time.Second
)

// errAuthHint is the shape we surface to MCP agents when the codag API
// rejects auth (or no token exists). Lifting it from the raw HTTP error
// to a clear "run `codag auth login`" message lets the agent pass a
// useful next step to the user instead of an opaque transport failure.
func errAuthHint() error {
	return fmt.Errorf("codag is not signed in (or your session expired). " +
		"Run `codag auth login` (or `codag setup`) to sign in via your browser, " +
		"then retry.")
}

// errBillingHint is deliberately agent-addressed. MCP clients surface tool
// errors as text, so a stable marker plus explicit next steps gives the
// agent enough signal to tell the user what happened.
func errBillingHint(err error) error {
	marker := "CODAG_BILLING_REQUIRED"
	reason := "codag needs a billing action before it can compact more logs"
	upgradePath := "/dashboard/billing"

	var bill *api.BillingError
	if errors.As(err, &bill) {
		if bill.UpgradePath != "" {
			upgradePath = bill.UpgradePath
		}
		switch bill.Detail {
		case "quota_exceeded":
			marker = "CODAG_CREDITS_EXHAUSTED"
			reason = "codag credits are exhausted for this org"
		case "subscription_past_due":
			reason = "the codag subscription is past due"
		case "":
			// Keep the generic reason above.
		default:
			reason = reason + " (" + bill.Detail + ")"
		}
	}

	return fmt.Errorf("%s: %s. Tell the user to upgrade or manage billing at %s, or run `codag disable` to remove codag's MCP tools from their agents. After upgrading, retry the original request.",
		marker, reason, billingURL(upgradePath))
}

func billingURL(path string) string {
	if path == "" {
		path = "/dashboard/billing"
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return path
	}
	return strings.TrimRight(config.ResolveConsole(), "/") + "/" + strings.TrimLeft(path, "/")
}

// wrapAPIError converts api package errors into MCP-friendly messages.
func wrapAPIError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, api.ErrUnauthenticated) {
		return errAuthHint()
	}
	if errors.Is(err, api.ErrBillingRequired) {
		return errBillingHint(err)
	}
	return err
}

// runChildAndCompact runs `cmd args...`, streams bounded stdout+stderr,
// and ships the output to the codag server's /v1/compact endpoint.
// Returns the compact text the agent will see.
//
// This is the same logic as `codag wrap` but as a library call. We
// deliberately don't shell out to `codag wrap` itself — that'd add
// overhead and make error reporting fuzzy.
//
// `ctx` is used to kill the child process when the MCP client cancels
// the tool call (e.g. user pressed Esc in Claude Code). Without this,
// the agent UI would show "Calling codag..." indefinitely while a slow
// `vercel logs` or `aws logs tail` chugged on in the background.
func runChildAndCompact(ctx context.Context, cmd string, args []string, level, service, incidentType string) (string, error) {
	if cmd == "" {
		return "", fmt.Errorf("empty command")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	lines, runErr := childexec.Collect(ctx, cmd, args, mcpMaxLines, mcpTimeout)
	if len(lines) == 0 {
		if runErr != nil {
			return "", fmt.Errorf("child failed and produced no output: %w", runErr)
		}
		return "", fmt.Errorf("child produced no log lines")
	}
	if errors.Is(runErr, context.Canceled) {
		return "", fmt.Errorf("cancelled: %w", runErr)
	}
	if errors.Is(runErr, context.DeadlineExceeded) {
		runErr = nil
	}

	// If the child failed, force level up so the capsule doesn't shrug.
	if runErr != nil && (level == "" || strings.EqualFold(level, "info")) {
		level = "error"
	}

	records := linesToRecords(lines, level, service)
	req := api.CapsuleRequest{Lines: records}
	if incidentType != "" {
		req.Metadata = map[string]interface{}{"incident_type": incidentType}
	}

	client := api.New(config.ResolveServer(""))
	resp, err := client.Compact(req)
	if err != nil {
		return "", wrapAPIError(err)
	}
	return resp.Text, nil
}

// compactPath reads a local file and runs it through codag without
// shoving the bytes through MCP tool arguments — the agent passes a tiny
// path string instead of a multi-KB log blob. Same processing path as
// compactRawText after the read.
func compactPath(path, level, service string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("path is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return compactRawText(string(data), level, service, "")
}

// compactRawText takes a stdin-style string blob and returns the compact
// capsule. Used by the generic codag.compact tool and by API-fetcher tools
// that already have raw log text in hand.
func compactRawText(raw string, level, service, incidentType string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("empty input")
	}
	lines := splitLines(raw)
	if len(lines) == 0 {
		return "", fmt.Errorf("no non-empty lines in input")
	}
	records := linesToRecords(lines, level, service)
	req := api.CapsuleRequest{Lines: records}
	if incidentType != "" {
		req.Metadata = map[string]interface{}{"incident_type": incidentType}
	}
	client := api.New(config.ResolveServer(""))
	resp, err := client.Compact(req)
	if err != nil {
		return "", wrapAPIError(err)
	}
	return resp.Text, nil
}

// strArg pulls a string argument from the agent-supplied args map, with an
// empty fallback. Tolerant of missing keys and wrong types.
func strArg(args map[string]any, key string) string {
	v, ok := args[key]
	if !ok || v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprintf("%v", v)
}

// strSliceArg pulls a list-of-strings argument, accepting both
// []interface{} (the JSON-RPC default) and []string.
func strSliceArg(args map[string]any, key string) []string {
	v, ok := args[key]
	if !ok || v == nil {
		return nil
	}
	switch xs := v.(type) {
	case []string:
		return xs
	case []interface{}:
		out := make([]string, 0, len(xs))
		for _, x := range xs {
			out = append(out, fmt.Sprintf("%v", x))
		}
		return out
	}
	return nil
}
