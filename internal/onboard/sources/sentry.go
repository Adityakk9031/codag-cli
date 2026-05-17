package sources

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/codag-megalith/codag-cli/internal/config"
	"github.com/codag-megalith/codag-cli/internal/onboard"
)

// sentrySource pages through the Sentry org-events API. Auth via
// cfg.Providers["sentry"]:
//   - Authorization: Bearer <auth_token>  ← AuthToken
//   - org slug ← Org
//
// Each event's `message` becomes a line; we don't expand the breadcrumb
// trail in v1 (templating those would over-match on per-event noise).
type sentrySource struct{}

func (sentrySource) Name() string { return "sentry" }

func (sentrySource) Detect(cfg *config.Config) (bool, string) {
	pa := cfg.Providers["sentry"]
	if pa.AuthToken == "" || pa.Org == "" {
		return false, "sentry auth_token + org slug not set: run `codag setup`"
	}
	return true, ""
}

const sentryPageSize = 100

type sentryEvent struct {
	Message  string `json:"message"`
	Title    string `json:"title"`
	Culprit  string `json:"culprit"`
	Platform string `json:"platform"`
}

func (sentrySource) Fetch(ctx context.Context, cfg *config.Config, opts onboard.FetchOpts) (<-chan string, error) {
	pa := cfg.Providers["sentry"]
	host := strings.TrimSpace(getenv("SENTRY_HOST"))
	if host == "" {
		host = "https://sentry.io"
	}
	statsPeriod := formatSince(opts.Since)
	q := url.Values{}
	q.Set("statsPeriod", statsPeriod)
	q.Set("limit", fmt.Sprintf("%d", sentryPageSize))
	endpoint := fmt.Sprintf("%s/api/0/organizations/%s/events/?%s",
		host, url.PathEscape(pa.Org), q.Encode())

	headers := map[string]string{"Authorization": "Bearer " + pa.AuthToken}

	out := make(chan string, 256)
	go func() {
		defer close(out)
		emitted := 0
		next := endpoint
		for next != "" {
			if opts.MaxLines > 0 && emitted >= opts.MaxLines {
				return
			}
			var page []sentryEvent
			if err := restGet(ctx, next, headers, &page); err != nil {
				logFetchErr("sentry", err)
				return
			}
			if len(page) == 0 {
				return
			}
			for _, e := range page {
				line := pickSentryLine(e)
				if line == "" {
					continue
				}
				select {
				case out <- line:
					emitted++
				case <-ctx.Done():
					return
				}
				if opts.MaxLines > 0 && emitted >= opts.MaxLines {
					return
				}
			}
			// Sentry returns a Link header for cursor pagination. We
			// don't parse it in v1 — one page (100 events) is usually
			// enough for warm-up purposes; a follow-up can plug in
			// cursor handling if needed.
			next = ""
		}
	}()
	return out, nil
}

func pickSentryLine(e sentryEvent) string {
	if e.Message != "" {
		return e.Message
	}
	if e.Title != "" {
		return e.Title
	}
	return e.Culprit
}

func init() { onboard.Register(sentrySource{}) }
