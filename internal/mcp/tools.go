package mcp

import (
	"fmt"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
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

Allowlisted read-only log shapes: cat/tail/head/zcat for files, aws logs tail,
gcloud logging read, kubectl logs, vercel/railway/fly/flyctl/heroku/render/
netlify/oc/podman/datadog-ci logs, docker logs or docker compose logs,
wrangler tail, gh run view, journalctl, stern, logcli query, axiom query,
and sentry-cli events/issues list.`,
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
}

func registerCLITool(s *Server, t cliTool) {
	desc := t.summary + "\n\nUSE THIS for ANY " + t.name + "-shape query — never invoke the underlying CLI directly via Bash, since the raw output won't be compacted.\n\nExamples:"
	for _, ex := range t.examples {
		desc += "\n  " + ex
	}
	desc += "\n\nThe full underlying command run is `" + t.bin + " " + joinArgs(t.baseArgs) + " <args...>`."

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
		return requirePrefix(bin, args, "logs", "tail")
	case "gcloud":
		return requirePrefix(bin, args, "logging", "read")
	case "kubectl", "vercel", "railway", "fly", "flyctl", "heroku", "render",
		"netlify", "oc", "podman", "docker-compose", "datadog-ci":
		return requirePrefix(bin, args, "logs")
	case "wrangler":
		return requirePrefix(bin, args, "tail")
	case "axiom":
		return requirePrefix(bin, args, "query")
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
		return requirePrefix(bin, args, "query")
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
