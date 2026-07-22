package mcp

import (
	"context"
	"errors"
	"fmt"
	osexec "os/exec"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	childexec "github.com/codag-megalith/codag-cli/internal/exec"
	"github.com/codag-megalith/codag-cli/internal/passthrough"
	"github.com/codag-megalith/codag-cli/internal/source"
)

const mcpTimeout = 90 * time.Second

// errAuthHint is the shape we surface to MCP agents when the codag API
// rejects auth (or no token exists). Lifting it from the raw HTTP error
// to a clear "run `codag auth login`" message lets the agent pass a
// useful next step to the user instead of an opaque transport failure.
func errAuthHint() error {
	return fmt.Errorf("codag is not signed in (or your session expired). " +
		"Run `codag auth login` to sign in via your browser, " +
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
		case "pro_required":
			marker = "CODAG_PRO_REQUIRED"
			reason = "Codag Pro is required for this inference feature"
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

func errOverloadedHint(err error) error {
	retry := ""
	var rate *api.RateLimitError
	if errors.As(err, &rate) && rate.RetryAfter != "" {
		retry = " Retry after " + rate.RetryAfter + " seconds."
	}
	return fmt.Errorf("CODAG_OVERLOADED: codag is temporarily busy.%s Retry the original request shortly.", retry)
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
	if errors.Is(err, api.ErrOverloaded) {
		return errOverloadedHint(err)
	}
	return err
}

func runChildAndCompact(ctx context.Context, cmd string, args []string, level, service, incidentType string, deterministic bool) (string, error) {
	if cmd == "" {
		return "", fmt.Errorf("empty command")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	lines, _, runErr := childexec.Collect(ctx, cmd, args, 0, mcpTimeout)
	if len(lines) == 0 {
		if runErr != nil {
			return "", fmt.Errorf("child failed and produced no output: %w", runErr)
		}
		return "", fmt.Errorf("child produced no log lines")
	}
	if errors.Is(runErr, context.Canceled) {
		return "", fmt.Errorf("cancelled: %w", runErr)
	}

	// Notes the agent needs to reason correctly: a timed-out window
	// otherwise reads as the complete log, and a failing fetch command
	// otherwise reads as a healthy one.
	var notes []string
	if errors.Is(runErr, context.DeadlineExceeded) {
		notes = append(notes, fmt.Sprintf("log command was still streaming at the %s limit; the summary covers the %d lines collected", mcpTimeout, len(lines)))
	}
	if errors.Is(runErr, context.DeadlineExceeded) {
		runErr = nil
	}
	if exitErr := (*osexec.ExitError)(nil); errors.As(runErr, &exitErr) {
		notes = append(notes, fmt.Sprintf("wrapped command exited with status %d", exitErr.ExitCode()))
	}

	// If the child failed, force level up so the capsule doesn't shrug.
	if runErr != nil && (level == "" || strings.EqualFold(level, "info")) {
		level = "error"
	}
	if passthrough.ShouldPassThrough(len(lines), passthrough.TotalEstTokens(lines)) {
		return withNotes(passthrough.RawText(lines), notes), nil
	}

	records := linesToRecords(lines, level, service)
	req := api.CapsuleRequest{Lines: records}
	if deterministic {
		req.Engine = "deterministic"
	}
	// The agent knows where these logs came from — it just ran the command.
	// Detect deterministically from the wrapped command (cmd + args).
	src := source.Detect(append([]string{cmd}, args...), "")
	req.Metadata = source.Metadata(incidentType, src)

	resp, err := planAwareCompact(ctx, req)
	if err != nil {
		return "", wrapAPIError(err)
	}
	return withNotes(resp.Text, notes), nil
}

// withNotes appends agent-addressed caveat lines to a tool result.
func withNotes(text string, notes []string) string {
	if len(notes) == 0 {
		return text
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(text, "\n"))
	for _, n := range notes {
		b.WriteString("\n[codag] note: ")
		b.WriteString(n)
	}
	return b.String()
}

func compactRawText(ctx context.Context, raw string, level, service, incidentType, src string, deterministic bool) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("empty input")
	}
	lines, err := readNonEmptyLines(strings.NewReader(raw), 0)
	if err != nil {
		return "", fmt.Errorf("read input: %w", err)
	}
	if len(lines) == 0 {
		return "", fmt.Errorf("no non-empty lines in input")
	}
	if passthrough.ShouldPassThrough(len(lines), passthrough.TotalEstTokens(lines)) {
		return passthrough.RawText(lines), nil
	}
	records := linesToRecords(lines, level, service)
	req := api.CapsuleRequest{Lines: records}
	if deterministic {
		req.Engine = "deterministic"
	}
	// No command to detect from — the agent supplies the source. Fall back to
	// "pasted" (honest: the logs were pasted into the agent) so it's never null.
	if strings.TrimSpace(src) == "" {
		src = "pasted"
	}
	req.Metadata = source.Metadata(incidentType, src)
	resp, err := planAwareCompact(ctx, req)
	if err != nil {
		return "", wrapAPIError(err)
	}
	return resp.Text, nil
}

func planAwareCompact(ctx context.Context, req api.CapsuleRequest) (*api.CompactResponse, error) {
	client := api.New(config.ResolveServer(""))
	return client.Compact(ctx, req)
}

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

// boolArg tolerates the string forms agents sometimes emit for booleans.
func boolArg(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "1"
	}
	return false
}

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
