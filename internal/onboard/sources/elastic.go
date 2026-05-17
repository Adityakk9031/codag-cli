package sources

import (
	"context"
	"fmt"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

// elasticSource pages through Elasticsearch via the _search API. Auth via
// cfg.Providers["elastic"]:
//   - APIKey ← Elasticsearch API key (Authorization: ApiKey <base64>)
//   - Host   ← e.g. "https://es.example.com:9200"
//
// Index pattern read from CODAG_ELASTIC_INDEX (defaults to "logs-*").
// Message field read from CODAG_ELASTIC_MESSAGE_FIELD (defaults to
// "message" — works for the common ECS log shape).
type elasticSource struct{}

func (elasticSource) Name() string { return "elastic" }

func (elasticSource) Detect(cfg *config.Config) (bool, string) {
	pa := cfg.Providers["elastic"]
	if pa.APIKey == "" || pa.Host == "" {
		return false, "elastic API key + host not set: run `codag setup`"
	}
	return true, ""
}

func (elasticSource) Fetch(ctx context.Context, cfg *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	pa := cfg.Providers["elastic"]
	host := strings.TrimRight(pa.Host, "/")
	index := strings.TrimSpace(getenv("CODAG_ELASTIC_INDEX"))
	if index == "" {
		index = "logs-*"
	}
	field := strings.TrimSpace(getenv("CODAG_ELASTIC_MESSAGE_FIELD"))
	if field == "" {
		field = "message"
	}
	headers := map[string]string{"Authorization": "ApiKey " + pa.APIKey}

	hours := int(opts.Since.Hours())
	if hours <= 0 {
		hours = 1
	}
	pageSize := 1000
	if pageSize > opts.MaxLines && opts.MaxLines > 0 {
		pageSize = opts.MaxLines
	}

	out := make(chan string, 256)
	go func() {
		defer close(out)
		var searchAfter []any
		emitted := 0
		for {
			if opts.MaxLines > 0 && emitted >= opts.MaxLines {
				return
			}
			body := map[string]any{
				"size": pageSize,
				// Sort on @timestamp + _id: search_after needs a tie-breaker
				// or docs at the same timestamp can be skipped/duplicated
				// across pages (Elastic docs warn about this explicitly).
				"sort": []any{
					map[string]any{"@timestamp": "asc"},
					map[string]any{"_id": "asc"},
				},
				"_source": []string{field},
				"query": map[string]any{
					"range": map[string]any{
						"@timestamp": map[string]any{
							"gte": fmt.Sprintf("now-%dh", hours),
						},
					},
				},
			}
			if searchAfter != nil {
				body["search_after"] = searchAfter
			}
			endpoint := fmt.Sprintf("%s/%s/_search", host, index)
			var resp struct {
				Hits struct {
					Hits []struct {
						Source map[string]any `json:"_source"`
						Sort   []any          `json:"sort"`
					} `json:"hits"`
				} `json:"hits"`
			}
			if err := restPost(ctx, endpoint, headers, body, &resp); err != nil {
				logFetchErr("elastic", err)
				return
			}
			if len(resp.Hits.Hits) == 0 {
				return
			}
			for _, h := range resp.Hits.Hits {
				msg, _ := h.Source[field].(string)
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
			last := resp.Hits.Hits[len(resp.Hits.Hits)-1]
			if len(last.Sort) == 0 {
				return
			}
			searchAfter = last.Sort
		}
	}()
	return out, nil
}

func init() { onboard.Register(elasticSource{}) }
