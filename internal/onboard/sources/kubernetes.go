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

type k8sSource struct{}

func (k8sSource) Name() string { return "kubernetes" }

func (k8sSource) Detect(_ *config.Config) (bool, string) {
	if !hasBinary("kubectl") {
		return false, "install kubectl: https://kubernetes.io/docs/tasks/tools/"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := commandRun(ctx, "kubectl", "config", "current-context"); err != nil {
		return false, "no kubeconfig context: run `kubectl config use-context <ctx>`"
	}
	if err := commandRun(ctx, "kubectl", k8sCanListPodsArgs()...); err != nil {
		return false, "current kube context cannot list pods; check namespace/RBAC or set CODAG_K8S_NAMESPACE"
	}
	return true, ""
}

// Fetch lists pods in the current namespace (or all if CODAG_K8S_ALL_NAMESPACES=1)
// and tails each. Splits the line cap across pods. Pinning a single
// namespace via CODAG_K8S_NAMESPACE keeps onboarding scoped on
// multi-tenant clusters.
func (k8sSource) Fetch(ctx context.Context, _ *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	pods, err := k8sListPods(ctx)
	if err != nil {
		return nil, fmt.Errorf("list pods: %w", err)
	}
	if len(pods) > 30 {
		pods = pods[:30]
	}
	if len(pods) == 0 {
		ch := make(chan string)
		close(ch)
		return ch, nil
	}

	perPod := splitLineLimit(opts.MaxLines, len(pods), 100)

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		for _, p := range pods {
			if opts.MaxLines > 0 && emitted >= opts.MaxLines {
				return
			}
			s, err := exec.StreamStdout(ctx, "kubectl", k8sLogArgs(p, opts.Since), perPod)
			if err != nil {
				logFetchErr("kubernetes/"+p.ref, err)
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
				logFetchErr("kubernetes/"+p.ref, err)
			}
		}
	}()
	return out, nil
}

type podRef struct {
	ns  string
	ref string // "pod/name"
}

// k8sLogArgs builds the `kubectl logs` invocation for one pod.
func k8sLogArgs(p podRef, since time.Duration) []string {
	args := []string{"logs", p.ref, "--since=" + formatSince(since), "--all-containers=true"}
	if p.ns != "" {
		args = append(args, "-n", p.ns)
	}
	return args
}

func k8sListPods(ctx context.Context) ([]podRef, error) {
	pinned := strings.TrimSpace(getenv("CODAG_K8S_NAMESPACE"))
	args := []string{"get", "pods", "-o", "name"}
	allNamespaces := pinned == "" && getenv("CODAG_K8S_ALL_NAMESPACES") == "1"
	if pinned != "" {
		args = append(args, "-n", pinned)
	} else if allNamespaces {
		args = []string{"get", "pods", "-A", "-o", `jsonpath={range .items[*]}{.metadata.namespace}{"\t"}{.metadata.name}{"\n"}{end}`}
	}
	stdout, err := commandOutput(ctx, "kubectl", args...)
	if err != nil {
		return nil, err
	}
	var out []podRef
	for _, line := range strings.Split(string(stdout), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if allNamespaces {
			fields := strings.Fields(line)
			if len(fields) != 2 {
				continue
			}
			out = append(out, podRef{ns: fields[0], ref: "pod/" + fields[1]})
			continue
		}
		out = append(out, podRef{ns: pinned, ref: line})
	}
	return out, nil
}

func k8sCanListPodsArgs() []string {
	args := []string{"auth", "can-i", "list", "pods", "--quiet", "--request-timeout=5s"}
	pinned := strings.TrimSpace(getenv("CODAG_K8S_NAMESPACE"))
	if pinned != "" {
		return append(args, "-n", pinned)
	}
	if getenv("CODAG_K8S_ALL_NAMESPACES") == "1" {
		return append(args, "--all-namespaces")
	}
	return args
}

func init() { onboard.Register(k8sSource{}) }
