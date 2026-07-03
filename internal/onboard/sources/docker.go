package sources

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/exec"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

type dockerSource struct{}

func (dockerSource) Name() string { return "docker" }

func (dockerSource) Detect(_ *config.Config) (bool, string) {
	if !hasBinary("docker") {
		return false, "install Docker: https://docs.docker.com/get-docker/"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := commandRun(ctx, "docker", "info", "--format", "{{.ID}}"); err != nil {
		return false, "Docker daemon not running"
	}
	return true, ""
}

func (dockerSource) Fetch(ctx context.Context, _ *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	containers, err := dockerListContainers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list containers: %w", err)
	}
	if len(containers) > 20 {
		containers = containers[:20]
	}
	if len(containers) == 0 {
		ch := make(chan string)
		close(ch)
		return ch, nil
	}
	perCt := splitLineLimit(opts.MaxLines, len(containers), 100)

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		for _, ct := range containers {
			if opts.MaxLines > 0 && emitted >= opts.MaxLines {
				return
			}
			s, err := exec.Stream(ctx, "docker", dockerLogArgs(ct, opts.Since), perCt)
			if err != nil {
				logFetchErr("docker/"+ct, err)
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
				logFetchErr("docker/"+ct, err)
			}
		}
	}()
	return out, nil
}

// dockerLogArgs builds the `docker logs` invocation for one container.
func dockerLogArgs(container string, since time.Duration) []string {
	return []string{"logs", "--since", formatSince(since), container}
}

func dockerListContainers(ctx context.Context) ([]string, error) {
	stdout, err := commandOutput(ctx, "docker", "ps", "-a", "--format", "{{.ID}}")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, l := range strings.Split(string(stdout), "\n") {
		l = strings.TrimSpace(l)
		if l != "" {
			out = append(out, l)
		}
	}
	return out, nil
}

func init() { onboard.Register(dockerSource{}) }
