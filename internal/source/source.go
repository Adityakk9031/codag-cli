// Package source attributes where wrapped logs came from, so usage analytics can
// answer "where do my logs originate". Detection is deterministic — it reads the
// wrapped command, never the log content — so a tagged source is ground truth,
// not a guess. Shared by the `wrap` CLI command and the MCP tool dispatch.
package source

import (
	"path/filepath"
	"strings"
)

// wrapperPrograms are launchers that prefix the real command; we look past them
// so `sudo railway logs` attributes to "railway", not "sudo".
var wrapperPrograms = map[string]bool{
	"sudo": true, "nohup": true, "time": true, "stdbuf": true, "nice": true, "ionice": true,
}

// aliases normalizes tools with multiple binary names / file readers to a single
// label. Only safe, non-guessing synonyms belong here.
var aliases = map[string]string{
	"flyctl":         "fly",
	"docker-compose": "docker",
	"sentry-cli":     "sentry",
	"datadog-ci":     "datadog",
	"cat":            "file",
	"tail":           "file",
	"head":           "file",
	"zcat":           "file",
	"less":           "file",
	"more":           "file",
}

// Detect attributes where the wrapped logs came from. Priority: explicit value,
// then the wrapped program's (normalized) name, then "stdin" when there is no
// command and we genuinely can't tell. Never empty — "stdin" is an honest "we
// don't know the upstream tool", not a guess dressed up as certainty.
func Detect(childArgs []string, explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	prog := effectiveProgram(childArgs)
	if prog == "" {
		return "stdin"
	}
	if norm, ok := aliases[prog]; ok {
		return norm
	}
	return prog
}

// Metadata builds the request metadata, omitting empty keys. `src` is effectively
// always set, so origin is attributed on every call; `incidentType` is only
// present when supplied.
func Metadata(incidentType, src string) map[string]interface{} {
	m := map[string]interface{}{}
	if incidentType != "" {
		m["incident_type"] = incidentType
	}
	if src != "" {
		m["source"] = src
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

// effectiveProgram returns the cleaned basename of the real command, skipping
// launcher wrappers. Returns "" when there is no child command (stdin path).
func effectiveProgram(childArgs []string) string {
	for i := 0; i < len(childArgs); i++ {
		name := cleanProg(childArgs[i])
		if wrapperPrograms[name] && i+1 < len(childArgs) {
			continue
		}
		return name
	}
	return ""
}

// cleanProg lowercases the basename and strips a file extension (e.g. .exe).
func cleanProg(arg string) string {
	base := filepath.Base(arg)
	base = strings.TrimSuffix(base, filepath.Ext(base))
	return strings.ToLower(base)
}
