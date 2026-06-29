package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	osexec "os/exec"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/analytics"
	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	childexec "github.com/codag-megalith/codag-cli/internal/exec"
	"github.com/codag-megalith/codag-cli/internal/source"
	"github.com/spf13/cobra"
)

const (
	wrapMaxLines = 20_000
	wrapTimeout  = 90 * time.Second
)

// startSpinner writes "compacting... Ns elapsed" to stderr every second while
// the API call is in flight. Returns a stop func that clears the line and waits
// for the goroutine to exit. No-op (returns a no-op stop) when stderr isn't a
// tty or when quiet is set — pipes get a clean output stream.
func startSpinner(label string, quiet bool) func() {
	if quiet {
		return func() {}
	}
	stat, err := os.Stderr.Stat()
	if err != nil || (stat.Mode()&os.ModeCharDevice) == 0 {
		return func() {}
	}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		start := time.Now()
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				fmt.Fprintf(os.Stderr, "\r%s... %ds elapsed", label, int(time.Since(start).Seconds()))
			}
		}
	}()
	return func() {
		close(stop)
		<-done
		fmt.Fprint(os.Stderr, "\r\033[K")
	}
}

var wrapCmd = &cobra.Command{
	Use:   "wrap [-- ] [command] [args...]",
	Short: "Compress logs from a command, a file, or stdin into a compact incident summary",
	Long: `Three input shapes, one command:

  1. Wrap a child command:
       $ codag wrap -- vercel logs --since 1h
       $ codag wrap -- aws logs tail /aws/lambda/my-fn --since 30m
       $ codag wrap -- kubectl logs my-pod -n prod --tail=1000

  2. Read a local file (no shell pipeline needed):
       $ codag wrap -- cat /var/log/app.log

  3. Read stdin (when codag is part of a pipeline):
       $ vercel logs --since 1h | codag wrap
       $ cat /var/log/app.log  | codag wrap --service api

Default output is a terse compact incident summary for agents and terminals.
Use --mode capsule for the structured JSON capsule, or --mode parse for the
raw templater output.`,
	RunE: runWrap,
}

const wrapUsageExamples = "Try one of:\n" +
	"  codag wrap -- cat ./app.log\n" +
	"  codag wrap -- vercel logs --since=1h\n" +
	"  codag wrap -- docker logs --tail=1000 <container>\n" +
	"  kubectl logs my-pod -n prod --tail=1000 | codag wrap --service api\n" +
	"\n" +
	"No logs handy? Try a tiny demo:\n" +
	"  yes 'ERROR api db pool timeout active=20 waiting=30 path=/api/orders' | head -20 | codag wrap --service api"

func wrapNoInputError() error {
	return fmt.Errorf("codag wrap needs log input. Pass a command after `--` or pipe logs on stdin.\n\n%s", wrapUsageExamples)
}

func wrapEmptyInputError(source string) error {
	return fmt.Errorf("%s produced no log lines. Run the log command by itself first, then wrap it once it prints logs.\n\n%s", source, wrapUsageExamples)
}

func wrapAuthRequiredError(mode string) error {
	return fmt.Errorf("--mode %s needs a signed-in Codag account.\n\nRun:\n  codag auth login\n\nThen retry:\n  codag wrap --mode %s -- <your log command>\n\nIf you only need the compact summary, omit --mode %s; default compact mode works without login:\n  codag wrap -- <your log command>", mode, mode, mode)
}

func wrapProRequiredError(mode string, upgradePath string) error {
	if upgradePath == "" {
		upgradePath = "/dashboard/billing"
	}
	if !strings.HasPrefix(upgradePath, "http://") && !strings.HasPrefix(upgradePath, "https://") {
		upgradePath = strings.TrimRight(config.ResolveConsole(), "/") + "/" + strings.TrimLeft(upgradePath, "/")
	}
	return fmt.Errorf("--mode %s needs Codag Pro for this workspace.\n\nOpen Billing:\n  %s\n\nThen retry:\n  codag wrap --mode %s -- <your log command>\n\nIf you only need the compact summary, omit --mode %s; default compact mode uses Free or Pro based on the workspace plan:\n  codag wrap -- <your log command>", mode, upgradePath, mode, mode)
}

func init() {
	wrapCmd.Flags().String("service", "", "Service tag for these lines")
	wrapCmd.Flags().String("source", "", "Where the logs came from (auto-detected from the wrapped command; e.g. railway, vercel, kubectl). Override to label explicitly.")
	wrapCmd.Flags().String("level", "info", "Default level for lines lacking a level")
	wrapCmd.Flags().String("incident-type", "", "Incident type label (free-form)")
	wrapCmd.Flags().String("mode", "compact", "Output mode: compact | capsule | parse")
}

func runWrap(cmd *cobra.Command, args []string) error {
	mode, _ := cmd.Flags().GetString("mode")
	if mode != "compact" && mode != "capsule" && mode != "parse" {
		return fmt.Errorf("invalid --mode %q (use compact|capsule|parse)", mode)
	}

	var lines []string
	var err error // child-command exit error; nil for the stdin path
	if len(args) > 0 {
		var fatalErr error
		lines, err, fatalErr = readChildOutput(args)
		if fatalErr != nil {
			return fatalErr // child produced no output AND failed to start
		}
		// `err` may be non-nil if the child exited non-zero but still
		// produced lines — keep going and compress what we got. The exit
		// code propagation happens at the end.
	} else {
		stat, _ := os.Stdin.Stat()
		if (stat.Mode() & os.ModeCharDevice) != 0 {
			return wrapNoInputError()
		}
		lines, err = readLines(os.Stdin)
		if err != nil {
			return fmt.Errorf("read stdin: %w", err)
		}
		if len(lines) == 0 {
			return wrapEmptyInputError("stdin")
		}
		err = nil
	}

	level, _ := cmd.Flags().GetString("level")
	service, _ := cmd.Flags().GetString("service")
	sourceFlag, _ := cmd.Flags().GetString("source")
	incType, _ := cmd.Flags().GetString("incident-type")
	// Attribute where these logs came from so usage analytics can answer "where
	// do my logs originate". `args` is the wrapped command (empty on the stdin
	// path → "stdin").
	src := source.Detect(args, sourceFlag)
	asJSON, _ := cmd.Flags().GetBool("json")
	quiet, _ := cmd.Flags().GetBool("quiet")

	if err != nil && level == "info" {
		level = "error"
	}

	client := resolveAPIClient(cmd)
	inToks := totalTokens(lines)

	wrapStart := time.Now()
	hadChild := len(args) > 0
	var outToks int
	var apiErr error

	switch mode {
	case "parse":
		stopSpinner := startSpinner("parsing", quiet)
		resp, perr := client.Parse(lines)
		stopSpinner()
		if perr != nil {
			apiErr = perr
			break
		}
		for _, t := range resp.Templates {
			outToks += estTokens(t.RawTemplate)
		}
		if !quiet {
			writeSummary(os.Stderr, "wrap/parse", inToks, outToks, resp.Stats)
		}
		if asJSON {
			analytics.Capture("cli_wrap_completed", wrapEventProps(mode, hadChild, inToks, outToks, time.Since(wrapStart), len(lines), nil))
			return jsonOut(resp)
		}
		var b strings.Builder
		for _, t := range resp.Templates {
			fmt.Fprintln(&b, t.RawTemplate)
		}
		fmt.Print(b.String())

	case "capsule":
		records := linesToRecords(lines, level, service)
		req := api.CapsuleRequest{Lines: records}
		req.Metadata = source.Metadata(incType, src)
		stopSpinner := startSpinner("compacting", quiet)
		resp, cerr := client.Capsule(req)
		stopSpinner()
		if cerr != nil {
			apiErr = cerr
			break
		}
		raw, _ := json.Marshal(resp.Capsule)
		outToks = estTokens(string(raw))
		if !quiet {
			writeSummary(os.Stderr, "wrap/capsule", inToks, outToks, resp.Stats)
		}
		analytics.Capture("cli_wrap_completed", wrapEventProps(mode, hadChild, inToks, outToks, time.Since(wrapStart), len(lines), nil))
		return jsonOut(resp.Capsule)

	default: // compact
		records := linesToRecords(lines, level, service)
		req := api.CapsuleRequest{Lines: records}
		req.Metadata = source.Metadata(incType, src)
		stopSpinner := startSpinner("compacting", quiet)
		resp, cerr := client.Compact(req)
		stopSpinner()
		if cerr != nil {
			apiErr = cerr
			break
		}
		outToks = estTokens(resp.Text)
		if !quiet {
			writeSummary(os.Stderr, "wrap/compact", inToks, outToks, resp.Stats)
		}
		if asJSON {
			analytics.Capture("cli_wrap_completed", wrapEventProps(mode, hadChild, inToks, outToks, time.Since(wrapStart), len(lines), nil))
			return jsonOut(resp)
		}
		fmt.Println(resp.Text)
	}

	if apiErr != nil {
		analytics.Capture("cli_wrap_failed", wrapEventProps(mode, hadChild, inToks, 0, time.Since(wrapStart), len(lines), apiErr))
		var billingErr *api.BillingError
		if errors.As(apiErr, &billingErr) && billingErr.Detail == "pro_required" {
			return wrapProRequiredError(mode, billingErr.UpgradePath)
		}
		if errors.Is(apiErr, api.ErrUnauthenticated) {
			switch mode {
			case "capsule":
				return wrapAuthRequiredError("capsule")
			case "parse":
				return wrapAuthRequiredError("parse")
			}
		}
		return apiErr
	}
	analytics.Capture("cli_wrap_completed", wrapEventProps(mode, hadChild, inToks, outToks, time.Since(wrapStart), len(lines), nil))

	// If the child failed, surface its exit code so callers/agents see it.
	// (No-op for the stdin path — `err` is nil there.)
	if err != nil {
		if exitErr, ok := err.(*osexec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		return err
	}
	return nil
}

func readChildOutput(args []string) (lines []string, runErr error, fatalErr error) {
	lines, runErr = childexec.Collect(context.Background(), args[0], args[1:], wrapMaxLines, wrapTimeout)
	if len(lines) == 0 {
		if runErr != nil {
			return nil, nil, fmt.Errorf("child command failed and produced no log lines: %s\nunderlying error: %w\n\n%s", strings.Join(args, " "), runErr, wrapUsageExamples)
		}
		return nil, nil, wrapEmptyInputError("child command `" + strings.Join(args, " ") + "`")
	}
	if errors.Is(runErr, context.DeadlineExceeded) {
		runErr = nil
	}
	return lines, runErr, nil
}

func jsonOut(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func wrapEventProps(mode string, hadChild bool, inToks, outToks int, dur time.Duration, lineCount int, err error) map[string]any {
	props := map[string]any{
		"mode":         mode,
		"input_kind":   "stdin",
		"line_count":   lineCount,
		"input_lines":  lineCount,
		"input_tokens": inToks,
		"duration_ms":  dur.Milliseconds(),
	}
	if hadChild {
		props["input_kind"] = "child"
	}
	if outToks > 0 {
		props["output_tokens"] = outToks
		if inToks > 0 {
			props["compression_ratio"] = float64(inToks) / float64(outToks)
		}
	}
	if err != nil {
		addTelemetryError(props, err)
	}
	return props
}
