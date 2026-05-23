package setup

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Agent is one MCP-aware agent we know how to register codag with.
type Agent struct {
	Name           string // human-readable
	LocationHint   string // where we found it (CLI on PATH, config dir, etc.)
	RegisterMethod string // describe the path we'll take
	Register       func(codagBin string) error
}

// MCPConfigTarget is one known agent config file that may contain a
// codag MCP server entry. Used by `codag disable`.
type MCPConfigTarget struct {
	Name string
	Path string
}

func knownMCPConfigTargets() []MCPConfigTarget {
	return []MCPConfigTarget{
		{Name: "Claude Code", Path: homeRel(".claude/mcp_servers.json")},
		{Name: "Codex", Path: homeRel(".codex/mcp.json")},
		{Name: "Cursor", Path: homeRel(".cursor/mcp.json")},
		{Name: "Cursor", Path: homeRel("Library/Application Support/Cursor/User/mcp.json")},
	}
}

// detectAgents probes the local machine for installed MCP-aware agents
// and returns one Agent struct per detected one with a Register closure
// already bound to the right registration mechanism.
func detectAgents() []Agent {
	var found []Agent

	// Claude Code
	if path, err := exec.LookPath("claude"); err == nil {
		found = append(found, Agent{
			Name:           "Claude Code",
			LocationHint:   "claude on PATH at " + path,
			RegisterMethod: "`claude mcp add codag -- <bin> mcp serve`",
			Register: func(codagBin string) error {
				return registerViaCLI("claude", []string{"mcp", "add", "codag", "--", codagBin, "mcp", "serve"})
			},
		})
	} else if existsDir(homeRel(".claude")) {
		// Fallback: write directly to ~/.claude/mcp_servers.json
		found = append(found, Agent{
			Name:           "Claude Code",
			LocationHint:   "~/.claude/ exists (CLI not on PATH; will write config directly)",
			RegisterMethod: "edit ~/.claude/mcp_servers.json",
			Register: func(codagBin string) error {
				return mergeMCPJSON(homeRel(".claude/mcp_servers.json"), "codag", codagBin)
			},
		})
	}

	// Codex (OpenAI)
	if path, err := exec.LookPath("codex"); err == nil {
		found = append(found, Agent{
			Name:           "Codex",
			LocationHint:   "codex on PATH at " + path,
			RegisterMethod: "`codex mcp add codag -- <bin> mcp serve`",
			Register: func(codagBin string) error {
				// Codex's CLI shape is similar to Claude's; if `codex mcp add`
				// isn't supported on this version, fall back to file write.
				if err := registerViaCLI("codex", []string{"mcp", "add", "codag", "--", codagBin, "mcp", "serve"}); err == nil {
					return nil
				}
				return mergeMCPJSON(homeRel(".codex/mcp.json"), "codag", codagBin)
			},
		})
	} else if existsDir(homeRel(".codex")) {
		found = append(found, Agent{
			Name:           "Codex",
			LocationHint:   "~/.codex/ exists (CLI not on PATH; will write config directly)",
			RegisterMethod: "edit ~/.codex/mcp.json",
			Register: func(codagBin string) error {
				return mergeMCPJSON(homeRel(".codex/mcp.json"), "codag", codagBin)
			},
		})
	}

	// Cursor — config-file only, no CLI registration command we can rely on.
	cursorPaths := []string{
		homeRel(".cursor/mcp.json"),
		homeRel("Library/Application Support/Cursor/User/mcp.json"),
	}
	for _, p := range cursorPaths {
		if existsDir(filepath.Dir(p)) {
			cursorPath := p
			found = append(found, Agent{
				Name:           "Cursor",
				LocationHint:   cursorPath,
				RegisterMethod: "edit " + cursorPath,
				Register: func(codagBin string) error {
					return mergeMCPJSON(cursorPath, "codag", codagBin)
				},
			})
			break // only register once even if both paths exist
		}
	}

	return found
}

// registerViaCLI runs an agent's own `mcp add` command.
func registerViaCLI(bin string, args []string) error {
	c := exec.Command(bin, args...) // #nosec G204 -- bin is selected from detected supported agent CLIs.
	out, err := c.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v failed: %v: %s", bin, args, err, string(out))
	}
	return nil
}

// mergeMCPJSON edits an MCP config file in place, adding (or replacing) an
// entry for `name` pointing at `codagBin mcp serve`. Preserves other
// servers in the same file. Creates the file (and parent dir) if missing.
//
// File schema (Claude Code, Cursor, Codex, and most MCP clients converge
// on this shape):
//
//	{
//	  "mcpServers": {
//	    "codag": { "command": "/path/to/codag", "args": ["mcp", "serve"] },
//	    ...other servers...
//	  }
//	}
func mergeMCPJSON(path, name, codagBin string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	type serverEntry struct {
		Command string            `json:"command"`
		Args    []string          `json:"args,omitempty"`
		Env     map[string]string `json:"env,omitempty"`
	}
	doc := map[string]json.RawMessage{}
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 { // #nosec G304 -- setup only reads known MCP config paths.
		if err := json.Unmarshal(data, &doc); err != nil {
			return fmt.Errorf("parse existing %s: %w", path, err)
		}
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", path, err)
	}

	servers := map[string]serverEntry{}
	if raw := doc["mcpServers"]; len(raw) > 0 && strings.TrimSpace(string(raw)) != "null" {
		if err := json.Unmarshal(raw, &servers); err != nil {
			return fmt.Errorf("parse existing %s.mcpServers: %w", path, err)
		}
	}
	if raw := doc["servers"]; len(raw) > 0 && strings.TrimSpace(string(raw)) != "null" {
		legacy := map[string]serverEntry{}
		if err := json.Unmarshal(raw, &legacy); err != nil {
			return fmt.Errorf("parse existing %s.servers: %w", path, err)
		}
		for k, v := range legacy {
			if _, exists := servers[k]; !exists {
				servers[k] = v
			}
		}
	}

	servers[name] = serverEntry{
		Command: codagBin,
		Args:    []string{"mcp", "serve"},
	}

	rawServers, err := json.Marshal(servers)
	if err != nil {
		return err
	}
	doc["mcpServers"] = rawServers
	delete(doc, "servers")

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// removeMCPJSON removes an MCP server entry by name from either supported
// top-level key ("mcpServers" or legacy "servers"). It preserves other
// top-level JSON fields and is idempotent.
func removeMCPJSON(path, name string) (bool, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- disable only reads known MCP config paths.
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return false, nil
	}

	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return false, fmt.Errorf("parse existing %s: %w", path, err)
	}

	changed := false
	for _, key := range []string{"mcpServers", "servers"} {
		removed, err := removeMCPServerEntry(doc, key, name)
		if err != nil {
			return false, fmt.Errorf("parse %s.%s: %w", path, key, err)
		}
		changed = changed || removed
	}
	if !changed {
		return false, nil
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return false, err
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		return false, fmt.Errorf("write %s: %w", path, err)
	}
	return true, nil
}

func removeMCPServerEntry(doc map[string]json.RawMessage, key, name string) (bool, error) {
	raw, ok := doc[key]
	if !ok || len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return false, nil
	}
	var servers map[string]json.RawMessage
	if err := json.Unmarshal(raw, &servers); err != nil {
		return false, err
	}
	if _, ok := servers[name]; !ok {
		return false, nil
	}
	delete(servers, name)
	if len(servers) == 0 {
		delete(doc, key)
		return true, nil
	}
	next, err := json.Marshal(servers)
	if err != nil {
		return false, err
	}
	doc[key] = next
	return true, nil
}

func homeRel(rel string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return rel
	}
	return filepath.Join(home, rel)
}

func existsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
