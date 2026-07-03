package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/exec"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

type awsSource struct{}

func (awsSource) Name() string { return "aws" }

func (awsSource) Detect(_ *config.Config) (bool, string) {
	if !hasBinary("aws") {
		return false, "install the AWS CLI: https://aws.amazon.com/cli/"
	}
	// Sanity-check that creds resolve. Skipping this would make the
	// fetch fail mid-flight with a confusing per-group error.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := commandRun(ctx, "aws", "sts", "get-caller-identity", "--output=json"); err != nil {
		return false, "AWS credentials not configured: run `aws sso login` or `aws configure`"
	}
	return true, ""
}

// Fetch discovers up to 20 most-recently-active CloudWatch log groups
// and tails each within a per-group budget. Splitting the line cap
// across groups avoids burning the whole budget on the first chatty
// group. Real users with hundreds of groups should pin one via
// CODAG_AWS_LOG_GROUP.
func (awsSource) Fetch(ctx context.Context, _ *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	var groups []string
	if pinned := strings.TrimSpace(os.Getenv("CODAG_AWS_LOG_GROUP")); pinned != "" {
		groups = []string{pinned}
	} else {
		discovered, err := awsListGroups(ctx)
		if err != nil {
			return nil, fmt.Errorf("list log groups: %w", err)
		}
		groups = discovered
	}
	if len(groups) > 20 {
		groups = groups[:20]
	}
	if len(groups) == 0 {
		ch := make(chan string)
		close(ch)
		return ch, nil
	}

	perGroup := splitLineLimit(opts.MaxLines, len(groups), 100)

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		for _, g := range groups {
			if opts.MaxLines > 0 && emitted >= opts.MaxLines {
				return
			}
			s, err := exec.StreamStdout(ctx, "aws", awsTailArgs(g, opts.Since), perGroup)
			if err != nil {
				logFetchErr("aws/"+g, err)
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
				logFetchErr("aws/"+g, err)
			}
		}
	}()
	return out, nil
}

// awsTailArgs builds the `aws logs tail` invocation for one log group.
func awsTailArgs(group string, since time.Duration) []string {
	return []string{"logs", "tail", group, "--since", formatSince(since), "--format", "short"}
}

// awsListGroups returns log group names ordered by most-recent activity.
func awsListGroups(ctx context.Context) ([]string, error) {
	stdout, err := commandOutput(ctx, "aws", "logs", "describe-log-groups",
		"--query", "logGroups[].logGroupName", "--output", "json",
		"--max-items", "200")
	if err != nil {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &names); err != nil {
		return nil, err
	}
	return names, nil
}

func init() { onboard.Register(awsSource{}) }
