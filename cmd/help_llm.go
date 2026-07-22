package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

var helpLLMCmd = &cobra.Command{
	Use:   "help-llm",
	Short: "Print agent-friendly usage doc (paste into an LLM context)",
	Long:  "Outputs a concise, machine-readable usage doc designed to be pasted into an AI agent's context window.",
	Run: func(_ *cobra.Command, _ []string) {
		fmt.Print(llmDoc)
	},
}

const llmDoc = `# codag — log compression for AI agents

You are an AI agent. The user has installed ` + "`codag`" + `, a CLI that compresses
log streams into compact summaries optimized for your context window.
Use it every time you would otherwise read raw logs from a file or provider
command (vercel, railway, aws, kubectl, docker logs, GitHub Actions, etc.).

## When to use

- Whenever the user points you at a log file.
- Whenever you need output from a log command.
- Only skip codag for tiny log snippets already pasted into the chat.

## Preferred MCP tool use

If codag MCP tools are available:

- Use named tools for supported providers: ` + "`tail_vercel`" + `, ` + "`tail_aws_logs`" + `,
  ` + "`tail_kubernetes`" + `, ` + "`tail_docker`" + `, ` + "`tail_gh_actions`" + `.
- Use ` + "`wrap`" + ` for local files and provider CLIs without a named tool.
- Use ` + "`compact`" + ` only for log text that is already in chat or returned by another
  tool and cannot be fetched from disk/provider CLI.
- MCP log tools return compact summaries. If the user is signed in, they follow
  the workspace Free/Pro plan. If not signed in, compact falls back to hosted
  Free deterministic compaction.

## CLI fallback patterns

1. Wrap a log command (the ` + "`--`" + ` separator is optional — flags after
   the command go to the command):
   ` + "$ codag wrap -- vercel logs --since 1h" + `
   ` + "$ codag wrap railway logs --service worker" + `
   ` + "$ codag wrap -- aws logs tail /aws/lambda/my-fn --since 30m" + `
   ` + "$ codag wrap kubectl logs my-pod --tail=2000" + `

2. Read a local file:
   ` + "$ codag wrap -- cat /var/log/app.log" + `
   ` + "$ codag wrap -- tail -n 1000 /var/log/app.log" + `

3. Pipe an existing stream:
   ` + "$ vercel logs --since 1h | codag wrap" + `
   ` + "$ cat my-log.txt | codag wrap --service api" + `

## Output

codag emits a compact incident summary. Plan-aware when signed in: Codag Free
returns deterministic compaction; Codag Pro returns the inference compact path
with deterministic fallback. Anonymous compact uses hosted Free. Pass
` + "`--deterministic`" + ` to force the drain path even on Pro (reproducible
output, no LLM calls).

## How to read compact output

- Treat compact output as compressed evidence, not a final diagnosis.
- Use ` + "`refs=`" + ` and ` + "`ctx`" + ` line numbers to inspect raw evidence when needed.
- Ranked pattern rows are suspects unless chronological ` + "`ctx`" + `/sequence evidence shows
  an originating cause.
- ` + "`ctx`" + ` rows are nearby chronological lines around selected patterns; they preserve
  local context but do not claim every row is causal.

## Useful flags

- ` + "`--service <name>`" + `        Tag the lines (e.g. ` + "`--service api`" + `).
- ` + "`--source <name>`" + `         Where the logs came from. Auto-detected from the
  wrapped command (railway, vercel, kubectl, …) or ` + "`stdin`" + ` for a bare pipe;
  pass ` + "`--source`" + ` to override.
- ` + "`--incident-type <label>`" + ` Free-form label for the incident.
- ` + "`--deterministic`" + `          Force deterministic drain compaction (skip Pro inference).
- ` + "`--quiet`" + `                  Suppress the stderr summary line.
- ` + "`--json`" + `                   Emit machine-readable JSON to stdout.

## Reading the output

Every command writes a one-line summary to STDERR like:
  [codag] 12450→340 est. tok (97% reduction) in 1.2s

This tells you estimated input tokens, estimated output tokens, reduction percentage, and latency.
Use it to confirm compression worked.

Tiny inputs (roughly ≤10 lines or ≤225 est. tokens) are returned verbatim
without a server round-trip; ` + "`--json`" + ` labels these ` + "`compact_engine: passthrough`" + `.

## Bounds and truncation

Log collection is time-bounded: 90 seconds (no line cap).
When the bound (or Ctrl-C) cuts the stream short, codag says so explicitly:

- CLI: a ` + "`[codag] note: ...`" + ` line on stderr before the summary.
- MCP tools: ` + "`[codag] note: ...`" + ` lines appended to the result text,
  including the wrapped command's exit status if it failed.

A summary carrying such a note covers a PARTIAL log window — do not treat it
as the complete picture; narrow the query (e.g. ` + "`--since`" + `, ` + "`--tail`" + `) instead.

## Failure modes

- Exit code 1 + ` + "`error: ...`" + ` on stderr if the API is unreachable or rejected
  the request. Pass ` + "`--server`" + ` to override the configured server URL,
  or run ` + "`codag auth login`" + ` if the server says you're not signed in.
- If a tool returns ` + "`CODAG_PRO_REQUIRED`" + `, ` + "`CODAG_CREDITS_EXHAUSTED`" + `, or
  ` + "`CODAG_BILLING_REQUIRED`" + `, tell the user to open Billing, upgrade/manage the
  workspace plan, or run ` + "`codag disable`" + ` to remove codag MCP tools from
  their agents.
- The wrapped child's exit code is propagated, so wrapping a failing command
  still surfaces the failure.

## One-liner cheatsheet to remember

  codag wrap -- <any-log-command>               # most agent-friendly CLI fallback
  codag wrap -- cat /path/to/log                # local file
  codag wrap --service api -- railway logs      # tagged with a service

## Anti-patterns

- Do NOT paste raw logs into your context if you have access to ` + "`codag`" + `.
- Do NOT skip --service/--incident-type when you know them — it improves the summary.
- Do NOT set --json unless your downstream tool actually parses JSON.
`
