package sources

import (
	"context"
	"fmt"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

// axiomSource queries Axiom via the APL endpoint. Auth via
// cfg.Providers["axiom"].APIKey (Bearer token). Dataset name comes from
// the ProviderAuth.Org field (Axiom's setup-time prompt mapped it to
// "Org ID" but it's actually the dataset name in the APL world; users
// can also override per-run via CODAG_AXIOM_DATASET).
type axiomSource struct{}

func (axiomSource) Name() string { return "axiom" }

func (axiomSource) Detect(cfg *config.Config) (bool, string) {
	pa := cfg.Providers["axiom"]
	if pa.APIKey == "" {
		return false, "axiom API token not set: run `codag setup`"
	}
	if axiomDataset(cfg) == "" {
		return false, "set CODAG_AXIOM_DATASET (or providers.axiom.org) to the dataset name"
	}
	return true, ""
}

func axiomDataset(cfg *config.Config) string {
	if v := strings.TrimSpace(getenv("CODAG_AXIOM_DATASET")); v != "" {
		return v
	}
	return strings.TrimSpace(cfg.Providers["axiom"].Org)
}

const axiomAPL = "https://api.axiom.co/v1/datasets/_apl?format=tabular"

func (axiomSource) Fetch(ctx context.Context, cfg *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	pa := cfg.Providers["axiom"]
	dataset := axiomDataset(cfg)
	headers := map[string]string{"Authorization": "Bearer " + pa.APIKey}

	hours := int(opts.Since.Hours())
	if hours <= 0 {
		hours = 1
	}
	limit := boundedLimit(opts.MaxLines, 10_000, 10_000)
	apl := fmt.Sprintf("['%s'] | where _time > ago(%dh) | project message | limit %d",
		escapeSingleQuoted(dataset), hours, limit)
	body := map[string]any{"apl": apl}

	var resp struct {
		Tables []struct {
			Columns [][]any `json:"columns"`
		} `json:"tables"`
	}
	if err := restPost(ctx, axiomAPL, headers, body, &resp); err != nil {
		return nil, fmt.Errorf("apl query: %w", err)
	}

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		// Tabular response: columns[0] is the message column we projected.
		for _, t := range resp.Tables {
			if len(t.Columns) == 0 {
				continue
			}
			for _, v := range t.Columns[0] {
				msg, _ := v.(string)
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
		}
	}()
	return out, nil
}

func init() { onboard.Register(axiomSource{}) }
