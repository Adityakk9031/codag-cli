package sources

import (
	"context"
	"fmt"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

// newrelicSource queries the New Relic NerdGraph API with NRQL. Auth via
// cfg.Providers["newrelic"]:
//   - APIKey ← user API key (Api-Key header)
//   - Org    ← account ID (NRQL is account-scoped)
//
// Region: defaults to US (api.newrelic.com); EU users override via
// NEW_RELIC_REGION=EU which switches to api.eu.newrelic.com.
type newrelicSource struct{}

func (newrelicSource) Name() string { return "newrelic" }

func (newrelicSource) Detect(cfg *config.Config) (bool, string) {
	pa := cfg.Providers["newrelic"]
	if pa.APIKey == "" || pa.Org == "" {
		return false, "newrelic user key + account ID not set: run `codag setup`"
	}
	if !isDecimalID(pa.Org) {
		return false, "newrelic account ID must be numeric"
	}
	return true, ""
}

const newrelicGraphQLUS = "https://api.newrelic.com/graphql"
const newrelicGraphQLEU = "https://api.eu.newrelic.com/graphql"

type nrgqlResp struct {
	Data struct {
		Actor struct {
			Account struct {
				NRQL struct {
					Results []map[string]any `json:"results"`
				} `json:"nrql"`
			} `json:"account"`
		} `json:"actor"`
	} `json:"data"`
}

func (newrelicSource) Fetch(ctx context.Context, cfg *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	pa := cfg.Providers["newrelic"]
	if !isDecimalID(pa.Org) {
		return nil, fmt.Errorf("newrelic account ID must be numeric")
	}
	endpoint := newrelicGraphQLUS
	if strings.EqualFold(getenv("NEW_RELIC_REGION"), "EU") {
		endpoint = newrelicGraphQLEU
	}
	headers := map[string]string{"Api-Key": pa.APIKey}

	hours := int(opts.Since.Hours())
	if hours <= 0 {
		hours = 1
	}
	limit := boundedLimit(opts.MaxLines, 5000, 5000) // NRQL hard cap
	nrql := fmt.Sprintf("SELECT message FROM Log SINCE %d hours ago LIMIT %d", hours, limit)
	gql := fmt.Sprintf(`{ actor { account(id: %s) { nrql(query: %q) { results } } } }`, pa.Org, nrql)

	body := map[string]any{"query": gql}
	var resp nrgqlResp
	if err := restPost(ctx, endpoint, headers, body, &resp); err != nil {
		return nil, fmt.Errorf("nerdgraph: %w", err)
	}

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		for _, r := range resp.Data.Actor.Account.NRQL.Results {
			msg, _ := r["message"].(string)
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

func init() { onboard.Register(newrelicSource{}) }
