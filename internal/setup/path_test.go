package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteShellPathBlockIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".zshrc")
	if err := os.WriteFile(path, []byte("export EXISTING=1\n"), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	target := shellPathTarget{Path: path, Syntax: "sh"}

	if err := writeShellPathBlock(target, "/opt/codag/bin"); err != nil {
		t.Fatalf("first writeShellPathBlock: %v", err)
	}
	if err := writeShellPathBlock(target, "/opt/codag/bin"); err != nil {
		t.Fatalf("second writeShellPathBlock: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	got := string(data)
	if strings.Count(got, pathBlockBegin) != 1 || strings.Count(got, pathBlockEnd) != 1 {
		t.Fatalf("path block not idempotent:\n%s", got)
	}
	if !strings.Contains(got, `export PATH="/opt/codag/bin:$PATH"`) {
		t.Fatalf("missing PATH export:\n%s", got)
	}
	if !strings.Contains(got, "export EXISTING=1") {
		t.Fatalf("existing shell config was not preserved:\n%s", got)
	}
}

func TestWriteShellPathBlockReplacesOldInstallDir(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".profile")
	input := pathBlockBegin + "\n" +
		`export PATH="/old/codag/bin:$PATH"` + "\n" +
		pathBlockEnd + "\n"
	if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	if err := writeShellPathBlock(shellPathTarget{Path: path, Syntax: "sh"}, "/new/codag/bin"); err != nil {
		t.Fatalf("writeShellPathBlock: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	got := string(data)
	if strings.Contains(got, "/old/codag/bin") {
		t.Fatalf("old path block was not replaced:\n%s", got)
	}
	if !strings.Contains(got, `export PATH="/new/codag/bin:$PATH"`) {
		t.Fatalf("new path block missing:\n%s", got)
	}
}

func TestRenderFishPathBlock(t *testing.T) {
	got := renderShellPathBlock("fish", `/Applications/Codag "Beta"/bin`)
	if !strings.Contains(got, `fish_add_path -g "/Applications/Codag \"Beta\"/bin"`) {
		t.Fatalf("unexpected fish block:\n%s", got)
	}
}
