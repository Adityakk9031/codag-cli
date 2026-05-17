package mcp

import (
	"fmt"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
)

// RegisterAll wires every shipped tool into the server. Order doesn't
// matter for protocol correctness, but agents render the tools/list reply
// in the order returned, so we group named providers first and put the
// generic catch-alls at the bottom.
func RegisterAll(s *Server) {
	// ---- CLI-based providers (passthrough args) ----
	registerCLITool(s, cliTool{
		name:     "tail_vercel",
		summary:  "Tail Vercel deployment logs as a compacted incident capsule.",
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
		summary:  "Tail logs from a Kubernetes pod / deployment / namespace as a compacted incident capsule.",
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
		summary:  "Tail an AWS CloudWatch log group as a compacted incident capsule.",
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
		summary:  "Get the log of a GitHub Actions run as a compacted incident capsule.",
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
		summary:  "Tail a docker container as a compacted incident capsule.",
		bin:      "docker",
		baseArgs: []string{"logs"},
		examples: []string{
			`args=["--tail=500", "my-container"]`,
			`args=["--since=5m", "--timestamps", "my-container"]`,
		},
	})

	// ---- Generic catch-alls ----
	s.Register(Tool{
		Name: "wrap",
		Description: `Run any allowlisted log-fetching or log-reading command and return a compacted incident capsule.

USE THIS:
- For LOCAL FILES: bin="cat" / "tail" / "head" / "zcat" with the file path in args.
- For provider CLIs that don't have a named codag.tail_* tool (railway,
  fly, heroku, render, journalctl, stern, wrangler, gcloud, netlify).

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

Allowlisted read-only log shapes: cat/tail/head/zcat for files, aws logs tail,
gcloud logging read, kubectl logs, vercel/railway/flyctl/heroku/render/netlify logs,
docker logs or docker compose logs, wrangler tail, gh run view, journalctl,
stern, and logcli query.`,
		InputSchema: schemaWithArgs(map[string]string{
			"bin":  "Provider CLI or file reader binary.",
			"args": "Flags + positional args. Must match a read-only log-reading shape.",
		}, []string{"bin"}),
		Annotations: longRunningAnnotations("wrap"),
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			bin := strArg(args, "bin")
			pass := strSliceArg(args, "args")
			if err := validateLogCommand(bin, pass); err != nil {
				return "", err
			}
			return runChildAndCompact(ctx.Context, bin, pass, "info", "", "")
		},
	})

	s.Register(Tool{
		Name: "compact",
		Description: `Compact a raw blob of already-fetched log text into an incident capsule.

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
  service - optional service tag for all lines.`,
		InputSchema: schemaWithArgs(map[string]string{
			"text":    "Raw log text. Newline-separated.",
			"level":   "Default level (info|warn|error|fatal). Auto-detected per line if 'info'.",
			"service": "Optional service tag.",
		}, []string{"text"}),
		Annotations: longRunningAnnotations("compact"),
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			return compactRawText(strArg(args, "text"), strArg(args, "level"), strArg(args, "service"), "")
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
			h, err := c.Health()
			if err != nil {
				return "", err
			}
			out := fmt.Sprintf("codag server: %v\n", h)
			return out, nil
		},
	})
}

// longRunningAnnotations returns the MCP tool annotations that signal to
// MCP-aware clients (Claude Code, Cursor, Codex) that this tool is
// expected to be slow but synchronous. These hints prevent some clients
// from treating a 60s wait as a hang.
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
			"args": "Flags + positional args passed to the underlying CLI verbatim. Use the CLI's own syntax (e.g. --since=1h for vercel).",
		}, nil),
		Annotations: longRunningAnnotations(t.name),
		Handler: func(ctx ToolCtx, args map[string]any) (string, error) {
			full := append([]string{}, t.baseArgs...)
			full = append(full, strSliceArg(args, "args")...)
			if err := validateLogCommand(t.bin, full); err != nil {
				return "", err
			}
			return runChildAndCompact(ctx.Context, t.bin, full, "info", "", t.name)
		},
	})
}

// schemaWithArgs builds a minimal JSON-Schema-shaped input schema for an
// MCP tool. agents use it for arg-name autocomplete + light validation.
func schemaWithArgs(props map[string]string, required []string) map[string]interface{} {
	properties := map[string]interface{}{}
	for k, desc := range props {
		typ := "string"
		if k == "args" {
			typ = "array"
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

// allowlistedBins is the closed set the generic `wrap` tool will run. Each
// is a known log-fetching provider CLI. Anything outside this list is
// rejected — protects against the agent shelling out arbitrary commands.
var allowlistedBins = []string{
	// File readers — the agent already knows these and uses them by default
	// when a user points at a log file path.
	"cat", "tail", "head", "zcat",
	// Provider log-fetching CLIs.
	"aws", "gcloud", "kubectl", "vercel", "railway", "flyctl", "heroku",
	"render", "netlify", "wrangler", "docker", "journalctl", "stern", "gh",
	"logcli",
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
	case "kubectl", "vercel", "railway", "flyctl", "heroku", "render", "netlify":
		return requirePrefix(bin, args, "logs")
	case "wrangler":
		return requirePrefix(bin, args, "tail")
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
