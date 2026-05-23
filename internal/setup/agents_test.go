package setup

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveMCPJSONRemovesOnlyCodagEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	input := []byte(`{
	  "mcpServers": {
	    "codag": { "command": "/bin/codag", "args": ["mcp", "serve"] },
	    "other": { "command": "/bin/other" }
	  },
	  "servers": {
	    "codag": { "command": "/legacy/codag" },
	    "legacy": { "command": "/bin/legacy" }
	  },
	  "custom": true
	}`)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	removed, err := removeMCPJSON(path, "codag")
	if err != nil {
		t.Fatalf("removeMCPJSON: %v", err)
	}
	if !removed {
		t.Fatal("removed=false, want true")
	}

	var got map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("parse output: %v", err)
	}

	mcpServers := got["mcpServers"].(map[string]any)
	if _, ok := mcpServers["codag"]; ok {
		t.Fatal("codag still present in mcpServers")
	}
	if _, ok := mcpServers["other"]; !ok {
		t.Fatal("other server was removed from mcpServers")
	}
	servers := got["servers"].(map[string]any)
	if _, ok := servers["codag"]; ok {
		t.Fatal("codag still present in legacy servers")
	}
	if _, ok := servers["legacy"]; !ok {
		t.Fatal("legacy server was removed")
	}
	if got["custom"] != true {
		t.Fatal("custom top-level field was not preserved")
	}
}

func TestRemoveMCPJSONMissingFileIsNoop(t *testing.T) {
	removed, err := removeMCPJSON(filepath.Join(t.TempDir(), "missing.json"), "codag")
	if err != nil {
		t.Fatalf("removeMCPJSON missing file: %v", err)
	}
	if removed {
		t.Fatal("removed=true for missing file")
	}
}

func TestMergeMCPJSONPreservesTopLevelFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mcp.json")
	input := []byte(`{
	  "mcpServers": {
	    "other": { "command": "/bin/other" }
	  },
	  "servers": {
	    "legacy": { "command": "/bin/legacy" }
	  },
	  "custom": true
	}`)
	if err := os.WriteFile(path, input, 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	if err := mergeMCPJSON(path, "codag", "/bin/codag"); err != nil {
		t.Fatalf("mergeMCPJSON: %v", err)
	}

	var got map[string]any
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("parse output: %v", err)
	}

	if got["custom"] != true {
		t.Fatal("custom top-level field was not preserved")
	}
	if _, ok := got["servers"]; ok {
		t.Fatal("legacy servers key should be migrated to mcpServers")
	}
	mcpServers := got["mcpServers"].(map[string]any)
	for _, name := range []string{"codag", "other", "legacy"} {
		if _, ok := mcpServers[name]; !ok {
			t.Fatalf("%s server missing after merge", name)
		}
	}
}
