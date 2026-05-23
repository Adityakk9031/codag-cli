package sources

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

const fileSourceMaxLineLen = 256 * 1024

// filesSource warms the cache from local log files. The user opts in by
// setting CODAG_ONBOARD_FILES to a colon-separated list of paths (e.g.
// "test4.log:/var/log/api.log"). This is the credential-free path:
// useful for sandboxed setups, regression testing, and the verification
// step in the plan.
type filesSource struct{}

func (filesSource) Name() string { return "files" }

func (filesSource) Detect(_ *config.Config) (bool, string) {
	v := strings.TrimSpace(getenv("CODAG_ONBOARD_FILES"))
	if v == "" {
		return false, "set CODAG_ONBOARD_FILES=path1:path2 to warm from local files"
	}
	paths := cleanFilePaths(v)
	if len(paths) == 0 {
		return false, "set CODAG_ONBOARD_FILES=path1:path2 to warm from local files"
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			return false, fmt.Sprintf("cannot read %s: %v", p, err)
		}
	}
	return true, ""
}

func (filesSource) Fetch(ctx context.Context, _ *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	paths := cleanFilePaths(getenv("CODAG_ONBOARD_FILES"))
	if len(paths) == 0 {
		return nil, fmt.Errorf("no file paths configured")
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			return nil, fmt.Errorf("read %s: %w", p, err)
		}
	}
	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		for _, p := range paths {
			f, err := os.Open(p) // #nosec G304 -- files source only reads paths explicitly provided by the user.
			if err != nil {
				logFetchErr("files", err)
				continue
			}
			scanner := bufio.NewScanner(f)
			scanner.Buffer(make([]byte, fileSourceMaxLineLen), fileSourceMaxLineLen)
			for scanner.Scan() {
				line := strings.TrimRight(scanner.Text(), "\r\n")
				if line == "" {
					continue
				}
				select {
				case out <- line:
					emitted++
				case <-ctx.Done():
					_ = f.Close()
					return
				}
				if opts.MaxLines > 0 && emitted >= opts.MaxLines {
					_ = f.Close()
					return
				}
			}
			if err := scanner.Err(); err != nil {
				logFetchErr("files/"+p, err)
			}
			_ = f.Close()
		}
	}()
	return out, nil
}

func cleanFilePaths(raw string) []string {
	var out []string
	for _, p := range strings.Split(strings.TrimSpace(raw), ":") {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func init() { onboard.Register(filesSource{}) }
