package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/exec"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

type ghSource struct{}

func (ghSource) Name() string { return "gh_actions" }

func (ghSource) Detect(_ *config.Config) (bool, string) {
	if !hasBinary("gh") {
		return false, "install the GitHub CLI: https://cli.github.com/"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := commandRun(ctx, "gh", "auth", "status"); err != nil {
		return false, "gh not authenticated: run `gh auth login`"
	}
	if err := commandRun(ctx, "gh", append([]string{"repo", "view"}, ghRepoArgs()...)...); err != nil {
		return false, "run from a GitHub repo, or set CODAG_GH_REPO=owner/repo"
	}
	return true, ""
}

// Fetch grabs logs from the last 50 failed workflow runs in the current
// repo. Failed runs are the highest-signal training data — they contain
// actual error templates, not green-build noise.
func (ghSource) Fetch(ctx context.Context, _ *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	repoArgs := ghRepoArgs()
	runs, err := ghListFailedRuns(ctx, 50, repoArgs)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	if len(runs) == 0 {
		ch := make(chan string)
		close(ch)
		return ch, nil
	}
	perRun := splitLineLimit(opts.MaxLines, len(runs), 200)

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		for _, id := range runs {
			if opts.MaxLines > 0 && emitted >= opts.MaxLines {
				return
			}
			s, err := exec.StreamStdout(ctx, "gh", ghRunViewArgs(id, repoArgs), perRun)
			if err != nil {
				logFetchErr(fmt.Sprintf("gh_actions/%d", id), err)
				continue
			}
			for line := range s.Lines {
				select {
				case out <- line:
					emitted++
				case <-ctx.Done():
					return
				}
				if opts.MaxLines > 0 && emitted >= opts.MaxLines {
					return
				}
			}
			if err := s.Wait(); err != nil {
				logFetchErr(fmt.Sprintf("gh_actions/%d", id), err)
			}
		}
	}()
	return out, nil
}

// ghRunViewArgs builds the `gh run view` invocation for one failed run.
func ghRunViewArgs(id int64, repoArgs []string) []string {
	return append([]string{"run", "view", fmt.Sprintf("%d", id), "--log-failed"}, repoArgs...)
}

func ghListFailedRuns(ctx context.Context, limit int, repoArgs []string) ([]int64, error) {
	args := []string{"run", "list",
		"--status", "failure",
		"--limit", fmt.Sprintf("%d", limit),
		"--json", "databaseId"}
	args = append(args, repoArgs...)
	stdout, err := commandOutput(ctx, "gh", args...)
	if err != nil {
		return nil, err
	}
	var entries []struct {
		DatabaseID int64 `json:"databaseId"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &entries); err != nil {
		return nil, err
	}
	out := make([]int64, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.DatabaseID)
	}
	return out, nil
}

func ghRepoArgs() []string {
	repo := strings.TrimSpace(getenv("CODAG_GH_REPO"))
	if repo == "" {
		repo = strings.TrimSpace(getenv("GH_REPO"))
	}
	if repo == "" {
		return nil
	}
	return []string{"--repo", repo}
}

func init() { onboard.Register(ghSource{}) }
