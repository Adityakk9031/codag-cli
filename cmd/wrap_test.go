package cmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
)

func TestWrapNoInputErrorTeachesHappyPath(t *testing.T) {
	msg := wrapNoInputError().Error()
	for _, want := range []string{
		"codag wrap needs log input",
		"codag wrap -- cat ./app.log",
		"codag wrap -- vercel logs --since=1h",
		"kubectl logs my-pod -n prod --tail=1000 | codag wrap --service api",
		"No logs handy? Try a tiny demo",
		"yes 'ERROR api db pool timeout active=20 waiting=30 path=/api/orders' | head -20 | codag wrap --service api",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("no-input error missing %q in:\n%s", want, msg)
		}
	}
}

func TestWrapAuthRequiredErrorOffersCompactFallback(t *testing.T) {
	msg := wrapAuthRequiredError("capsule").Error()
	for _, want := range []string{
		"--mode capsule needs a signed-in Codag account",
		"codag auth login",
		"codag wrap --mode capsule -- <your log command>",
		"default compact mode works without login",
		"codag wrap -- <your log command>",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("auth error missing %q in:\n%s", want, msg)
		}
	}
}

func TestWrapProRequiredErrorLinksBilling(t *testing.T) {
	t.Setenv("CODAG_CONSOLE", "https://console.example.test")
	msg := wrapProRequiredError("parse", "/dashboard/billing").Error()
	for _, want := range []string{
		"--mode parse needs Codag Pro",
		"https://console.example.test/dashboard/billing",
		"codag wrap --mode parse -- <your log command>",
		"default compact mode uses Free or Pro",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("pro error missing %q in:\n%s", want, msg)
		}
	}
}

func TestWrapHelpDistinguishesCompactAndCapsule(t *testing.T) {
	if strings.Contains(wrapCmd.Short, "incident capsule") {
		t.Fatalf("wrap short help still says incident capsule: %q", wrapCmd.Short)
	}
	for _, want := range []string{
		"compact incident summary",
		"Default output is a terse compact incident summary",
		"--mode capsule for the structured JSON capsule",
	} {
		combined := wrapCmd.Short + "\n" + wrapCmd.Long
		if !strings.Contains(combined, want) {
			t.Fatalf("wrap help missing %q in:\n%s", want, combined)
		}
	}
}

func TestDetectLevelHonorsExplicitRASSeverity(t *testing.T) {
	info := "- 1117838570 2005.06.03 R02-M1-N0-C:J12-U11 2005-06-03-15.42.50.363779 R02-M1-N0-C:J12-U11 RAS KERNEL INFO instruction cache parity error corrected"
	if got := detectLevel(info, "info"); got != "info" {
		t.Fatalf("BGL RAS INFO classified as %q, want info", got)
	}

	fatal := "- 1117840660 2005.06.03 R26-M0-NC-I:J18-U11 2005-06-03-16.17.40.190183 R26-M0-NC-I:J18-U11 RAS APP FATAL ciod: Error loading program"
	if got := detectLevel(fatal, "info"); got != "fatal" {
		t.Fatalf("BGL RAS FATAL classified as %q, want fatal", got)
	}
}

func TestWrapEventPropsIncludesCanonicalLineCount(t *testing.T) {
	props := wrapEventProps("compact", true, 100, 25, 50*time.Millisecond, 7, nil)
	if props["line_count"] != 7 {
		t.Fatalf("line_count = %v, want 7", props["line_count"])
	}
	if props["input_lines"] != 7 {
		t.Fatalf("input_lines = %v, want 7", props["input_lines"])
	}
	if props["input_kind"] != "child" {
		t.Fatalf("input_kind = %v, want child", props["input_kind"])
	}
}

func TestWriteSummaryDoesNotRoundFiniteCompressionToOneHundred(t *testing.T) {
	var b bytes.Buffer
	writeSummary(&b, "wrap/compact", 360140, 1835, api.Stats{ElapsedMS: 1700})
	got := b.String()
	for _, want := range []string{
		"360140→1835 tok",
		"99.5% reduction",
		"in 1.7s",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("summary missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "100% reduction") {
		t.Fatalf("summary rounded finite compression to 100%%: %q", got)
	}
}
