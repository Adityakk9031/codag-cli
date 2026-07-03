package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// These pin the exact provider-CLI invocations the headline MCP/onboard
// sources construct (CONTRIBUTING.md asks for command-construction tests
// on every provider source).

func TestAWSTailArgs(t *testing.T) {
	got := strings.Join(awsTailArgs("/aws/lambda/my-fn", 2*time.Hour), " ")
	want := "logs tail /aws/lambda/my-fn --since 2h --format short"
	if got != want {
		t.Fatalf("awsTailArgs = %q, want %q", got, want)
	}
}

func TestDockerLogArgs(t *testing.T) {
	got := strings.Join(dockerLogArgs("abc123", 30*time.Minute), " ")
	// sub-hour durations round up to 1h (formatSince floor)
	want := "logs --since 1h abc123"
	if got != want {
		t.Fatalf("dockerLogArgs = %q, want %q", got, want)
	}
}

func TestK8sLogArgs(t *testing.T) {
	got := strings.Join(k8sLogArgs(podRef{ref: "pod/api-0"}, 24*time.Hour), " ")
	want := "logs pod/api-0 --since=24h --all-containers=true"
	if got != want {
		t.Fatalf("k8sLogArgs (no ns) = %q, want %q", got, want)
	}

	got = strings.Join(k8sLogArgs(podRef{ns: "prod", ref: "pod/api-0"}, time.Hour), " ")
	want = "logs pod/api-0 --since=1h --all-containers=true -n prod"
	if got != want {
		t.Fatalf("k8sLogArgs (ns) = %q, want %q", got, want)
	}
}

func TestK8sCanListPodsArgs(t *testing.T) {
	t.Setenv("CODAG_K8S_NAMESPACE", "")
	t.Setenv("CODAG_K8S_ALL_NAMESPACES", "")
	got := strings.Join(k8sCanListPodsArgs(), " ")
	want := "auth can-i list pods --quiet --request-timeout=5s"
	if got != want {
		t.Fatalf("k8sCanListPodsArgs (default) = %q, want %q", got, want)
	}

	t.Setenv("CODAG_K8S_NAMESPACE", "prod")
	if got := strings.Join(k8sCanListPodsArgs(), " "); !strings.HasSuffix(got, "-n prod") {
		t.Fatalf("k8sCanListPodsArgs (pinned ns) = %q, want -n prod suffix", got)
	}

	t.Setenv("CODAG_K8S_NAMESPACE", "")
	t.Setenv("CODAG_K8S_ALL_NAMESPACES", "1")
	if got := strings.Join(k8sCanListPodsArgs(), " "); !strings.HasSuffix(got, "--all-namespaces") {
		t.Fatalf("k8sCanListPodsArgs (all ns) = %q, want --all-namespaces suffix", got)
	}
}

func TestGHRunViewArgs(t *testing.T) {
	got := strings.Join(ghRunViewArgs(12345678, nil), " ")
	want := "run view 12345678 --log-failed"
	if got != want {
		t.Fatalf("ghRunViewArgs = %q, want %q", got, want)
	}

	got = strings.Join(ghRunViewArgs(1, []string{"--repo", "acme/api"}), " ")
	want = "run view 1 --log-failed --repo acme/api"
	if got != want {
		t.Fatalf("ghRunViewArgs (repo) = %q, want %q", got, want)
	}
}

func TestGHRepoArgs(t *testing.T) {
	t.Setenv("CODAG_GH_REPO", "")
	t.Setenv("GH_REPO", "")
	if got := ghRepoArgs(); got != nil {
		t.Fatalf("ghRepoArgs (unset) = %v, want nil", got)
	}

	t.Setenv("GH_REPO", "acme/fallback")
	if got := strings.Join(ghRepoArgs(), " "); got != "--repo acme/fallback" {
		t.Fatalf("ghRepoArgs (GH_REPO) = %q", got)
	}

	t.Setenv("CODAG_GH_REPO", "acme/api")
	if got := strings.Join(ghRepoArgs(), " "); got != "--repo acme/api" {
		t.Fatalf("ghRepoArgs (CODAG_GH_REPO wins) = %q", got)
	}
}

func TestRestGetSurfacesStatusAndBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Auth"); got != "secret" {
			t.Errorf("X-Auth header = %q, want secret", got)
		}
		http.Error(w, "quota blown", http.StatusForbidden)
	}))
	defer srv.Close()

	err := restGet(context.Background(), srv.URL+"/v1/logs", map[string]string{"X-Auth": "secret"}, nil)
	if err == nil {
		t.Fatal("restGet on 403 = nil error")
	}
	for _, want := range []string{"403", "quota blown", "/v1/logs"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("restGet error %q missing %q", err, want)
		}
	}
}

func TestRestGetDecodesJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":["a","b"]}`))
	}))
	defer srv.Close()

	var out struct {
		Items []string `json:"items"`
	}
	if err := restGet(context.Background(), srv.URL, nil, &out); err != nil {
		t.Fatalf("restGet: %v", err)
	}
	if len(out.Items) != 2 || out.Items[0] != "a" {
		t.Fatalf("decoded items = %v", out.Items)
	}
}
