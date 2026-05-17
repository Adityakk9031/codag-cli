package onboard_test

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/onboard"
)

func TestStats_AccumulatesAcrossBatches(t *testing.T) {
	s := onboard.NewStats()
	s.Add("vercel", onboard.SourceStats{LinesProcessed: 100, TemplatesAdded: 10, LLMCalls: 5, Batches: 1})
	s.Add("vercel", onboard.SourceStats{LinesProcessed: 200, TemplatesAdded: 20, LLMCalls: 12, Batches: 1})
	s.Add("aws", onboard.SourceStats{LinesProcessed: 50, TemplatesAdded: 3, LLMCalls: 2, Batches: 1})
	r := s.Report()
	// vercel: 100+200=300 lines, 10+20=30 templates, 5+12=17 llm
	// aws: 50, 3, 2
	// totals: 350 lines, 33 templates, 19 llm
	for _, want := range []string{"vercel", "aws", "300", "350", "33", "19"} {
		if !strings.Contains(r, want) {
			t.Errorf("Report missing %q:\n%s", want, r)
		}
	}
}

func TestStats_RecordsErr(t *testing.T) {
	s := onboard.NewStats()
	s.Add("kubernetes", onboard.SourceStats{Err: errors.New("no pods")})
	r := s.Report()
	if !strings.Contains(r, "FAILED: no pods") {
		t.Fatalf("error not surfaced:\n%s", r)
	}
}

func TestStats_ConcurrentAdd(t *testing.T) {
	s := onboard.NewStats()
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Add("vercel", onboard.SourceStats{LinesProcessed: 1, TemplatesAdded: 1})
		}()
	}
	wg.Wait()
	r := s.Report()
	if !strings.Contains(r, "100") {
		t.Fatalf("concurrent add lost updates:\n%s", r)
	}
}

func TestEstimateCost_ScalesLinearly(t *testing.T) {
	llm1, usd1 := onboard.EstimateCost(1000)
	llm10, usd10 := onboard.EstimateCost(10_000)
	if llm10 != llm1*10 || usd10 < usd1*9 {
		t.Fatalf("expected ~10x scaling: 1000→(%d,%.4f) vs 10000→(%d,%.4f)",
			llm1, usd1, llm10, usd10)
	}
}

func TestStats_DurationSumming(t *testing.T) {
	s := onboard.NewStats()
	s.Add("vercel", onboard.SourceStats{Duration: 100 * time.Millisecond})
	s.Add("vercel", onboard.SourceStats{Duration: 200 * time.Millisecond})
	r := s.Report()
	if !strings.Contains(r, "300ms") {
		t.Fatalf("durations not summed:\n%s", r)
	}
}
