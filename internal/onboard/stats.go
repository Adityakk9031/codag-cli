package onboard

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Stats accumulates per-source warm results. Concurrent-safe.
type Stats struct {
	mu       sync.Mutex
	bySource map[string]*SourceStats
	// samples are captured during warm and replayed through /v1/compact
	// once all sources finish so we can report the realized
	// next-incident cache hit rate (warm-time hit rate is dominated by
	// cold misses and misleads the user).
	samples map[string][]string
	replay  map[string]ReplayStats
}

type SourceStats struct {
	LinesProcessed int
	TemplatesAdded int
	LLMCalls       int
	CacheHits      int
	Batches        int
	Duration       time.Duration
	Err            error
}

// ReplayStats holds the post-warm /v1/compact hit rate for a source's
// captured sample. Empty if replay was skipped or failed.
type ReplayStats struct {
	CacheHits  int
	SampleSize int
}

func NewStats() *Stats {
	return &Stats{
		bySource: map[string]*SourceStats{},
		samples:  map[string][]string{},
		replay:   map[string]ReplayStats{},
	}
}

// SetSample records the captured sample for a source. Caller is the
// runner; called once per source after its warm completes.
func (s *Stats) SetSample(source string, sample []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(sample) > 0 {
		s.samples[source] = sample
	}
}

// AllSamples returns a snapshot for the post-warm replay loop.
func (s *Stats) AllSamples() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]string, len(s.samples))
	for k, v := range s.samples {
		out[k] = v
	}
	return out
}

// SetReplay records the realized post-warm hit rate for a source.
func (s *Stats) SetReplay(source string, cacheHits, sampleSize int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.replay[source] = ReplayStats{CacheHits: cacheHits, SampleSize: sampleSize}
}

func (s *Stats) Add(source string, ss SourceStats) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, ok := s.bySource[source]
	if !ok {
		cur = &SourceStats{}
		s.bySource[source] = cur
	}
	cur.LinesProcessed += ss.LinesProcessed
	cur.TemplatesAdded += ss.TemplatesAdded
	cur.LLMCalls += ss.LLMCalls
	cur.CacheHits += ss.CacheHits
	cur.Batches += ss.Batches
	cur.Duration += ss.Duration
	if ss.Err != nil {
		cur.Err = ss.Err
	}
}

// Report renders a one-screen summary of the run for the user.
func (s *Stats) Report() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.bySource))
	for n := range s.bySource {
		names = append(names, n)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString("\nPre-warm complete.\n\n")
	b.WriteString(fmt.Sprintf("  %-12s %10s %10s %8s %8s %10s\n",
		"source", "lines", "templates", "llm", "hits", "elapsed"))
	b.WriteString(fmt.Sprintf("  %-12s %10s %10s %8s %8s %10s\n",
		"------", "-----", "---------", "---", "----", "-------"))
	var totLines, totTpl, totLLM, totHits int
	var totDur time.Duration
	for _, n := range names {
		ss := s.bySource[n]
		status := ""
		if ss.Err != nil {
			status = "  FAILED: " + ss.Err.Error()
		}
		b.WriteString(fmt.Sprintf("  %-12s %10d %10d %8d %8d %10s%s\n",
			n, ss.LinesProcessed, ss.TemplatesAdded, ss.LLMCalls, ss.CacheHits,
			ss.Duration.Round(time.Millisecond), status))
		totLines += ss.LinesProcessed
		totTpl += ss.TemplatesAdded
		totLLM += ss.LLMCalls
		totHits += ss.CacheHits
		totDur += ss.Duration
	}
	b.WriteString(fmt.Sprintf("  %-12s %10s %10s %8s %8s %10s\n",
		"------", "-----", "---------", "---", "----", "-------"))
	b.WriteString(fmt.Sprintf("  %-12s %10d %10d %8d %8d %10s\n",
		"total", totLines, totTpl, totLLM, totHits, totDur.Round(time.Millisecond)))

	if totLines > 0 {
		warmHitRate := 100.0 * float64(totHits) / float64(totLines)
		b.WriteString(fmt.Sprintf("\n  Templates added: %d. Warm-time hit rate: %.1f%% (cold misses dominate).\n",
			totTpl, warmHitRate))
	}

	// Realized next-incident hit rate, computed by replaying each
	// source's first-N captured lines through /v1/compact after every
	// warm finished. This is the number that actually predicts what
	// `codag wrap` will look like next time.
	var sampleHits, sampleTotal int
	for _, n := range names {
		if rs, ok := s.replay[n]; ok {
			sampleHits += rs.CacheHits
			sampleTotal += rs.SampleSize
		}
	}
	if sampleTotal > 0 {
		realized := 100.0 * float64(sampleHits) / float64(sampleTotal)
		b.WriteString(fmt.Sprintf("  Realized next-incident hit rate: %.1f%% (sample of %d lines, post-warm replay).\n",
			realized, sampleTotal))
		if realized >= 80 {
			b.WriteString("  → Cold start eliminated for this incident shape. ✓\n")
		} else if realized >= 50 {
			b.WriteString("  → Substantial cache coverage; first incident will mostly hit.\n")
		} else {
			b.WriteString("  → Partial coverage. Re-run `codag onboard` after a few real incidents to fill gaps.\n")
		}
	}
	return b.String()
}
