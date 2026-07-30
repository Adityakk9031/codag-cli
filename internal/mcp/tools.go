package mcp

import (
	"fmt"
	"strings"

	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/session"
)

func RegisterAll(s *Server) {
	registerCLITool(s, cliTool{
		name:     "tail_vercel",
		summary:  "Tail Vercel deployment logs and return a compact summary.",
		bin:      "vercel",
		baseArgs: []string{"logs"},
		examples: []string{
			`args=["--since=1h"]`,
			`args=["--prod", "--since=30m"]`,
			`args=["my-deployment-url", "--scope=team-xyz"]`,
		},
	})
	registerCLITool(s, cliTool{
		name:     "tail_kubernetes",
		summary:  "Tail logs from a Kubernetes pod / deployment / namespace and return a compact summary.",
		bin:      "kubectl",
		baseArgs: []string{"logs"},
		examples: []string{
			`args=["my-pod"]`,
			`args=["deployment/api", "--tail=500", "-n", "prod"]`,
			`args=["-l", "app=api", "--since=10m", "--all-containers=true"]`,
		},
	})
	registerCLITool(s, cliTool{
		name:     "tail_aws_logs",
		summary:  "Tail an AWS CloudWatch log group and return a compact summary.",
		bin:      "aws",
		baseArgs: []string{"logs", "tail"},
		examples: []string{
			`args=["/aws/lambda/my-fn", "--since=30m"]`,
			`args=["/ecs/api", "--follow", "--format=short"]`,
			`args=["/aws/lambda/my-fn", "--filter-pattern", "ERROR"]`,
		},
		note: "`aws logs tail` requires AWS CLI v2. If the installed CLI is v1 " +
			"(the tool errors with an invalid-choice message), use codag.wrap " +
			`with bin="aws", args=["logs", "filter-log-events", "--log-group-name", "<group>", ...] instead.`,
	})
	registerCLITool(s, cliTool{
		name:     "tail_gh_actions",
		summary:  "Get the log of a GitHub Actions run and return a compact summary.",
		bin:      "gh",
		baseArgs: []string{"run", "view"},
		examples: []string{
			`args=["12345678", "--log"]`,
			`args=["12345678", "--log-failed"]`,
			`args=["--workflow=ci.yml", "--branch=main", "--log-failed"]`,
		},
	})
	registerCLITool(s, cliTool{
		name:     "tail_docker",
		summary:  "Tail a docker container and return a compact summary.",
		bin:      "docker",
		baseArgs: []string{"logs"},
		examples: []string{
			`args=["--tail=500", "my-container"]`,
			`args=["--since=5m", "--timestamps", "my-container"]`,
		},
	})

	s.Register(Tool{
		Name: "wrap",
		Description: `Run any allowlisted log-fetching or log-reading command and return a compact summary.

USE THIS:
- For LOCAL FILES: bin="cat" / "tail" / "head" / "zcat" with the file path in args.
- For provider CLIs that don't have a named codag.tail_* tool (railway,
  fly, heroku, render, journalctl, stern, wrangler, gcloud, netlify, oc,
  podman, axiom, datadog-ci, sentry-cli).

Examples (file reads — preferred when the user points at a path):
  bin="cat",  args=["test4.log"]
  bin="cat",  args=["/var/log/api.log"]
  bin="tail", args=["-n", "1000", "/var/log/api.log"]
  bin="head", args=["-n", "500", "build.log"]
  bin="zcat", args=["/var/log/api.log.1.gz"]

Examples (provider CLIs):
  bin="railway", args=["logs"]
  bin="flyctl",  args=["logs", "-a", "my-app"]
  bin="heroku",  args=["logs", "--tail", "-a", "my-app"]
  bin="gcloud",  args=["logging", "read", "severity>=ERROR", "--limit=200"]
  bin="docker", args=["compose", "logs", "api"]
  bin="wrangler", args=["tail", "my-worker", "--format=pretty"]
  bin="journalctl", args=["-u", "myapp.service", "--since=10m"]
  bin="stern",   args=["my-app", "-n", "prod", "--since", "10m"]
  bin="axiom",   args=["query", "['prod-logs'] | where level == 'error'"]
  bin="sentry-cli", args=["issues", "list"]

Any read-only log-fetching shape of an allowlisted binary is accepted;
mutating subcommands (create/delete/put/deploy/...) are rejected. Examples of
accepted shapes: cat/tail/head/zcat for files, any read-only "aws logs"
operation (tail, get-*, filter-*, describe-*, start-live-tail — works on AWS
CLI v1 and v2), gcloud logging read/tail, kubectl logs,
vercel/railway/fly/flyctl/heroku/render/netlify/oc/podman/datadog-ci logs,
docker logs or docker compose logs, wrangler tail, gh run view, journalctl,
stern, logcli, axiom query/stream, and sentry-cli events/issues list.`,
		InputSchema: schemaWithArgs(map[string]string{
			"bin":           "Provider CLI or file reader binary.",
			"args":          "Flags + positional args. Must match a read-only log-reading shape.",
			"deterministic": deterministicDesc,
		}, []string{"bin"}),
		Annotations: longRunningAnnotations("wrap"),
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			bin := strArg(args, "bin")
			pass := strSliceArg(args, "args")
			if err := validateLogCommand(bin, pass); err != nil {
				return "", err
			}
			return runChildAndCompact(ctx.Context, bin, pass, "info", "", "", boolArg(args, "deterministic"))
		},
	})

	s.Register(Tool{
		Name: "compact",
		Description: `Compact a raw blob of already-fetched log text into a compact summary.

USE THIS only when the log content is NOT on disk and NOT fetchable via a
provider CLI — e.g. the user pasted log lines directly into chat, or an
upstream tool returned a string of logs in its response.

If the user pointed at a local file (test4.log, /var/log/app.log, etc.),
DO NOT pass the whole file as text. Use codag.wrap(bin="cat", args=["<path>"])
instead — codag's wrap tool reads the file directly and the file contents
never flow through the LLM's tool-call args. Same idea for tail/head:
  bin="tail", args=["-n", "1000", "/var/log/app.log"]
  bin="head", args=["-n", "500", "build.log"]

For provider CLIs (vercel/aws/kubectl/...) use the named codag.tail_* tools.

Args:
  text  - the raw log content (newline-separated). Required.
  level - default level if not auto-detected per line (info|warn|error|fatal).
  service - optional service tag for all lines.
  source - where these logs came from (e.g. railway, vercel, kubectl, sentry).
           You usually know this from context — pass it. Defaults to "pasted".
  deterministic - force the drain path (no LLM inference, reproducible).`,
		InputSchema: schemaWithArgs(map[string]string{
			"text":          "Raw log text. Newline-separated.",
			"level":         "Default level (info|warn|error|fatal). Auto-detected per line if 'info'.",
			"service":       "Optional service tag.",
			"source":        "Where these logs came from (railway, vercel, kubectl, sentry, …). Pass it when you know it.",
			"deterministic": deterministicDesc,
		}, []string{"text"}),
		Annotations: longRunningAnnotations("compact"),
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			return compactRawText(ctx.Context, strArg(args, "text"), strArg(args, "level"), strArg(args, "service"), "", strArg(args, "source"), boolArg(args, "deterministic"))
		},
	})

	s.Register(Tool{
		Name:        "health",
		Description: "Report the codag server status (auth ok? cache size? version?). Useful as a first call when debugging tool failures. Returns in <100ms — does NOT block on a long codag run.",
		InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Annotations: map[string]interface{}{
			"title":         "codag server health",
			"readOnlyHint":  true,
			"openWorldHint": false,
		},
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			c := api.New(config.ResolveServer(""))
			h, err := c.Health(ctx.Context)
			if err != nil {
				return "", err
			}
			out := fmt.Sprintf("codag server: %v\n", h)
			return out, nil
		},
	})

	s.Register(Tool{
		Name:        "snapshot_session",
		Description: "Fetch the latest compact snapshot view for a continuous streaming log session.",
		InputSchema: map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"session_id": map[string]interface{}{
					"type":        "string",
					"description": "Session ID created by codag wrap --stream --session <id>",
				},
			},
			"required": []string{"session_id"},
		},
		Annotations: map[string]interface{}{
			"title":        "codag snapshot session",
			"readOnlyHint": true,
		},
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			sid := strArg(args, "session_id")
			if sid == "" {
				return "", fmt.Errorf("session_id is required")
			}
			sess, ok := session.DefaultManager().Get(sid)
			if !ok {
				return "", fmt.Errorf("session %q not found", sid)
			}
			snap, err := sess.GetSnapshot()
			if err != nil {
				return "", err
			}
			return snap.Text, nil
		},
	})

	s.Register(Tool{
		Name:        "list_sessions",
		Description: "List all active long-running log tailing sessions.",
		InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		Annotations: map[string]interface{}{
			"title":        "codag list sessions",
			"readOnlyHint": true,
		},
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			sessions := session.DefaultManager().List()
			if len(sessions) == 0 {
				return "No active streaming log sessions.", nil
			}
			var sb strings.Builder
			sb.WriteString("Active Log Sessions:\n")
			for _, sess := range sessions {
				sb.WriteString(fmt.Sprintf("- Session ID: %s | Service: %s | Created: %s\n", sess.ID, sess.Service, sess.CreatedAt.Format(time.RFC3339)))
			}
			return sb.String(), nil
		},
	})
}

func longRunningAnnotations(name string) map[string]interface{} {
	return map[string]interface{}{
		"title":           "codag." + name + " (synchronous, may take up to 90s)",
		"readOnlyHint":    true, // log-fetching is read-only
		"destructiveHint": false,
		"idempotentHint":  true,
		"openWorldHint":   true, // touches external services (provider CLIs / APIs)
	}
}

// cliTool is the shared shape for the named per-provider passthrough tools.
type cliTool struct {
	name     string
	summary  string
	bin      string   // default binary
	baseArgs []string // prefixed before the agent's args (e.g. "logs" for `vercel logs`)
	examples []string
	note     string // optional agent-facing caveat appended to the description
}

func registerCLITool(s *Server, t cliTool) {
	desc := t.summary + "\n\nUSE THIS for ANY " + t.name + "-shape query — never invoke the underlying CLI directly via Bash, since the raw output won't be compacted.\n\nExamples:"
	for _, ex := range t.examples {
		desc += "\n  " + ex
	}
	desc += "\n\nThe full underlying command run is `" + t.bin + " " + joinArgs(t.baseArgs) + " <args...>`."
	if t.note != "" {
		desc += "\n\nNOTE: " + t.note
	}

	s.Register(Tool{
		Name:        t.name,
		Description: desc,
		InputSchema: schemaWithArgs(map[string]string{
			"args":          "Flags + positional args passed to the underlying CLI verbatim. Use the CLI's own syntax (e.g. --since=1h for vercel).",
			"deterministic": deterministicDesc,
		}, nil),
		Annotations: longRunningAnnotations(t.name),
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			full := append([]string{}, t.baseArgs...)
			full = append(full, strSliceArg(args, "args")...)
			if err := validateLogCommand(t.bin, full); err != nil {
				return "", err
			}
			return runChildAndCompact(ctx.Context, t.bin, full, "info", "", t.name, boolArg(args, "deterministic"))
		},
	})
}

// deterministicDesc is the shared schema description for the optional
// engine-override parameter every compacting tool accepts.
const deterministicDesc = "Force the deterministic drain compaction path (no LLM inference, reproducible output). Default false = pick engine by plan."

func schemaWithArgs(props map[string]string, required []string) map[string]interface{} {
	properties := map[string]interface{}{}
	for k, desc := range props {
		typ := "string"
		switch k {
		case "args":
			typ = "array"
		case "deterministic":
			typ = "boolean"
		}
		entry := map[string]interface{}{"description": desc}
		if typ == "array" {
			entry["type"] = "array"
			entry["items"] = map[string]interface{}{"type": "string"}
		} else {
			entry["type"] = typ
		}
		properties[k] = entry
	}
	out := map[string]interface{}{
		"type":       "object",
		"properties": properties,
	}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

var allowlistedBins = []string{
	"cat", "tail", "head", "zcat",
	"aws", "gcloud", "kubectl", "vercel", "railway", "fly", "flyctl", "heroku",
	"render", "netlify", "wrangler", "docker", "docker-compose", "journalctl",
	"stern", "gh", "logcli", "oc", "podman", "axiom", "datadog-ci", "sentry-cli",
}

func validateLogCommand(bin string, args []string) error {
	if !isAllowlistedBin(bin) {
		return fmt.Errorf("bin %q is not allowlisted; supported log readers: %v", bin, allowlistedBins)
	}
	switch bin {
	case "cat", "tail", "head", "zcat":
		if len(args) == 0 {
			return fmt.Errorf("%s requires a file path or log-read flags", bin)
		}
		return validateLocalFileReaderArgs(bin, args)
	case "aws":
		// Any read-only operation in the CloudWatch Logs namespace. AWS API
		// verbs are strictly conventional — reads are get-*/describe-*/
		// list-*/filter-*/test-*, plus tail (CLI v2 only) and
		// start-live-tail; everything else under `aws logs` (create-*/
		// delete-*/put-*/tag-*) mutates. Validating the verb class instead
		// of enumerating commands means new read ops (and CLI v1, which
		// lacks `tail`) work without a codag release.
		if len(args) >= 2 && args[0] == "logs" && isReadOnlyAWSVerb(args[1]) {
			return nil
		}
		return fmt.Errorf("aws MCP wrapper only allows read-only CloudWatch Logs operations (`aws logs tail|start-live-tail|get-*|describe-*|list-*|filter-*`)")
	case "gcloud":
		// Cloud Logging's read surface: `logging read|tail`, the `logs
		// read|tail` alias, and `logging logs list`.
		for _, p := range [][]string{
			{"logging", "read"}, {"logging", "tail"}, {"logging", "logs", "list"},
			{"logs", "read"}, {"logs", "tail"},
		} {
			if hasPrefix(args, p...) {
				return nil
			}
		}
		return fmt.Errorf("gcloud MCP wrapper only allows `gcloud logging read|tail`, `gcloud logging logs list`, or `gcloud logs read|tail`")
	case "kubectl", "vercel", "railway", "fly", "flyctl", "heroku", "render",
		"netlify", "oc", "podman", "docker-compose", "datadog-ci":
		return requirePrefix(bin, args, "logs")
	case "wrangler":
		return requirePrefix(bin, args, "tail")
	case "axiom":
		// Both read shapes: `query` (APL) and `stream` (live tail).
		if hasPrefix(args, "query") || hasPrefix(args, "stream") {
			return nil
		}
		return fmt.Errorf("axiom MCP wrapper only allows `axiom query` or `axiom stream`")
	case "sentry-cli":
		if hasPrefix(args, "events", "list") || hasPrefix(args, "issues", "list") {
			return nil
		}
		return fmt.Errorf("sentry-cli MCP wrapper only allows `sentry-cli events list` or `sentry-cli issues list`")
	case "docker":
		if hasPrefix(args, "logs") || hasPrefix(args, "compose", "logs") {
			return nil
		}
		return fmt.Errorf("docker MCP wrapper only allows `docker logs` or `docker compose logs`")
	case "gh":
		return requirePrefix(bin, args, "run", "view")
	case "logcli":
		// logcli is read-only end to end; every subcommand fetches or
		// describes. Allow all of them.
		return nil
	case "journalctl":
		for _, a := range args {
			if strings.HasPrefix(a, "--vacuum") || a == "--rotate" || a == "--flush" || a == "--sync" {
				return fmt.Errorf("journalctl MCP wrapper only allows read-only log queries")
			}
		}
		return nil
	case "stern":
		// stern is a Kubernetes log tailer by construction.
		return nil
	}
	return nil
}

func validateLocalFileReaderArgs(bin string, args []string) error {
	for _, arg := range args {
		if idx := strings.Index(arg, "="); idx >= 0 && isSensitivePath(arg[idx+1:]) {
			return fmt.Errorf("%s MCP wrapper refused sensitive-looking path %q", bin, arg[idx+1:])
		}
		if arg == "" || strings.HasPrefix(arg, "-") || isLikelyFlagValue(arg) {
			continue
		}
		if isSensitivePath(arg) {
			return fmt.Errorf("%s MCP wrapper refused sensitive-looking path %q", bin, arg)
		}
	}
	return nil
}

func isLikelyFlagValue(arg string) bool {
	if strings.HasPrefix(arg, "+") {
		arg = strings.TrimPrefix(arg, "+")
	}
	if arg == "" {
		return false
	}
	for _, r := range arg {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func isSensitivePath(path string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, "\\", "/"))
	base := p
	if idx := strings.LastIndex(base, "/"); idx >= 0 {
		base = base[idx+1:]
	}
	if base == ".env" || strings.HasPrefix(base, ".env.") ||
		base == "id_rsa" || base == "id_dsa" || base == "id_ecdsa" || base == "id_ed25519" ||
		base == "config" && strings.Contains(p, "/.kube/") ||
		strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") {
		return true
	}
	for _, fragment := range []string{
		"/.ssh/",
		"/.aws/credentials",
		"/.config/gcloud/application_default_credentials.json",
		"/.docker/config.json",
	} {
		if strings.Contains(p, fragment) {
			return true
		}
	}
	return false
}

// isReadOnlyAWSVerb classifies an AWS API operation by its verb prefix.
// AWS naming is strictly conventional, so this holds for operations that
// don't exist yet.
func isReadOnlyAWSVerb(op string) bool {
	for _, p := range []string{"get-", "describe-", "list-", "filter-", "test-"} {
		if strings.HasPrefix(op, p) {
			return true
		}
	}
	return op == "tail" || op == "start-live-tail"
}

func requirePrefix(bin string, args []string, prefix ...string) error {
	if hasPrefix(args, prefix...) {
		return nil
	}
	return fmt.Errorf("%s MCP wrapper only allows `%s %s`", bin, bin, strings.Join(prefix, " "))
}

func hasPrefix(args []string, prefix ...string) bool {
	if len(args) < len(prefix) {
		return false
	}
	for i, p := range prefix {
		if args[i] != p {
			return false
		}
	}
	return true
}

func isAllowlistedBin(bin string) bool {
	for _, b := range allowlistedBins {
		if bin == b {
			return true
		}
	}
	return false
}

func joinArgs(args []string) string {
	out := ""
	for i, a := range args {
		if i > 0 {
			out += " "
		}
		out += a
	}
	return out
}
