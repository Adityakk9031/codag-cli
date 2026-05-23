package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

// splunkSource runs a search job against Splunk and streams the _raw
// field of each result. Auth via cfg.Providers["splunk"]:
//   - AuthToken ← Splunk REST API token (Bearer)
//   - Host      ← e.g. "https://prd-foo.splunkcloud.com:8089"
//
// Splunk's search is job-based: POST /services/search/jobs returns a
// SID, which we poll until done, then fetch /results. We use one-shot
// `exec_mode=oneshot` to skip the polling step where possible (returns
// results inline).
type splunkSource struct{}

func (splunkSource) Name() string { return "splunk" }

func (splunkSource) Detect(cfg *config.Config) (bool, string) {
	pa := cfg.Providers["splunk"]
	if pa.AuthToken == "" || pa.Host == "" {
		return false, "splunk auth_token + host not set: run `codag setup`"
	}
	return true, ""
}

func (splunkSource) Fetch(ctx context.Context, cfg *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	pa := cfg.Providers["splunk"]
	host := strings.TrimRight(pa.Host, "/")
	headers := map[string]string{
		"Authorization": "Bearer " + pa.AuthToken,
		"Content-Type":  "application/x-www-form-urlencoded",
	}

	hours := int(opts.Since.Hours())
	if hours <= 0 {
		hours = 1
	}
	limit := boundedLimit(opts.MaxLines, 50_000, 50_000)
	search := fmt.Sprintf("search * earliest=-%dh | head %d", hours, limit)

	form := url.Values{}
	form.Set("search", search)
	form.Set("output_mode", "json")
	form.Set("exec_mode", "oneshot")
	form.Set("count", fmt.Sprintf("%d", limit))

	endpoint := host + "/services/search/jobs"
	respBody, err := splunkPostForm(ctx, endpoint, headers, form)
	if err != nil {
		return nil, fmt.Errorf("submit search: %w", err)
	}

	var parsed struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return nil, fmt.Errorf("decode search results: %w", err)
	}

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		for _, r := range parsed.Results {
			msg, _ := r["_raw"].(string)
			msg = strings.TrimSpace(msg)
			if msg == "" {
				continue
			}
			select {
			case out <- msg:
				emitted++
			case <-ctx.Done():
				return
			}
			if opts.MaxLines > 0 && emitted >= opts.MaxLines {
				return
			}
		}
	}()
	return out, nil
}

// splunkPostForm posts URL-encoded form data and returns the raw body.
// Pulled out because the existing restPost is JSON-only.
func splunkPostForm(ctx context.Context, endpoint string, headers map[string]string, form url.Values) ([]byte, error) {
	cli := *httpClient
	cli.Timeout = 90 * time.Second
	req, err := newFormRequest(ctx, endpoint, headers, form)
	if err != nil {
		return nil, err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := readLimited(resp.Body, maxRESTResponseBody)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode/100 != 2 {
		short := body
		if len(short) > 400 {
			short = short[:400]
		}
		return nil, fmt.Errorf("POST %s: %d %s", endpoint, resp.StatusCode, string(short))
	}
	return body, nil
}

func init() { onboard.Register(splunkSource{}) }
