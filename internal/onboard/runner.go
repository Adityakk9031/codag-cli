package onboard

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
	"github.com/codag-megalith/codag-cli/internal/config"
)

// Runner orchestrates the bulk warm. It fetches from each Source in
// parallel (capped concurrency) and POSTs batches of lines to
// /v1/onboard/warm. Per-source results land in Stats; the caller decides
// how to render them.
type Runner struct {
	Client    *api.Client
	BatchSize int                                                    // how many lines per POST (default 1000)
	Workers   int                                                    // parallel sources (default 3)
	OnBatch   func(source string, batch int, resp *api.WarmResponse) // optional progress callback
	// SampleSize controls how many lines per source we capture for the
	// post-warm replay that produces the "realized next-incident hit
	// rate". 0 disables the replay (default 100). Replay runs through
	// /v1/compact (read-only cache-hit measurement).
	SampleSize int
}

// NewRunner returns a Runner with the plan's recommended defaults.
func NewRunner(client *api.Client) *Runner {
	return &Runner{
		Client:     client,
		BatchSize:  1000,
		Workers:    3,
		SampleSize: 100,
	}
}

// Run executes onboarding for the given sources. Returns an aggregate
// Stats and the first error encountered (subsequent errors are recorded
// per-source in Stats but don't abort the whole run — partial successes
// still warm what they got).
func (r *Runner) Run(ctx context.Context, cfg *config.Config, sources []Source, opts FetchOpts) (*Stats, error) {
	if r.BatchSize <= 0 {
		r.BatchSize = 1000
	}
	if r.Workers <= 0 {
		r.Workers = 3
	}

	stats := NewStats()
	sem := make(chan struct{}, r.Workers)
	var wg sync.WaitGroup
	var firstErr error
	var firstErrMu sync.Mutex

	for _, s := range sources {
		s := s
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			err := r.runOne(ctx, cfg, s, opts, stats)
			if err != nil {
				firstErrMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				firstErrMu.Unlock()
			}
		}()
	}
	wg.Wait()

	// All warming done — replay each source's captured sample through
	// /v1/compact to measure the realized next-incident cache hit rate.
	r.replaySamples(ctx, stats)

	// Record successful onboarding timestamps so re-runs can default
	// --since to the delta. Only update for sources that processed
	// something AND finished without a fatal error.
	now := time.Now().Unix()
	var updated []string
	for name, ss := range stats.bySource {
		if ss.LinesProcessed == 0 || ss.Err != nil {
			continue
		}
		updated = append(updated, name)
	}

	if len(updated) > 0 {
		_ = config.Modify(func(cfg *config.Config) error {
			if cfg.Providers == nil {
				cfg.Providers = map[string]config.ProviderAuth{}
			}
			for _, name := range updated {
				pa, ok := cfg.Providers[name]
				if !ok {
					pa = config.ProviderAuth{}
				}
				pa.LastOnboardedAt = now
				cfg.Providers[name] = pa
			}
			return nil
		})
	}
	return stats, firstErr
}

// runOne handles a single source: fetch → batch → POST. Captures the
// first SampleSize lines into stats so we can replay them through
// /v1/compact after warm completes (gives the user an honest "next
// incident cache hit rate" instead of the warm-time hit rate, which is
// dominated by cold misses).
func (r *Runner) runOne(ctx context.Context, cfg *config.Config, s Source, opts FetchOpts, stats *Stats) error {
	t0 := time.Now()
	lines, err := s.Fetch(ctx, cfg, opts)
	if err != nil {
		stats.Add(s.Name(), SourceStats{Err: fmt.Errorf("fetch start: %w", err)})
		return err
	}

	batch := make([]string, 0, r.BatchSize)
	batchN := 0
	sample := make([]string, 0, r.SampleSize)
	emitted := 0

	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		batchN++
		req := api.WarmRequest{Lines: batch, Source: s.Name()}
		resp, err := r.Client.WarmCache(ctx, req)
		if err != nil {
			// Quota exceeded is a clean stop signal — record it as a
			// distinct stats row (not "warm batch N failed") so the user
			// sees "daily quota hit; re-run tomorrow or raise the cap"
			// instead of a generic HTTP error string.
			if errors.Is(err, api.ErrQuotaExceeded) {
				stats.Add(s.Name(), SourceStats{Err: fmt.Errorf("daily warm quota exceeded — re-run tomorrow or raise ONBOARD_MAX_MB_PER_DAY")})
				return err
			}
			stats.Add(s.Name(), SourceStats{Err: fmt.Errorf("warm batch %d: %w", batchN, err)})
			return err
		}
		stats.Add(s.Name(), SourceStats{
			LinesProcessed: resp.LinesProcessed,
			TemplatesAdded: resp.TemplatesAdded,
			LLMCalls:       resp.LLMCalls,
			CacheHits:      resp.CacheHits,
			Batches:        1,
		})
		if r.OnBatch != nil {
			r.OnBatch(s.Name(), batchN, resp)
		}
		batch = batch[:0]
		return nil
	}

	for line := range lines {
		if opts.ScrubPII {
			line = Scrub(line)
		}
		emitted++
		if r.SampleSize > 0 && len(sample) < r.SampleSize {
			sample = append(sample, line)
		}
		batch = append(batch, line)
		if len(batch) >= r.BatchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if emitted == 0 {
		noLinesErr := fmt.Errorf("no log lines emitted; run the source command by itself to confirm it has recent logs, or widen --since")
		stats.Add(s.Name(), SourceStats{Duration: time.Since(t0), Err: noLinesErr})
		return noLinesErr
	}

	// Persist the sample so the post-warm replay can compute the realized
	// next-incident hit rate. Stored only — replay happens in Run() after
	// every source has flushed so all templates are in the cache.
	stats.SetSample(s.Name(), sample)
	stats.Add(s.Name(), SourceStats{Duration: time.Since(t0)})
	return nil
}

// replaySamples re-compacts each source's captured sample through
// /v1/compact to compute the post-warm cache hit rate. The compact
// templater pass reports cache_hits without mutating the cache, so this is a
// read-only measurement. Best-effort — failures don't abort the run.
// (Previously used /v1/parse, which is now an admin-only endpoint.)
func (r *Runner) replaySamples(ctx context.Context, stats *Stats) {
	if r.SampleSize <= 0 {
		return
	}
	for source, sample := range stats.AllSamples() {
		if len(sample) == 0 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		default:
		}
		records := make([]api.LineRecord, len(sample))
		for i, line := range sample {
			records[i] = api.LineRecord{LineID: i, Message: line}
		}
		resp, err := r.Client.Compact(ctx, api.CapsuleRequest{Lines: records})
		if err != nil {
			continue
		}
		stats.SetReplay(source, resp.Stats.CacheHits, len(sample))
	}
}

// Plan computes per-source pre-flight info. Cheap (no actual fetching).
func PlanFor(sources []Source, cfg *config.Config, opts FetchOpts) []Plan {
	out := make([]Plan, 0, len(sources))
	for _, s := range sources {
		ok, hint := s.Detect(cfg)
		llm, usd := EstimateCost(opts.MaxLines)
		out = append(out, Plan{
			Source:      s.Name(),
			Available:   ok,
			Hint:        hint,
			EstLines:    opts.MaxLines,
			EstLLMCalls: llm,
			EstUSD:      usd,
		})
	}
	return out
}

// AvailableSources filters to those that Detect()-ed successfully.
func AvailableSources(cfg *config.Config) []Source {
	var out []Source
	for _, s := range All() {
		if ok, _ := s.Detect(cfg); ok {
			out = append(out, s)
		}
	}
	return out
}
