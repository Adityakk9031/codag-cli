package sources

import (
	"context"
	"fmt"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

// betterStackSource fetches recent logs from a Better Stack (Logtail)
// source via its query API. Auth via cfg.Providers["betterstack"].APIKey
// (the source token from setup).
//
// Better Stack does not expose a stable public REST API to query
// historical logs by source token alone. The supported path is via the
// Telemetry API which uses ClickHouse SQL. We use that with a basic
// SELECT message FROM <source_name> ORDER BY dt DESC LIMIT N. Source
// name comes from CODAG_BETTERSTACK_SOURCE.
type betterStackSource struct{}

func (betterStackSource) Name() string { return "betterstack" }

func (betterStackSource) Detect(cfg *config.Config) (bool, string) {
	pa := cfg.Providers["betterstack"]
	if pa.APIKey == "" {
		return false, "betterstack source token not set: run `codag setup`"
	}
	if strings.TrimSpace(getenv("CODAG_BETTERSTACK_SOURCE")) == "" {
		return false, "set CODAG_BETTERSTACK_SOURCE to the source name (table) to query"
	}
	if !isSafeIdentifier(strings.TrimSpace(getenv("CODAG_BETTERSTACK_SOURCE"))) {
		return false, "CODAG_BETTERSTACK_SOURCE must contain only letters, numbers, '.', '-', or '_'"
	}
	return true, ""
}

const betterStackTelemetry = "https://eu-nbg-2-connect.betterstackdata.com/"

func (betterStackSource) Fetch(ctx context.Context, cfg *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	pa := cfg.Providers["betterstack"]
	source := strings.TrimSpace(getenv("CODAG_BETTERSTACK_SOURCE"))
	if !isSafeIdentifier(source) {
		return nil, fmt.Errorf("unsafe Better Stack source/table name %q", source)
	}
	host := strings.TrimSpace(getenv("CODAG_BETTERSTACK_HOST"))
	if host == "" {
		host = betterStackTelemetry
	}
	headers := map[string]string{"Authorization": "Bearer " + pa.APIKey}

	hours := int(opts.Since.Hours())
	if hours <= 0 {
		hours = 1
	}
	limit := boundedLimit(opts.MaxLines, 10_000, 10_000)
	// ClickHouse SQL via the connect endpoint. Better Stack stores log
	// rows with a `message` column and a `dt` timestamp on each table.
	q := fmt.Sprintf(
		"SELECT message FROM %s WHERE dt > now() - INTERVAL %d HOUR ORDER BY dt DESC LIMIT %d FORMAT JSON",
		source, hours, limit,
	)
	body := map[string]any{"query": q}

	var resp struct {
		Data []struct {
			Message string `json:"message"`
		} `json:"data"`
	}
	if err := restPost(ctx, host, headers, body, &resp); err != nil {
		return nil, fmt.Errorf("query: %w", err)
	}

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		for _, d := range resp.Data {
			msg := strings.TrimSpace(d.Message)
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

func init() { onboard.Register(betterStackSource{}) }
