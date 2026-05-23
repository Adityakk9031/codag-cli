package update

import (
	"encoding/json"
	"fmt"
	"net/http"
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

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("check latest release: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("check latest release: github returned %d", resp.StatusCode)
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
