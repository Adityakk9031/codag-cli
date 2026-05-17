package sources

import (
	"context"
	"fmt"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

// datadogSource pages through the Datadog v2 logs search API. Auth is
// read from cfg.Providers["datadog"] (collected during `codag setup`):
//   - DD-API-KEY ← APIKey
//   - DD-APPLICATION-KEY ← AppKey
//
// Site defaults to datadoghq.com; override via DD_SITE env (e.g.
// "datadoghq.eu", "us3.datadoghq.com").
type datadogSource struct{}

func (datadogSource) Name() string { return "datadog" }

func (datadogSource) Detect(cfg *config.Config) (bool, string) {
	pa := cfg.Providers["datadog"]
	if pa.APIKey == "" || pa.AppKey == "" {
		return false, "datadog API + Application keys not set: run `codag setup` and add them"
	}
	return true, ""
}

const datadogPageSize = 1000

type ddSearchResp struct {
	Data []struct {
		Attributes struct {
			Message   string `json:"message"`
			Service   string `json:"service"`
			Status    string `json:"status"`
			Timestamp string `json:"timestamp"`
		} `json:"attributes"`
	} `json:"data"`
	Meta struct {
		Page struct {
			After string `json:"after"`
		} `json:"page"`
	} `json:"meta"`
}

func (datadogSource) Fetch(ctx context.Context, cfg *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	pa := cfg.Providers["datadog"]
	site := strings.TrimSpace(getenv("DD_SITE"))
	if site == "" {
		site = "datadoghq.com"
	}
	endpoint := fmt.Sprintf("https://api.%s/api/v2/logs/events/search", site)
	headers := map[string]string{
		"DD-API-KEY":         pa.APIKey,
		"DD-APPLICATION-KEY": pa.AppKey,
	}
	from := fmt.Sprintf("now-%s", formatSince(opts.Since))

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		cursor := ""
		for {
			if opts.MaxLines > 0 && emitted >= opts.MaxLines {
				return
			}
			body := map[string]any{
				"filter": map[string]any{
					"from":  from,
					"to":    "now",
					"query": "*",
				},
				"page": map[string]any{
					"limit": datadogPageSize,
				},
				"sort": "-timestamp",
			}
			if cursor != "" {
				body["page"].(map[string]any)["cursor"] = cursor
			}
			var resp ddSearchResp
			if err := restPost(ctx, endpoint, headers, body, &resp); err != nil {
				logFetchErr("datadog", err)
				return
			}
			if len(resp.Data) == 0 {
				return
			}
			for _, d := range resp.Data {
				msg := d.Attributes.Message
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
			if resp.Meta.Page.After == "" {
				return
			}
			cursor = resp.Meta.Page.After
		}
	}()
	return out, nil
}

func init() { onboard.Register(datadogSource{}) }
