package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxRESTResponseBody = 64 << 20

// httpClient is shared across REST adapters. 60s is generous for a
// paged Datadog/Sentry call but bounds a stuck connection.
var httpClient = &http.Client{Timeout: 60 * time.Second}

// restGet performs a GET with optional headers and decodes the JSON body
// into out. Surfaces non-2xx as an error containing the response body
// (truncated) for easier debugging.
func restGet(ctx context.Context, url string, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return doDecode(req, out)
}

// restPost posts a JSON body with optional headers.
func restPost(ctx context.Context, url string, headers map[string]string, body any, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return doDecode(req, out)
}

// newFormRequest builds an x-www-form-urlencoded POST. Splunk + a few
// other vendors expect form data rather than JSON.
func newFormRequest(ctx context.Context, endpoint string, headers map[string]string, form url.Values) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return req, nil
}

func doDecode(req *http.Request, out any) error {
	resp, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := readLimited(resp.Body, maxRESTResponseBody)
	if err != nil {
		return fmt.Errorf("%s %s: read response: %w", req.Method, req.URL.Path, err)
	}
	if resp.StatusCode/100 != 2 {
		short := body
		if len(short) > 400 {
			short = short[:400]
		}
		return fmt.Errorf("%s %s: %d %s", req.Method, req.URL.Path, resp.StatusCode, string(short))
	}
	if out != nil {
		return json.Unmarshal(body, out)
	}
	return nil
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return body[:limit], fmt.Errorf("body exceeds %d bytes", limit)
	}
	return body, nil
}
