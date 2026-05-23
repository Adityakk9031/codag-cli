package setup

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	pathBlockBegin = "# >>> codag PATH >>>"
	pathBlockEnd   = "# <<< codag PATH <<<"
)

type shellPathTarget struct {
	Path   string
	Syntax string
}

func ensureExecutableOnPath(opts Options) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(exe)
	if dir == "." || dir == string(filepath.Separator) {
		return
	}
	if pathResolvesTo(exe) {
		return
	}
	target, ok := shellPathTargetForEnv()
	if !ok {
		fmt.Printf("  %s PATH: add %s to your shell PATH.\n", yellow("!"), dir)
		return
	}
	if opts.PrintOnly {
		fmt.Printf("  [dry-run] would add %s to PATH in %s\n", dir, displayHome(target.Path))
		return
	}
	if err := writeShellPathBlock(target, dir); err != nil {
		fmt.Printf("  %s PATH: could not update %s: %v\n", yellow("!"), displayHome(target.Path), err)
		return
	}
	fmt.Printf("  %s added %s to PATH in %s\n", green("✓"), dir, displayHome(target.Path))
	fmt.Println(dim("    Restart your shell after setup if `codag` is not available immediately."))
}

func pathResolvesTo(exe string) bool {
	path, err := exec.LookPath("codag")
	if err != nil {
		return false
	}
	return samePath(path, exe)
}

func samePath(a, b string) bool {
	aa, errA := filepath.EvalSymlinks(a)
	if errA != nil {
		aa = a
	}
	bb, errB := filepath.EvalSymlinks(b)
	if errB != nil {
		bb = b
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}

func shellPathTargetForEnv() (shellPathTarget, bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return shellPathTarget{}, false
	}
	shellName := filepath.Base(os.Getenv("SHELL"))
	switch shellName {
	case "zsh":
		return shellPathTarget{Path: filepath.Join(home, ".zshrc"), Syntax: "sh"}, true
	case "bash":
		profile := filepath.Join(home, ".bash_profile")
		if _, err := os.Stat(profile); err == nil {
			return shellPathTarget{Path: profile, Syntax: "sh"}, true
		}
		return shellPathTarget{Path: filepath.Join(home, ".bashrc"), Syntax: "sh"}, true
	case "fish":
		return shellPathTarget{Path: filepath.Join(home, ".config", "fish", "config.fish"), Syntax: "fish"}, true
	default:
		if runtime.GOOS == "windows" {
			return shellPathTarget{}, false
		}
		return shellPathTarget{Path: filepath.Join(home, ".profile"), Syntax: "sh"}, true
	}
}

func writeShellPathBlock(target shellPathTarget, dir string) error {
	if err := os.MkdirAll(filepath.Dir(target.Path), 0o700); err != nil {
		return err
	}
	var existing string
	if data, err := os.ReadFile(target.Path); err == nil { // #nosec G304 -- setup only edits the user's shell startup file.
		existing = string(data)
	} else if !os.IsNotExist(err) {
		return err
	}

	base, err := removeShellPathBlock(existing)
	if err != nil {
		return err
	}
	base = strings.TrimRight(base, "\n")
	if base != "" {
		base += "\n\n"
	}
	base += renderShellPathBlock(target.Syntax, dir)
	return os.WriteFile(target.Path, []byte(base), 0o600)
}

func removeShellPathBlock(existing string) (string, error) {
	var out []string
	skip := false
	scanner := bufio.NewScanner(strings.NewReader(existing))
	for scanner.Scan() {
		line := scanner.Text()
		switch line {
		case pathBlockBegin:
			skip = true
			continue
		case pathBlockEnd:
			skip = false
			continue
		}
		if !skip {
			out = append(out, line)
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return strings.Join(out, "\n"), nil
}

func renderShellPathBlock(syntax, dir string) string {
	escaped := escapeDoubleQuoted(dir)
	if syntax == "fish" {
		return fmt.Sprintf("%s\nfish_add_path -g \"%s\"\n%s\n", pathBlockBegin, escaped, pathBlockEnd)
	}
	return fmt.Sprintf("%s\nexport PATH=\"%s:$PATH\"\n%s\n", pathBlockBegin, escaped, pathBlockEnd)
}

func escapeDoubleQuoted(s string) string {
	replacer := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		`$`, `\$`,
		"`", "\\`",
	)
	return replacer.Replace(s)
}

func displayHome(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if path == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(path, prefix) {
		return "~/" + strings.TrimPrefix(path, prefix)
	}
	return path
}
