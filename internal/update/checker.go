package update

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultReleaseURL = "https://api.github.com/repos/codag-megalith/codag-cli/releases/latest"
	InstallCommand    = "curl -fsSL https://codag.ai/install.sh | sh"
)

type Checker struct {
	ReleaseURL string
	HTTP       *http.Client
}

type Info struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	URL       string `json:"url,omitempty"`
	Available bool   `json:"available"`
}

func New(timeout time.Duration) Checker {
	return Checker{
		ReleaseURL: DefaultReleaseURL,
		HTTP:       &http.Client{Timeout: timeout},
	}
}

func (c Checker) Check(current string) (*Info, error) {
	if c.ReleaseURL == "" {
		c.ReleaseURL = DefaultReleaseURL
	}
	if c.HTTP == nil {
		c.HTTP = &http.Client{Timeout: 10 * time.Second}
	}

	req, err := http.NewRequest(http.MethodGet, c.ReleaseURL, nil)
	if err != nil {
		return nil, fmt.Errorf("new release request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "codag-cli")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	// Unauthenticated GitHub requests are capped at 60/hr per IP; a token
	// raises that to 5000/hr. Mirror install.sh, which already honors
	// GITHUB_TOKEN. Host-guarded so a repointed ReleaseURL (tests, mirrors)
	// never receives the token.
	if tok := githubToken(); tok != "" && req.URL.Host == "api.github.com" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("check latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, releaseStatusError(resp)
	}

	var release struct {
		TagName string `json:"tag_name"`
		HTMLURL string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, fmt.Errorf("parse latest release: %w", err)
	}
	latest := NormalizeVersion(release.TagName)
	if latest == "" {
		return nil, fmt.Errorf("latest release has no tag_name")
	}
	current = NormalizeVersion(current)

	return &Info{
		Current:   current,
		Latest:    latest,
		URL:       release.HTMLURL,
		Available: CompareVersions(latest, current) > 0,
	}, nil
}

// githubToken returns a GitHub PAT from the environment, if present. Checks
// GITHUB_TOKEN first (what install.sh uses), then GH_TOKEN (the gh CLI's var).
func githubToken() string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return ""
}

// releaseStatusError turns a non-2xx GitHub response into an actionable error.
// The common case is a 403 from the unauthenticated rate limit, which the raw
// "github returned 403" message gives no way to diagnose or fix.
func releaseStatusError(resp *http.Response) error {
	// Rate limiting surfaces as 403 (legacy) or 429 with X-RateLimit-Remaining: 0.
	rateLimited := (resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests) &&
		resp.Header.Get("X-RateLimit-Remaining") == "0"
	if rateLimited {
		hint := "retry later, or set GITHUB_TOKEN to raise the limit (60→5000/hr)"
		if reset := formatResetTime(resp.Header.Get("X-RateLimit-Reset")); reset != "" {
			return fmt.Errorf("check latest release: GitHub API rate limit exceeded (resets at %s); %s", reset, hint)
		}
		return fmt.Errorf("check latest release: GitHub API rate limit exceeded; %s", hint)
	}
	if resp.StatusCode == http.StatusNotFound {
		return fmt.Errorf("check latest release: no published releases found yet; install manually with: %s", InstallCommand)
	}
	return fmt.Errorf("check latest release: github returned %d", resp.StatusCode)
}

// formatResetTime renders an X-RateLimit-Reset header (unix seconds) as a
// local clock time. Returns "" if the header is missing or unparseable.
func formatResetTime(header string) string {
	secs, err := strconv.ParseInt(strings.TrimSpace(header), 10, 64)
	if err != nil || secs <= 0 {
		return ""
	}
	return time.Unix(secs, 0).Local().Format("15:04:05 MST")
}

func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	return v
}

func CompareVersions(a, b string) int {
	av := parseVersion(a)
	bv := parseVersion(b)
	for i := 0; i < 3; i++ {
		if av.nums[i] > bv.nums[i] {
			return 1
		}
		if av.nums[i] < bv.nums[i] {
			return -1
		}
	}
	if av.pre == bv.pre {
		return 0
	}
	if av.pre == "" {
		return 1
	}
	if bv.pre == "" {
		return -1
	}
	if av.pre > bv.pre {
		return 1
	}
	if av.pre < bv.pre {
		return -1
	}
	return 0
}

type parsedVersion struct {
	nums [3]int
	pre  string
}

func parseVersion(v string) parsedVersion {
	v = NormalizeVersion(v)
	var out parsedVersion
	if i := strings.IndexByte(v, '-'); i >= 0 {
		out.pre = v[i+1:]
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			continue
		}
		out.nums[i] = n
	}
	return out
}
